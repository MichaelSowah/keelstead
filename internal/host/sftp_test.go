// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sftp"
	"github.com/keelstead/keelstead/internal/site"
)

// fakeSFTP is a server that does what it is told. The real one is tested in
// package sftp, and with these accounts in TestSFTPServer.
type fakeSFTP struct {
	lock      sync.Mutex
	mu        sync.Mutex
	users     map[string]string // The site and the number of each.
	on        map[string]string // What each account sees.
	taken     []string
	ended     []string
	broken    map[string]error
	fail      error
	cannotEnd error
	logins    map[string]time.Time
	lists     int
}

func (f *fakeSFTP) Lock(context.Context) (func(), error) { f.lock.Lock(); return f.lock.Unlock, nil }
func (f *fakeSFTP) Exists() bool                         { return true }
func (f *fakeSFTP) Active(context.Context) bool          { return len(f.on) > 0 }
func (f *fakeSFTP) Free(_ context.Context, name, id string) error {
	if slices.Contains(f.taken, name) || f.users[name] != "" && !strings.HasPrefix(f.users[name], id+":") {
		return sftp.NameTaken
	}
	return nil
}
func (f *fakeSFTP) Number(_ context.Context, used []int) (int, error) {
	n := 70000
	for slices.Contains(used, n) {
		n++
	}
	return n, nil
}
func (f *fakeSFTP) Identity() (string, error) { return sftpTestKeys[0], nil }
func (f *fakeSFTP) Apply(_ context.Context, list []sftp.Account) (map[string]error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists++
	f.on = map[string]string{}
	wrong, known := map[string]error{}, map[string]string{}
	for _, a := range list {
		if a.UID != 0 {
			known[a.Name] = fmt.Sprintf("%s:%d", a.Site, a.UID)
		}
		if e := f.broken[a.Name]; e != nil && a.On {
			wrong[a.Name] = e
		} else if a.On && f.fail == nil {
			text := a.Key + " " + a.Home
			for _, s := range a.Shares {
				var st unix.Stat_t
				if err := unix.Fstat(int(s.Dir.Fd()), &st); err != nil {
					return nil, err
				}
				text += fmt.Sprintf(" %s=%d", s.Path, st.Ino)
			}
			f.on[a.Name] = text
		}
	}
	f.users = known
	return wrong, f.fail
}
func (f *fakeSFTP) EndSite(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, user := range f.users {
		if strings.HasPrefix(user, id+":") {
			delete(f.on, name)
			f.ended = append(f.ended, name)
		}
	}
	return nil
}
func (f *fakeSFTP) End(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cannotEnd == nil {
		delete(f.on, name)
	}
	return f.cannotEnd
}
func (f *fakeSFTP) Forget(_ context.Context, name, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(f.users[name], id+":") {
		delete(f.users, name)
		delete(f.on, name)
	}
	return nil
}
func (f *fakeSFTP) Users(id string) (map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for name, user := range f.users {
		var n int
		if rest, ok := strings.CutPrefix(user, id+":"); ok {
			_, _ = fmt.Sscan(rest, &n)
			out[name] = n
		}
	}
	return out, nil
}
func (f *fakeSFTP) Logins(_ context.Context, since time.Time) (map[string]time.Time, error) {
	out := maps.Clone(f.logins)
	maps.DeleteFunc(out, func(_ string, at time.Time) bool { return at.Before(since) })
	return out, nil
}

func (f *fakeSFTP) sees(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on[name]
}

var sftpTestKeys = []string{
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8g",
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICAfHh0cGxoZGBcWFRQTEhEQDw4NDAsKCQgHBgUEAwIB",
}

type sftpLab struct {
	*diskLab
	f *fakeSFTP
}

func newSFTPLab(t *testing.T) *sftpLab {
	x := &sftpLab{newDiskLab(t), &fakeSFTP{taken: []string{"root", "taken"}}}
	x.tools.sftp = x.f
	return x
}

func (x *sftpLab) page() management.SFTPAccess {
	x.t.Helper()
	p, err := x.ManagementSFTP(x.t.Context(), x.id)
	must(x.t, err)
	return p
}

func (x *sftpLab) row(name string) management.SFTPAccount {
	x.t.Helper()
	for _, r := range x.page().Rows {
		if r.Username == name {
			return r
		}
	}
	x.t.Fatal("no account", name)
	return management.SFTPAccount{}
}

func account(name, label, home string, key int) management.SFTPInput {
	return management.SFTPInput{Username: name, Label: label, Home: home, PublicKey: sftpTestKeys[key] + " me@laptop"}
}

func (x *sftpLab) do(op string, in management.SFTPInput) {
	x.t.Helper()
	applyDeployment(x.t, x.SiteManager, x.now(), op, management.Selection{SFTP: &in})
}

func (x *sftpLab) now1(action string, in management.SFTPInput) error {
	return x.ManagementSFTPChange(x.t.Context(), x.id, action, in)
}

// sftpRefused checks the code and the field of a refusal.
func sftpRefused(t *testing.T, err error, code, field string) {
	t.Helper()
	if codeOf(err) != code || site.RefusedField(err) != field {
		t.Fatalf("%v: %q at %q, expected %q at %q", err, codeOf(err), site.RefusedField(err), code, field)
	}
}

func TestSFTPAccounts(t *testing.T) {
	x := newSFTPLab(t)
	p := x.page()
	if !p.First || p.Suggested != "store-files" || !slices.Equal(p.Homes, []string{"/uploads", "/storage"}) || len(p.Rows) != 0 || p.Port != 2222 || !strings.HasPrefix(p.Fingerprint, "SHA256:") || p.Problem != "" {
		t.Fatalf("%+v", p)
	}
	review := func(op string, in management.SFTPInput) (management.DeploymentPlan, error) {
		p, _, err := x.ManagementDeployment(t.Context(), x.id, op, management.Selection{SFTP: &in})
		return p, err
	}
	good := account("media", "Laptop", "/uploads", 0)
	change := func(fn func(*management.SFTPInput)) management.SFTPInput { in := good; fn(&in); return in }
	for _, c := range []struct {
		in          management.SFTPInput
		code, field string
	}{
		{change(func(in *management.SFTPInput) { in.Username = "Media" }), "invalid", "username"},
		{change(func(in *management.SFTPInput) { in.Username = "_media" }), "invalid", "username"},
		{change(func(in *management.SFTPInput) { in.Username = "../media" }), "invalid", "username"},
		{change(func(in *management.SFTPInput) { in.Username = "root" }), "username_taken", "username"},
		{change(func(in *management.SFTPInput) { in.Label = "" }), "invalid", "label"},
		{change(func(in *management.SFTPInput) { in.Label = "a\nb" }), "invalid", "label"},
		{change(func(in *management.SFTPInput) { in.Home = "/" }), "invalid", "home"},
		{change(func(in *management.SFTPInput) { in.Home = "/uploads/a" }), "invalid", "home"},
		{change(func(in *management.SFTPInput) { in.PublicKey = "no-pty " + in.PublicKey }), "invalid", "publicKey"},
		{change(func(in *management.SFTPInput) { in.PublicKey += "\n" + sftpTestKeys[1] }), "invalid", "publicKey"},
		{change(func(in *management.SFTPInput) { in.PublicKey = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQ" }), "invalid", "publicKey"},
	} {
		_, err := review(management.AddSFTP, c.in)
		sftpRefused(t, err, c.code, c.field)
	}
	_, err := review(management.ChangeSFTP, good)
	sftpRefused(t, err, "account_missing", "")
	plan, err := review(management.AddSFTP, good)
	must(t, err)
	if v := *plan.SFTP; !v.Opens || v.Home != "/uploads" || v.Fingerprint != p.Fingerprint || !slices.Equal(management.Requires(plan), []string{"password"}) {
		t.Fatalf("%+v", plan)
	}

	must(t, os.Chmod(x.uploads, 0777))
	x.do(management.AddSFTP, good)
	if got := x.f.sees("media"); !strings.HasPrefix(got, sftpTestKeys[0]+" /uploads /uploads=") || !strings.Contains(got, " /storage=") {
		t.Fatal(got)
	}
	if st, err := os.Stat(x.uploads); err != nil || st.Mode().Perm() != 0700 {
		t.Fatal(st.Mode(), err)
	}
	if p = x.page(); p.First || len(p.Rows) != 1 || !p.Rows[0].On || p.Rows[0].Label != "Laptop" || p.Rows[0].LastUsed != "" || p.Rows[0].Fingerprint != p.Fingerprint {
		t.Fatalf("%+v", p)
	}
	_, err = review(management.AddSFTP, good)
	sftpRefused(t, err, "username_taken", "username")
	_, err = review(management.StartSFTP, management.SFTPInput{Username: "media"})
	sftpRefused(t, err, "stale_plan", "")

	// The label and the first folder need no password, and nothing else changes.
	must(t, x.now1(management.EditSFTP, management.SFTPInput{Username: "media", Label: "Büro", Home: "/storage"}))
	if r := x.row("media"); r.Label != "Büro" || r.Home != "/storage" || !strings.HasPrefix(x.f.sees("media"), sftpTestKeys[0]+" /storage ") {
		t.Fatalf("%+v %s", r, x.f.sees("media"))
	}
	sftpRefused(t, x.now1(management.EditSFTP, management.SFTPInput{Username: "media", Label: "a", Home: "/etc"}), "invalid", "home")
	sftpRefused(t, x.now1(management.EditSFTP, management.SFTPInput{Username: "other", Label: "a", Home: "/uploads"}), "account_missing", "")

	if plan, err = review(management.ChangeSFTP, account("media", "New", "/uploads", 1)); err != nil || plan.SFTP.Before != p.Fingerprint || plan.SFTP.Fingerprint == p.Fingerprint || plan.SFTP.Opens {
		t.Fatalf("%+v %v", plan.SFTP, err)
	}
	x.do(management.ChangeSFTP, account("media", "New", "/uploads", 1))
	if !strings.HasPrefix(x.f.sees("media"), sftpTestKeys[1]+" /uploads ") {
		t.Fatal(x.f.sees("media"))
	}

	x.f.logins = map[string]time.Time{"media": time.Now(), "root": time.Now()}
	x.countLogins(t.Context())
	if r := x.row("media"); r.LastUsed != x.f.logins["media"].UTC().Format(time.DateTime) {
		t.Fatalf("%+v", r)
	}

	must(t, x.now1(management.StopSFTP, management.SFTPInput{Username: "media"}))
	if x.f.sees("media") != "" || x.row("media").On || x.f.users["media"] == "" || !x.page().First {
		t.Fatal("still on")
	}
	x.do(management.StartSFTP, management.SFTPInput{Username: "media"})
	if x.f.sees("media") == "" || !x.row("media").On {
		t.Fatal("still off")
	}
	must(t, x.now1(management.RemoveSFTP, management.SFTPInput{Username: "media"}))
	if len(x.page().Rows) != 0 || len(x.f.users) != 0 {
		t.Fatal("still there")
	}
	sftpRefused(t, x.now1(management.RemoveSFTP, management.SFTPInput{Username: "media"}), "account_missing", "")

	for i := range inventory.MaxSFTPAccounts {
		x.do(management.AddSFTP, account(fmt.Sprintf("media-%d", i), "x", "/uploads", 0))
	}
	_, err = review(management.AddSFTP, good)
	sftpRefused(t, err, "too_many_accounts", "")
	if len(slices.Compact(slices.Sorted(maps.Values(x.f.users)))) != inventory.MaxSFTPAccounts {
		t.Fatal("one number twice", x.f.users)
	}
}

// A site cannot touch the accounts of another one.
func TestSFTPOfAnotherSite(t *testing.T) {
	x := newSFTPLab(t)
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	other, err := x.Create(site.Spec{Domain: "other.test", Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	for _, action := range []string{management.StopSFTP, management.RemoveSFTP} {
		sftpRefused(t, x.ManagementSFTPChange(t.Context(), other.ID, action, management.SFTPInput{Username: "media"}), "account_missing", "")
	}
	_, _, err = x.ManagementDeployment(t.Context(), other.ID, management.StartSFTP, management.Selection{SFTP: &management.SFTPInput{Username: "media"}})
	sftpRefused(t, err, "account_missing", "")
	in := account("media", "x", "/uploads", 1)
	_, _, err = x.ManagementDeployment(t.Context(), other.ID, management.AddSFTP, management.Selection{SFTP: &in})
	sftpRefused(t, err, "username_taken", "username")
	in.Username = "free"
	_, _, err = x.ManagementDeployment(t.Context(), other.ID, management.AddSFTP, management.Selection{SFTP: &in})
	sftpRefused(t, err, "no_folder", "")
	p, err := x.ManagementSFTP(t.Context(), other.ID)
	if err != nil || len(p.Homes)+len(p.Rows) != 0 || p.First {
		t.Fatalf("%+v %v", p, err)
	}
	static, err := x.Create(site.Spec{Domain: "static.test", Type: "static", Health: "/"})
	must(t, err)
	if _, _, err = x.ManagementDeployment(t.Context(), static.ID, management.AddSFTP, management.Selection{SFTP: &in}); codeOf(err) != "upgrade_needed" {
		t.Fatal(err) // Its working copy needs inventory 37, see TestWorkingCopyNeedsUpgrade.
	}
	if x.f.sees("media") == "" {
		t.Fatal("the account of the first site")
	}
}

// What the server refuses leaves the account as it was before.
func TestSFTPUndone(t *testing.T) {
	x := newSFTPLab(t)
	fails := func(op string, in management.SFTPInput, want string) {
		t.Helper()
		j, r := reviewDeployment(t, x.SiteManager, x.now(), op, management.Selection{SFTP: &in})
		if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || out.Info != want {
			t.Fatalf("%+v", out)
		}
	}
	x.f.fail = sftp.PortTaken
	fails(management.AddSFTP, account("media", "Laptop", "/uploads", 0), "sftp_port_taken")
	if len(x.page().Rows)+len(x.f.users) != 0 {
		t.Fatal("the account stayed")
	}
	x.f.fail, x.f.broken = nil, map[string]error{"media": errors.New("useradd: no space")}
	fails(management.AddSFTP, account("media", "Laptop", "/uploads", 0), "sftp_failed")
	x.f.broken = nil
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	x.f.broken = map[string]error{"media": sftp.NameTaken}
	fails(management.ChangeSFTP, account("media", "New", "/storage", 1), "username_taken")
	if r := x.row("media"); r.Label != "Laptop" || r.Home != "/uploads" || r.Fingerprint != sftpKey(sftpTestKeys[0]) || !r.On || r.Problem != "username_taken" {
		t.Fatalf("%+v", r)
	}
	x.f.broken = nil
	must(t, x.now1(management.StopSFTP, management.SFTPInput{Username: "media"}))
	x.f.fail = errors.New("no systemd")
	fails(management.StartSFTP, management.SFTPInput{Username: "media"}, "sftp_failed")
	if x.row("media").On {
		t.Fatal("on")
	}
}

// An account can be taken away also while the service has a problem.
func TestSFTPEndsWithoutTheService(t *testing.T) {
	x := newSFTPLab(t)
	for _, name := range []string{"media", "photos", "third"} {
		x.do(management.AddSFTP, account(name, "Laptop", "/uploads", 0))
	}
	x.f.fail = sftp.PortTaken
	must(t, x.now1(management.StopSFTP, management.SFTPInput{Username: "media"}))
	must(t, x.now1(management.RemoveSFTP, management.SFTPInput{Username: "media"}))
	must(t, x.now1(management.RemoveSFTP, management.SFTPInput{Username: "photos"}))
	if p := x.page(); len(p.Rows) != 1 || p.Problem != "sftp_port_taken" || x.f.users["media"]+x.f.users["photos"] != "" {
		t.Fatalf("%+v", p)
	}
	x.f.cannotEnd = errors.New("still connected")
	sftpRefused(t, x.now1(management.StopSFTP, management.SFTPInput{Username: "third"}), "sftp_failed", "")
	sftpRefused(t, x.now1(management.RemoveSFTP, management.SFTPInput{Username: "third"}), "sftp_failed", "")
	if x.row("third").On {
		t.Fatal("on")
	}
}

// Whoever replaces a folder ends the connections first, and nothing shows it
// again before the end.
func TestSFTPFolders(t *testing.T) {
	x := newSFTPLab(t)
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	before := x.f.sees("media")
	done, err := x.holdFiles(t.Context(), holdStaging, x.now())
	must(t, err)
	if x.f.sees("media") != "" || !slices.Equal(x.f.ended, []string{"media"}) {
		t.Fatal("still connected")
	}
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	if x.f.sees("media") != "" {
		t.Fatal("shown while it is replaced")
	}
	must(t, os.Rename(x.uploads, x.uploads+".old"))
	must(t, os.Mkdir(x.uploads, 0700))
	must(t, os.Chown(x.uploads, siteUser, -1))
	for len(x.disks().wake) > 0 {
		<-x.disks().wake
	}
	done()
	if len(x.disks().wake) != 1 {
		t.Fatal("nobody shows it again")
	}
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	if after := x.f.sees("media"); after == "" || after == before {
		t.Fatal(before, after)
	}
	// The agent shows it on its own.
	ctx, stop := context.WithCancel(t.Context())
	ended, lists := make(chan struct{}), x.f.lists
	go func() { defer close(ended); x.serveSFTP(ctx, nil) }()
	x.wakeSFTP()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		x.f.mu.Lock()
		n := x.f.lists
		x.f.mu.Unlock()
		if n > lists+1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent does nothing")
		}
	}
	stop()
	<-ended

	// Both folders with one name.
	shares, _ := sftpShares([]diskPlace{{kind: placeUploads}, {kind: placeKept, path: "uploads"}, {kind: placeVersion, path: "cache"}, {kind: placeRelease}, {kind: placeKept, path: "a/b"}})
	if len(shares) != 3 || shares[0].Path != "/uploads" || shares[1].Path != "/project-uploads" || shares[2].Path != "/a/b" {
		t.Fatalf("%+v", shares)
	}
	for domain, want := range map[string]string{"shop.example.test": "shop-files", "1-2.test": "site-files", "xn--bcher-kva.test": "xn--bcher-kva-files", strings.Repeat("a", 40) + ".test": strings.Repeat("a", 24) + "-files", "taken.test": "taken-files2"} {
		if got := suggestAccount(domain, func(n string) bool { return n == "taken-files" }); got != want || !inventory.ValidAccount(got) {
			t.Error(domain, got)
		}
	}
}

// A retired site has no active account, and its users go with its last file.
func TestSFTPGoesWithTheSite(t *testing.T) {
	for _, stop := range []string{"", "before", "after", "verified"} {
		t.Run(stop, func(t *testing.T) {
			x := newSFTPLab(t)
			x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
			x.do(management.AddSFTP, account("off", "Laptop", "/uploads", 0))
			must(t, x.now1(management.StopSFTP, management.SFTPInput{Username: "off"}))
			must(t, x.Delete(t.Context(), x.domain, Confirmation(x.now())))
			if !slices.Contains(x.f.ended, "media") {
				t.Fatal("still connected")
			}
			_, err := x.syncSFTP(t.Context())
			must(t, err)
			if len(x.f.on) != 0 || len(x.f.users) != 2 {
				t.Fatal(x.f.on, x.f.users)
			}
			r, _, _ := openBackup(t, x.SiteManager, x.key, "")
			purge := crashPurger(x.SiteManager)
			purge.readers.uploadUID = siteUser
			p, err := purge.check(t.Context(), x.id, r.ID)
			must(t, err)
			if !strings.Contains(strings.Join(p.Remaining, "\n"), "remove the system user media of an SFTP account") {
				t.Fatal(p.Remaining)
			}
			if stop != "" {
				cut := errors.New("cut")
				purge.checkpoint = func(at string) error {
					if strings.HasPrefix(at, stop) && strings.HasSuffix(at, "sftp_user remove the user media") {
						return cut
					}
					return nil
				}
				if _, err = purge.confirm(t.Context(), x.id, p.Token, approvePurge); !errors.Is(err, cut) {
					t.Fatal(err)
				}
				purge.checkpoint = nil
				p, err = purge.check(t.Context(), x.id, r.ID)
				must(t, err)
			}
			state, err := purge.confirm(t.Context(), x.id, p.Token, approvePurge)
			if err != nil || state.Finished == "" || len(x.f.users) != 0 {
				t.Fatal(state, err, x.f.users)
			}
			must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
				if rows, err := db.SFTPAccounts(""); err != nil || len(rows) != 0 {
					t.Fatal(rows, err)
				}
				return nil
			}))
		})
	}
}

// An account of a restored site is off, has no number, and gets everything
// checked again before it works.
func TestSFTPAfterRestore(t *testing.T) {
	x := newSFTPLab(t)
	put := func(name, key, home string) {
		t.Helper()
		must(t, x.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
			return db.SaveSFTP(inventory.SFTPAccount{}, inventory.SFTPAccount{Name: name, Site: x.id, UID: 70000 + len(name), Label: "l", Key: key, Home: home, On: true})
		}))
	}
	put("good", sftpTestKeys[0], "/uploads")
	put("bad-key", "ssh-dss AAAA", "/uploads")
	put("bad-home", sftpTestKeys[0], "/etc")
	db, err := sql.Open("sqlite", x.host.database())
	must(t, err)
	_, err = db.Exec("UPDATE sftp_accounts SET enabled=0,uid=NULL")
	must(t, errors.Join(err, db.Close()))
	_, err = x.syncSFTP(t.Context())
	must(t, err)
	if len(x.f.users)+len(x.f.on) != 0 {
		t.Fatal(x.f.users, x.f.on)
	}
	for name, field := range map[string]string{"bad-key": "publicKey", "bad-home": "home"} {
		_, _, err := x.ManagementDeployment(t.Context(), x.id, management.StartSFTP, management.Selection{SFTP: &management.SFTPInput{Username: name}})
		sftpRefused(t, err, "invalid", field)
	}
	// Somebody made a user with this name meanwhile.
	x.f.taken = append(x.f.taken, "good")
	_, _, err = x.ManagementDeployment(t.Context(), x.id, management.StartSFTP, management.Selection{SFTP: &management.SFTPInput{Username: "good"}})
	sftpRefused(t, err, "username_taken", "username")
	x.f.taken = nil
	x.do(management.StartSFTP, management.SFTPInput{Username: "good"})
	if x.f.sees("good") == "" || !strings.HasSuffix(x.f.users["good"], ":70000") {
		t.Fatal(x.f.on, x.f.users)
	}
	// A new home needs no password, and then this one works too.
	must(t, x.now1(management.EditSFTP, management.SFTPInput{Username: "bad-home", Label: "l", Home: "/storage"}))
	if x.f.sees("bad-home") != "" {
		t.Fatal("on without a password")
	}
	x.do(management.StartSFTP, management.SFTPInput{Username: "bad-home"})
}

func TestSFTPNeedsTheUpgrade(t *testing.T) {
	h := &filesLab{setupHostLab(t, 34), t, "store.test"}
	h.tools.sftp = &fakeSFTP{}
	s, err := h.Create(site.Spec{Domain: h.domain, Type: "php", Health: "/", Port: 8080})
	must(t, err)
	p, err := h.ManagementSFTP(t.Context(), s.ID)
	if err != nil || !strings.Contains(p.UpgradeCommand, "35") || len(p.Rows) != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	in := account("media", "x", "/uploads", 0)
	if _, _, err = h.ManagementDeployment(t.Context(), s.ID, management.AddSFTP, management.Selection{SFTP: &in}); codeOf(err) != "upgrade_needed" {
		t.Fatal(err)
	}
	if _, err = h.syncSFTP(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Another program that needs the files only for a moment ends no connection.
func TestSFTPWaitsAMoment(t *testing.T) {
	x := newSFTPLab(t)
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	f, err := x.host.siteHandle(x.now())
	must(t, err)
	must(t, unix.Flock(int(f.Fd()), unix.LOCK_EX))
	time.AfterFunc(200*time.Millisecond, func() { f.Close() })
	_, err = x.syncSFTP(t.Context())
	if must(t, err); x.f.sees("media") == "" {
		t.Fatal("cut off")
	}
}
