// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/destination/standin"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// copyLab has a site whose schedule sends its backups to a bucket.
type copyLab struct {
	*scheduleLab
	bucket *standin.Bucket
	form   management.DestinationInput
	id     string
}

func allowed() error { return nil }

func bucketForm(b *standin.Bucket, name string, keep int) management.DestinationInput {
	return management.DestinationInput{Name: name, Type: "S3", Keep: keep, Provider: "Other", Endpoint: b.Host(), Region: b.Region, Bucket: b.Name, Folder: "shop", AccessKey: b.AccessKey, SecretKey: b.SecretKey}
}

func trusted(t *testing.T, certificates ...*x509.Certificate) {
	t.Helper()
	destination.Roots = x509.NewCertPool()
	for _, c := range certificates {
		destination.Roots.AddCert(c)
	}
	t.Cleanup(func() { destination.Roots = nil })
}

func copies(t *testing.T, keep int) *copyLab {
	t.Helper()
	l := &copyLab{scheduleLab: scheduled(t, "02:00", 7), bucket: standin.NewBucket(t)}
	trusted(t, l.bucket.Certificate())
	l.form = bucketForm(l.bucket, "Hetzner", keep)
	l.id = l.add(l.form)
	l.choose(l.id)
	return l
}

// add saves a destination as the page does and finds its ID.
func (l *copyLab) add(in management.DestinationInput) string {
	l.Helper()
	_, err := l.ManagementDestinationSave(l.Context(), in, func(string) {}, allowed)
	must(l.T, err)
	return l.named(in.Name).ID
}

func (l *copyLab) named(name string) management.Destination {
	l.Helper()
	list, err := l.ManagementDestinations(l.Context())
	must(l.T, err)
	for _, d := range list.Items {
		if d.Name == name {
			return d
		}
	}
	l.Fatal("no destination", name)
	return management.Destination{}
}

// choose saves the schedule with this destination. Its unit sends copies.
func (l *copyLab) choose(id string) {
	l.Helper()
	target := timerFor(l.s.ServerID, rowSite(l.r.Scope))
	must(l.T, os.WriteFile(target.path(".service"), serviceFile(l.s.ServerID, l.r.Scope, true), 0644))
	must(l.T, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) (err error) {
		l.row, err = db.SaveBackupSchedule(rowSite(l.r.Scope), "daily", 7, id)
		return
	}))
}

func (l *copyLab) listed(id string) map[string]string {
	l.Helper()
	out := map[string]string{}
	must(l.T, l.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.RemoteCopies(id)
		for _, c := range list {
			out[c.Backup] = c.State
		}
		return err
	}))
	return out
}

// age moves a copy back in time.
func (l *copyLab) age(backup string, days int) {
	l.Helper()
	l.inventory("UPDATE remote_copies SET sent_at=datetime('now',?) WHERE backup_id=?", fmt.Sprintf("-%d days", days), backup)
}

func (l *copyLab) inventory(query string, args ...any) {
	l.Helper()
	db, err := sql.Open("sqlite", l.host.database())
	must(l.T, err)
	defer db.Close()
	_, err = db.Exec(query, args...)
	must(l.T, err)
}

func (l *copyLab) has(backup string) bool {
	return slices.ContainsFunc(l.bucket.Keys(), func(key string) bool { return strings.Contains(key, backup) })
}

func TestScheduledCopies(t *testing.T) {
	l := copies(t, 7)
	// Nine copies, one of each day. Five are older than the period, and the daily
	// schedule keeps seven.
	// On one day there are more than the schedule makes, but within the period.
	var ids []string
	for _, days := range []int{11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 1, 1, 1, 0} {
		id := l.put(time.Duration(days) * day)
		must(t, l.PushBackup(t.Context(), id, ""))
		l.age(id, days)
		ids = append([]string{id}, ids...)
	}
	// Sent by hand, by another schedule or by somebody else: never Keelstead's to
	// delete here.
	byHand := l.put(40*day, func(r *Receipt) { r.Schedule = "" })
	must(t, l.PushBackup(t.Context(), byHand, "hetzner"))
	l.age(byHand, 40)
	gone := l.put(50*day, func(r *Receipt) { r.Schedule = uuid.NewString() })
	must(t, l.PushBackup(t.Context(), gone, "Hetzner"))
	l.age(gone, 50)
	l.bucket.Lock()
	l.bucket.Files["shop/"+uuid.NewString()+".tar.age"] = []byte("of somebody else")
	before := len(l.bucket.Files)
	l.bucket.Unlock()

	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	for i, id := range ids {
		days := i
		if i > 0 {
			days = max(1, i-3)
		}
		if want := days < 7; l.has(id) != want || (l.listed(l.id)[id] == inventory.CopyKept) != want {
			t.Errorf("day %d: there %t, listed %q", days, l.has(id), l.listed(l.id)[id])
		}
	}
	if !l.has(byHand) || !l.has(gone) || len(l.bucket.Keys()) != before-2*5 {
		t.Error("deleted copies of others", l.bucket.Keys())
	}
}

// Newer copies have failed for weeks. The newest two that arrived stay.
func TestCopiesNewestTwo(t *testing.T) {
	l := copies(t, 7)
	l.inventory("UPDATE backup_schedules SET kind='weekly'") // Keeps two.
	var ids []string
	for _, days := range []int{51, 44, 37, 30} {
		id := l.put(time.Duration(days) * day)
		must(t, l.PushBackup(t.Context(), id, ""))
		l.age(id, days)
		ids = append([]string{id}, ids...)
	}
	l.bucket.Lock()
	l.bucket.Room = 1
	l.bucket.Unlock()
	failed := l.put(0)
	if err := l.PushBackup(t.Context(), failed, ""); !errors.Is(err, destination.Full) {
		t.Fatal(err)
	}
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	if !l.has(ids[0]) || !l.has(ids[1]) || l.has(ids[2]) || l.has(ids[3]) {
		t.Error(l.bucket.Keys())
	}
	if l.has(failed) || l.listed(l.id)[failed] != "" {
		t.Error("the copy that was cut off is still there")
	}
}

// The transfer ended, but the server stopped before the list heard of it. The
// whole copy is there, so it is no leftover.
func TestCopyKeptAfterStop(t *testing.T) {
	l := copies(t, 7)
	id := l.put(0)
	must(t, l.PushBackup(t.Context(), id, ""))
	l.inventory("UPDATE remote_copies SET state='sending' WHERE backup_id=?", id)
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	if !l.has(id) || l.listed(l.id)[id] != inventory.CopyKept {
		t.Error(l.has(id), l.listed(l.id))
	}
}

// The clock was behind when the newest copy was sent.
func TestCopyAfterWrongClock(t *testing.T) {
	l := copies(t, 7)
	var ids []string
	for days := 9; days >= 0; days-- {
		id := l.put(time.Duration(days) * day)
		must(t, l.PushBackup(t.Context(), id, ""))
		l.age(id, days)
		ids = append(ids, id)
	}
	l.age(ids[9], 400)
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	if !l.has(ids[9]) || l.has(ids[0]) {
		t.Error(l.has(ids[9]), l.has(ids[0]))
	}
}

func TestCopyDeletionGoesOn(t *testing.T) {
	l := copies(t, 7)
	var ids []string
	for days := 9; days >= 0; days-- {
		id := l.put(time.Duration(days) * day)
		must(t, l.PushBackup(t.Context(), id, ""))
		l.age(id, days)
		ids = append([]string{id}, ids...)
	}
	l.bucket.Lock()
	l.bucket.Forbidden = map[string]bool{"DELETE": true}
	l.bucket.Unlock()
	if err := l.cleanCopies(t.Context(), l.s.ID, time.Now()); !errors.Is(err, destination.Denied) {
		t.Fatal(err)
	}
	if l.listed(l.id)[ids[9]] != inventory.CopyLeaving {
		t.Fatal("nothing says that the deletion began", l.listed(l.id))
	}
	status := l.schedule()
	if status.Health != management.ScheduleAttention || !strings.Contains(status.HealthText, "could not be deleted") || !strings.Contains(status.HealthText, "refused the access") {
		t.Errorf("%+v", status)
	}
	// Even with another period now, what began to leave does not stay half.
	l.form.ID, l.form.Keep = l.id, 90
	l.bucket.Lock()
	l.bucket.Forbidden = nil
	l.bucket.Unlock()
	_, err := l.ManagementDestinationSave(t.Context(), l.form, func(string) {}, allowed)
	must(t, err)
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	for days, id := range ids {
		if l.has(id) != (days < 7) || (l.listed(l.id)[id] == "") != (days >= 7) {
			t.Error(days, l.has(id), l.listed(l.id)[id])
		}
	}
}

func (l *copyLab) schedule() *management.BackupSchedule {
	l.Helper()
	list, err := l.ManagementBackups(l.Context(), l.s.ID)
	must(l.T, err)
	return list.Schedule
}

func TestCopiesAlways(t *testing.T) {
	l := copies(t, 0)
	l.bucket.Lock()
	l.bucket.Forbidden = map[string]bool{"DELETE": true}
	l.bucket.Unlock()
	for days := range 9 {
		id := l.put(time.Duration(days) * day)
		must(t, l.PushBackup(t.Context(), id, ""))
		l.age(id, 100+days)
	}
	before := len(l.bucket.Keys())
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	if len(l.bucket.Keys()) != before {
		t.Error("deleted with Always")
	}
	// A server that stopped in the middle of a large file left its parts there.
	// The provider asks money for them, so they go without a right to delete.
	id := l.put(0)
	l.bucket.Lock()
	l.bucket.Uploads["cut-off"] = map[int][]byte{1: []byte("part")}
	l.bucket.Unlock()
	must(t, l.noteCopy(t.Context(), func(ctx context.Context, db *inventory.Store) error {
		_, err := db.StartCopy(ctx, inventory.RemoteCopy{Destination: l.id, Backup: id, Scope: l.s.ID, Size: 4})
		return errors.Join(err, db.NoteUpload(ctx, l.id, id, "cut-off"))
	}))
	l.bucket.Lock()
	l.bucket.Forbidden = nil // The stand-in knows only one right for both.
	l.bucket.Unlock()
	must(t, l.cleanCopies(t.Context(), l.s.ID, time.Now()))
	l.bucket.Lock()
	defer l.bucket.Unlock()
	if len(l.bucket.Uploads) != 0 {
		t.Error("the parts stay at the provider")
	}
}

// The reason of a failed copy is in the list and the schedule, and the run of
// the command has no secret.
func TestCopyFailureShown(t *testing.T) {
	l := copies(t, 7)
	l.bucket.Lock()
	l.bucket.Forbidden = map[string]bool{"PUT": true}
	l.bucket.Unlock()
	r, err := l.ScheduledBackup(t.Context(), l.s.ServerID, l.s.ID, "test")
	must(t, err)
	err = l.PushBackup(t.Context(), r.ID, "")
	if !errors.Is(err, destination.Denied) {
		t.Fatal(err)
	}
	s := l.schedule()
	if s.Health != management.ScheduleFailed || !strings.Contains(s.HealthText, "refused the access") || s.To != l.id {
		t.Errorf("%+v", s)
	}
	rows, _, _, err := l.ManagementCatalogue(t.Context(), l.s.ID, 0)
	must(t, err)
	if !slices.ContainsFunc(rows, func(r management.CatalogueRow) bool {
		return r.Kind == "offsite" && r.State == "failed" && r.Reason == "copy_denied"
	}) {
		t.Errorf("%+v", rows)
	}
	if d := l.named("Hetzner"); d.Failed != "copy_denied" || d.LastAt != "" || !slices.Equal(d.Schedules, []string{"shop.test"}) {
		t.Errorf("%+v", d)
	}
	l.bucket.Lock()
	l.bucket.Forbidden = nil
	l.bucket.Unlock()
	must(t, l.PushBackup(t.Context(), r.ID, ""))
	if d := l.named("Hetzner"); d.Failed != "" || d.LastAt == "" {
		t.Errorf("%+v", d)
	}
	l.noSecrets(l.bucket.SecretKey, l.bucket.AccessKey)
}

// noSecrets looks through everything that a person, a log or a backup of the
// queue could show.
func (l *copyLab) noSecrets(secrets ...string) {
	l.Helper()
	list, err := l.ManagementDestinations(l.Context())
	must(l.T, err)
	shown, err := json.Marshal(list)
	must(l.T, err)
	texts := map[string][]byte{"page": shown}
	must(l.T, filepath.WalkDir(l.host.data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		texts[path], err = os.ReadFile(path)
		return err
	}))
	for path, text := range texts {
		for _, secret := range secrets {
			if bytes.Contains(text, []byte(secret)) {
				l.Errorf("%s has a secret", path)
			}
		}
	}
}

func TestDestinationInUse(t *testing.T) {
	l := copies(t, 7)
	refused := func(want string) {
		t.Helper()
		var code agent.Refusal
		if err := l.ManagementDestinationRemove(t.Context(), l.id); !errors.As(err, &code) || string(code) != want {
			t.Error(err, "want", want)
		}
	}
	refused("destination_used")
	l.choose("")
	using, err := l.host.useDestination(l.id, false)
	must(t, err)
	refused("destination_busy")
	moved := l.form
	moved.ID, moved.Folder = l.id, "elsewhere"
	if _, err = l.ManagementDestinationSave(t.Context(), moved, func(string) {}, allowed); !errors.Is(err, errDestinationBusy) {
		t.Error(err)
	}
	must(t, using.Close())
	before := len(l.bucket.Keys())
	must(t, l.ManagementDestinationRemove(t.Context(), l.id))
	if len(l.bucket.Keys()) != before {
		t.Error("removing a destination deleted copies")
	}
	must(t, l.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		key := read(t, l.host.key())
		if raw, err := db.Secret(key, inventory.DestinationScope(l.id)); err == nil {
			t.Error("the secret is still there", len(raw))
		}
		return nil
	}))
}

// Saved access goes only to the place it was entered for.
func TestDestinationReusesAccess(t *testing.T) {
	l := copies(t, 7)
	in := l.form
	in.ID, in.AccessKey, in.SecretKey, in.Name, in.Keep = l.id, "", "", "Archive", 30
	_, err := l.ManagementDestinationSave(t.Context(), in, func(string) {}, allowed)
	must(t, err)
	if d := l.named("Archive"); d.Keep != 30 || d.ID != l.id {
		t.Errorf("%+v", d)
	}
	other := standin.NewBucket(t)
	destination.Roots.AddCert(other.Certificate())
	in.Endpoint = other.Host()
	var field destination.Invalid
	if _, err = l.ManagementDestinationSave(t.Context(), in, func(string) {}, allowed); !errors.As(err, &field) {
		t.Error(err)
	}
	if len(other.Seen) != 0 {
		t.Error("the other server was asked", other.Seen)
	}
	// A test that fails changes nothing.
	wrong := l.form
	wrong.ID, wrong.Name, wrong.SecretKey = l.id, "Wrong", "another-secret"
	if _, err = l.ManagementDestinationSave(t.Context(), wrong, func(string) {}, allowed); !errors.Is(err, destination.Denied) {
		t.Error(err)
	}
	must(t, l.PushBackup(t.Context(), l.put(0), "Archive"))
	// The same name twice, and names with a meaning of their own.
	for _, name := range []string{"archive", "Local", "only on this server", "Off-site"} {
		again := l.form
		again.Name = name
		var code agent.Refusal
		if _, err = l.ManagementDestinationSave(t.Context(), again, func(string) {}, allowed); !errors.As(err, &code) || code != "name_taken" {
			t.Error(name, err)
		}
	}
}

func boxForm(b *standin.Box) management.DestinationInput {
	server, port := b.Address()
	return management.DestinationInput{Name: "NAS", Type: "SFTP", Keep: 7, Server: server, Port: port, User: b.User, Folder: b.Folder, Auth: management.DestinationPasswordLogin, Secret: b.Password}
}

func TestDestinationHostKey(t *testing.T) {
	l := copies(t, 7)
	box := standin.NewBox(t)
	in := boxForm(box)
	// Without the confirmed value, or with a wrong one, nobody signs in.
	for _, value := range []string{"", "SHA256:" + strings.Repeat("A", 43)} {
		in.Fingerprint = value
		if _, err := l.ManagementDestinationSave(t.Context(), in, func(string) {}, allowed); !errors.Is(err, destination.HostKey) {
			t.Error(value, err)
		}
	}
	if len(box.Logins) != 0 {
		t.Fatal("signed in at a server nobody confirmed")
	}
	var err error
	in.Fingerprint, err = l.ManagementDestinationKey(t.Context(), in.Server, in.Port)
	must(t, err)
	if in.Fingerprint != ssh.FingerprintSHA256(box.Host.PublicKey()) {
		t.Fatal(in.Fingerprint)
	}
	id := l.add(in)
	l.choose(id)
	first := l.put(time.Hour)
	must(t, l.PushBackup(t.Context(), first, ""))

	box.Lock()
	known := box.Host
	box.Host = standin.NewHostKey(t)
	logins := len(box.Logins)
	box.Unlock()
	if err = l.PushBackup(t.Context(), l.put(0), ""); !errors.Is(err, destination.HostKey) {
		t.Fatal(err)
	}
	if len(box.Logins) != logins {
		t.Error("the password went to a server with another key")
	}
	if d := l.named("NAS"); d.Failed != "copy_host_key" {
		t.Errorf("%+v", d)
	}
	l.noSecrets(box.Password)

	// The same server needs no second look, and still only its first key counts.
	in.ID, in.Fingerprint, in.Secret, in.Keep = id, "", "", 30
	if _, err = l.ManagementDestinationSave(t.Context(), in, func(string) {}, allowed); !errors.Is(err, destination.HostKey) {
		t.Error(err)
	}
	box.Lock()
	box.Host = known
	box.Unlock()
	l.add(in)
	must(t, l.PushBackup(t.Context(), l.put(0), ""))
	// Another one does, and the saved password does not go there.
	other := standin.NewBox(t)
	in.Server, in.Port = other.Address()
	in.Secret = other.Password
	if _, err = l.ManagementDestinationSave(t.Context(), in, func(string) {}, allowed); !errors.Is(err, destination.HostKey) {
		t.Error(err)
	}
	in.Secret = ""
	var field destination.Invalid
	if err = l.ManagementDestinationCheck(t.Context(), in); !errors.As(err, &field) || field != "Password" {
		t.Error(err)
	}
	if len(other.Logins) != 0 {
		t.Error("signed in at a server nobody confirmed")
	}
	in.Secret, in.Fingerprint = other.Password, ssh.FingerprintSHA256(other.Host.PublicKey())
	l.add(in)
	must(t, l.PushBackup(t.Context(), l.put(0), ""))
}

func TestDestinationOwnKey(t *testing.T) {
	l := copies(t, 7)
	list, err := l.ManagementDestinations(t.Context())
	must(t, err)
	box := standin.NewBox(t)
	box.Key, box.Password = list.PublicKey, ""
	in := boxForm(box)
	in.Auth = management.DestinationKeyLogin
	in.Fingerprint, err = l.ManagementDestinationKey(t.Context(), in.Server, in.Port)
	must(t, err)
	l.choose(l.add(in))
	must(t, l.PushBackup(t.Context(), l.put(0), ""))
}

// The one destination from before stays where it was, and its secret too.
func TestOffsiteFileBesideSaved(t *testing.T) {
	l := copies(t, 7)
	path := filepath.Join(l.host.config, "offsite.json")
	content := []byte(`{"url":"https://dav.example.test/secret-folder","username":"u","token":"synthetic-file-token"}`)
	must(t, os.WriteFile(path, content, 0600))
	row := l.named("Off-site")
	if row.ID != management.FileDestination || !row.Fixed || row.Address != "https://dav.example.test" || row.Keep != 0 {
		t.Errorf("%+v", row)
	}
	backups, err := l.ManagementBackups(t.Context(), l.s.ID)
	must(t, err)
	names := []string{}
	for _, d := range backups.Destinations {
		names = append(names, d.Name)
	}
	if !slices.Equal(names, []string{"Off-site", "Hetzner"}) {
		t.Error(names)
	}
	l.choose("")
	if s := l.schedule(); s.To != management.FileDestination {
		t.Errorf("%+v", s)
	}
	// Nobody can remove or replace it from the page.
	if l.ManagementDestinationRemove(t.Context(), management.FileDestination) == nil {
		t.Error("removed offsite.json")
	}
	if !bytes.Equal(read(t, path), content) {
		t.Error("the file changed")
	}
	l.noSecrets("synthetic-file-token", "secret-folder")
}

// A job from the dashboard copies to the chosen destination, and a failure has
// the fixed code.
func TestDashboardCopy(t *testing.T) {
	l := copies(t, 7)
	run := func(id, op string, in management.Selection) agent.Result {
		t.Helper()
		p, b, err := l.ManagementDeployment(t.Context(), id, op, in)
		must(t, err)
		j := agent.Job{ID: uuid.NewString(), Binding: b, Operation: op, Domain: p.Domain}
		r := agent.Request{ID: j.ID, Domain: p.Domain, Operation: op, PlanDigest: p.Plan, ExpectedRevision: p.Revision, Selection: &in}
		out, work := l.ArchiveAction(t.Context(), j, r, func() bool { return true })
		if work == nil {
			t.Fatal(out)
		}
		defer work.Close()
		return work.Run(t.Context(), func() bool { return true })
	}
	id := l.put(0)
	if out := run(l.s.ID, "site-push", management.Selection{Archive: id, To: l.id}); out.State != agent.Success || !l.has(id) {
		t.Fatal(out)
	}
	if out := run("", "host-backup", management.Selection{Mode: "offsite", To: l.id}); out.State != agent.Success {
		t.Fatal(out)
	}
	l.bucket.Lock()
	l.bucket.Spoil = true
	l.bucket.Unlock()
	if out := run(l.s.ID, "site-push", management.Selection{Archive: l.put(0), To: l.id}); out.State != agent.Failed || out.Info != "copy_failed" {
		t.Fatal(out)
	}
	var code agent.Refusal
	if _, _, err := l.ManagementDeployment(t.Context(), l.s.ID, "site-push", management.Selection{Archive: id, To: uuid.NewString()}); !errors.As(err, &code) || code != "not_found" {
		t.Error(err)
	}
}

// Somebody who stops a job did not meet a problem of the destination.
func TestCopyStopped(t *testing.T) {
	l := copies(t, 7)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.PushBackup(ctx, l.put(0), ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if d := l.named("Hetzner"); d.Failed != "" {
		t.Errorf("%+v", d)
	}
}
