// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sftp"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

// The inventory says which accounts there are. syncSFTP makes the server what it
// says, as often as it runs, so a cut at any moment, a restart of the server and
// a folder that was replaced all end the same way. Package sftp does the work.

func (m SiteManager) sftp() sftp.Service {
	if m.tools.sftp != nil {
		return m.tools.sftp
	}
	return sftp.Server()
}

// sftpWait is how long one change of the accounts waits for another one.
const sftpWait = 30 * time.Second

// sftpState is what the last run of syncSFTP found, for the page.
type sftpState struct {
	mu      sync.Mutex
	problem string
	wrong   map[string]string
	seen    time.Time // The journal was read up to here.
}

// sftpShares are the folders that the accounts of a site see. The project can
// have a folder uploads besides the uploads of the site. It gets another name.
func sftpShares(places []diskPlace) (out []sftp.Share, at []diskPlace) {
	used := func(p string) bool {
		return slices.ContainsFunc(out, func(s sftp.Share) bool {
			return s.Path == p || strings.HasPrefix(s.Path, p+"/") || strings.HasPrefix(p, s.Path+"/")
		})
	}
	for _, p := range places {
		name := "/" + strings.TrimPrefix(p.path, "/")
		if p.kind == placeUploads {
			name = "/uploads"
		} else if p.kind == placeWorking {
			name = workingHome
		} else if p.kind != placeKept {
			continue
		}
		for used(name) {
			name = "/project-" + name[1:]
		}
		out, at = append(out, sftp.Share{Path: name, Owner: siteUser}), append(at, p)
	}
	return
}

// sftpHomes are the folders in which an account can start.
func (m SiteManager) sftpHomes(s site.Site) ([]string, error) {
	if canWork(s) {
		return []string{workingHome}, nil // The first account makes it.
	}
	places, err := m.diskPlaces(s)
	out := []string{}
	shares, _ := sftpShares(places)
	for _, v := range shares {
		out = append(out, v.Path)
	}
	return out, err
}

// syncSFTP makes the system what the inventory says. The inventory is read under
// the lock, so nothing older than the last change is ever applied.
func (m SiteManager) syncSFTP(ctx context.Context) (wrong map[string]error, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	state := &m.disks().sftp
	defer func() {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.problem, state.wrong = sftp.Problem(err), map[string]string{}
		for name, e := range wrong {
			state.wrong[name] = sftp.Problem(e)
		}
	}()
	done, err := m.sftp().Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var rows []inventory.SFTPAccount
	sites := map[string]site.Site{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var err error
		if rows, err = db.SFTPAccounts(""); err != nil || len(rows) == 0 {
			return err
		}
		all, err := db.Sites()
		for _, s := range all {
			if s.ServerID == h.ID {
				sites[s.ID] = s
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	var open []*os.File
	defer func() {
		for _, f := range open {
			f.Close()
		}
	}()
	shares, wrong := map[string][]sftp.Share{}, map[string]error{}
	var list []sftp.Account
	for _, r := range rows {
		s, there := sites[r.Site]
		a := sftp.Account{Name: r.Name, Site: r.Site, UID: r.UID, Key: r.Key, Home: r.Home, On: r.On && there}
		if a.On {
			if _, ok := shares[r.Site]; !ok {
				var held []*os.File
				if shares[r.Site], held, err = m.openShares(s); err != nil {
					wrong[r.Name] = err
				}
				open = append(open, held...)
			}
			a.Shares = shares[r.Site]
			a.On = len(a.Shares) > 0
			if a.On && !slices.ContainsFunc(a.Shares, func(s sftp.Share) bool { return s.Path == a.Home }) {
				a.Home = a.Shares[0].Path
			}
		}
		list = append(list, a)
	}
	broken, err := m.sftp().Apply(ctx, list)
	for name, e := range broken {
		wrong[name] = e
	}
	return wrong, err
}

// openShares opens the folders of a site for its accounts, and sets the mode of
// each back. While something replaces one of them there are none.
func (m SiteManager) openShares(s site.Site) (out []sftp.Share, open []*os.File, err error) {
	lock, err := m.host.siteHandle(s)
	if err != nil {
		return nil, nil, err
	}
	// It stays open with the others, so whoever replaces a folder waits.
	open = append(open, lock)
	err = unix.Flock(descriptor(lock), unix.LOCK_SH|unix.LOCK_NB)
	for n := 0; err != nil && m.disks().held(s.ID) == "" && n < 40; n++ {
		time.Sleep(50 * time.Millisecond) // settleDisks needs only a moment.
		err = unix.Flock(descriptor(lock), unix.LOCK_SH|unix.LOCK_NB)
	}
	if err != nil || m.disks().held(s.ID) != "" {
		return nil, open, nil
	}
	places, err := m.diskPlaces(s)
	if err != nil {
		return nil, open, err
	}
	d := siteDisk{SiteManager: m, site: s, places: places}
	shares, at := sftpShares(places)
	for i, p := range at {
		f, err := d.openPlace(p)
		if errors.Is(err, os.ErrNotExist) {
			continue // Made with the next version.
		}
		if err != nil {
			return nil, open, err
		}
		open = append(open, f)
		if err = topMode(f); err != nil {
			return nil, open, err
		}
		shares[i].Dir = f
		out = append(out, shares[i])
	}
	return out, open, nil
}

// topMode sets the mode of a top folder back. The site owns it, so an account
// can change it.
func topMode(f *os.File) error {
	info, err := f.Stat()
	if err != nil || info.Mode().Perm() == 0700 && info.Mode()&(os.ModeSetgid|os.ModeSetuid|os.ModeSticky) == 0 {
		return err
	}
	return unix.Fchmod(descriptor(f), 0700)
}

// endSFTP ends the connections of a site before one of its folders is replaced.
// The caller holds the files of the site, so syncSFTP does not show them again.
func (m SiteManager) endSFTP(ctx context.Context, s site.Site) error {
	if !m.sftp().Exists() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, sftpWait)
	defer cancel()
	done, err := m.sftp().Lock(ctx)
	if err != nil {
		return err
	}
	defer done()
	return m.sftp().EndSite(ctx, s.ID)
}

// wakeSFTP lets the agent look at the accounts soon.
func (m SiteManager) wakeSFTP() {
	select {
	case m.disks().wake <- struct{}{}:
	default:
	}
}

// serveSFTP keeps the accounts working while the agent runs. After a restart of
// the server it shows the folders and starts the service again.
func (m SiteManager) serveSFTP(ctx context.Context, tick <-chan time.Time) {
	for {
		if _, err := m.syncSFTP(ctx); err == nil {
			m.countLogins(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		case <-m.disks().wake:
		}
	}
}

// countLogins saves when each account came last.
func (m SiteManager) countLogins(ctx context.Context) {
	if !m.sftp().Exists() {
		return
	}
	state := &m.disks().sftp
	state.mu.Lock()
	since := state.seen
	state.mu.Unlock()
	now := time.Now()
	if since.IsZero() {
		since = now.Add(-7 * 24 * time.Hour)
	}
	last, err := m.sftp().Logins(ctx, since)
	if err == nil && len(last) > 0 {
		err = m.atOnce(ctx, func(db *inventory.Store) error { return db.UsedSFTP(last) })
	}
	if err == nil {
		state.mu.Lock()
		state.seen = now.Add(-time.Minute) // The journal can be a little late.
		state.mu.Unlock()
	}
}

var notInName = regexp.MustCompile(`[^a-z0-9_-]`)

// suggestAccount makes a free name from that of the site.
func suggestAccount(domain string, used func(string) bool) string {
	name, _, _ := strings.Cut(domain, ".")
	name = strings.TrimLeft(notInName.ReplaceAllString(name, ""), "0123456789_-")
	name = name[:min(len(name), 24)]
	if name == "" {
		name = "site"
	}
	name += "-files"
	for n, base := 2, name; used(name) && n < 100; n++ {
		name = base + strconv.Itoa(n)
	}
	return name
}

func sftpKey(line string) string {
	k, err := sshkeys.ParsePerson([]byte(line))
	if err != nil {
		return ""
	}
	return sshkeys.Display(k.Fingerprint)
}

// ManagementSFTP reads the panel SSH & SFTP of a site.
func (m SiteManager) ManagementSFTP(ctx context.Context, id string) (management.SFTPAccess, error) {
	out := management.SFTPAccess{Port: sftp.Port, Homes: []string{}, Rows: []management.SFTPAccount{}}
	var s site.Site
	var all []inventory.SFTPAccount
	err := m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		s = found
		ready, err := db.ProtectionReady()
		if err == nil && s.Type == "static" {
			ready, err = db.StaticFilesReady()
		}
		if err != nil {
			return err
		}
		if !ready {
			out.UpgradeCommand, err = db.NextStep()
			return err
		}
		if all, err = db.SFTPAccounts(""); err != nil {
			return err
		}
		if out.LeftOut, err = db.SFTPLeftOut(id); err != nil {
			return err
		}
		out.Host, _, err = db.CIAddress()
		return err
	})
	if err != nil {
		return out, err
	}
	if out.Homes, err = m.sftpHomes(s); err != nil {
		return out, err
	}
	if out.Host == "" {
		out.Host = m.ownAddress()
	}
	if key, err := m.sftp().Identity(); err != nil {
		return out, err
	} else if key != "" {
		out.Fingerprint = sftpKey(key)
	}
	out.First = !slices.ContainsFunc(all, func(a inventory.SFTPAccount) bool { return a.On })
	out.Suggested = suggestAccount(s.Domain, func(name string) bool {
		return slices.ContainsFunc(all, func(a inventory.SFTPAccount) bool { return a.Name == name }) || m.sftp().Free(ctx, name, id) != nil
	})
	state := &m.disks().sftp
	state.mu.Lock()
	defer state.mu.Unlock()
	if !out.First {
		out.Problem = state.problem
	}
	for _, a := range all {
		if a.Site != id {
			continue
		}
		row := management.SFTPAccount{Username: a.Name, Label: a.Label, Fingerprint: sftpKey(a.Key), Home: a.Home, LastUsed: a.LastUsed, On: a.On}
		if a.On {
			row.Problem = state.wrong[a.Name]
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func sftpRefusal(err error) error {
	var code inventory.SFTPRefusal
	if errors.As(err, &code) {
		err = errors.Join(agent.Refusal(code), err)
		if code == inventory.SFTPTaken {
			err = site.InField(management.FieldUsername, err)
		}
		return err
	}
	var wrong sftp.Refusal
	if errors.As(err, &wrong) {
		err = errors.Join(agent.Refusal(wrong), err)
		if wrong == sftp.NameTaken {
			err = site.InField(management.FieldUsername, err)
		}
	}
	return err
}

func validLabel(v string) bool {
	return v != "" && len(v) <= 64 && utf8.ValidString(v) && strings.TrimSpace(v) == v && !strings.ContainsFunc(v, func(r rune) bool { return !unicode.IsPrint(r) })
}

// checkSFTP reads the account as it is, and makes of it what the change asks for.
// The review and the change itself both come through here.
func (m SiteManager) checkSFTP(ctx context.Context, db *inventory.Store, s site.Site, op string, in *management.SFTPInput) (before, next inventory.SFTPAccount, all []inventory.SFTPAccount, err error) {
	const invalid = agent.Refusal("invalid")
	if in == nil || !s.Container() && s.Type != "static" {
		return before, next, nil, invalid
	}
	if s.Type == "static" {
		if err = workingReady(db, s); err != nil {
			return before, next, nil, err
		}
	}
	if ready, e := db.ProtectionReady(); e != nil {
		return before, next, nil, e
	} else if !ready {
		return before, next, nil, agent.Refusal("upgrade_needed")
	}
	if !inventory.ValidAccount(in.Username) {
		return before, next, nil, site.InField(management.FieldUsername, invalid)
	}
	if all, err = db.SFTPAccounts(""); err != nil {
		return
	}
	i := slices.IndexFunc(all, func(a inventory.SFTPAccount) bool { return a.Name == in.Username })
	if op == management.AddSFTP {
		if i >= 0 {
			return before, next, all, inventory.SFTPTaken
		}
		if err = m.sftp().Free(ctx, in.Username, s.ID); err != nil {
			return
		}
		mine := 0
		for _, a := range all {
			if a.Site == s.ID {
				mine++
			}
		}
		if mine >= inventory.MaxSFTPAccounts {
			return before, next, all, inventory.SFTPMany
		}
		next = inventory.SFTPAccount{Name: in.Username, Site: s.ID}
	} else {
		if i < 0 || all[i].Site != s.ID {
			return before, next, all, inventory.SFTPMissing
		}
		before, next = all[i], all[i]
	}
	if op != management.StartSFTP {
		next.Label, next.Home = in.Label, in.Home
	} else if before.On {
		return before, next, all, inventory.SFTPChanged
	} else if err = m.sftp().Free(ctx, in.Username, s.ID); err != nil {
		return
	}
	if op == management.AddSFTP || op == management.ChangeSFTP {
		next.Key = in.PublicKey
	}
	// All of it counts again, also what a restored backup brought.
	if op != management.StartSFTP && !validLabel(next.Label) {
		return before, next, all, site.InField(management.FieldLabel, invalid)
	}
	if op != management.EditSFTP {
		key, e := sshkeys.ParsePerson([]byte(next.Key))
		if e != nil {
			return before, next, all, site.InField(management.FieldKey, invalid)
		}
		next.Key = key.Line
	}
	homes, err := m.sftpHomes(s)
	if err != nil {
		return
	}
	if len(homes) == 0 {
		return before, next, all, agent.Refusal("no_folder")
	}
	if !slices.Contains(homes, next.Home) {
		return before, next, all, site.InField(management.FieldHome, invalid)
	}
	next.On = next.On || op != management.ChangeSFTP
	return before, next, all, nil
}

func (m SiteManager) sftpPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	before, next, all, err := m.checkSFTP(ctx, db, s, p.Action, in.SFTP)
	if err != nil {
		return p, sftpRefusal(err)
	}
	p.Scope = s.EnvironmentName
	p.SFTP = &management.SFTPReview{Username: next.Name, Label: next.Label, Home: next.Home, Fingerprint: sftpKey(next.Key),
		Opens: next.On && !slices.ContainsFunc(all, func(a inventory.SFTPAccount) bool { return a.On })}
	if p.Action == management.ChangeSFTP {
		p.SFTP.Before = sftpKey(before.Key)
	}
	before.LastUsed, next.LastUsed = "", ""
	p.Plan = planHash("sftp/v1", b.Server, b.Inventory, p.Action, s.ID, s.Revision, s.Mode, before, next, p.SFTP.Opens)
	return p, nil
}

// changeSFTP saves an account that lets somebody in, and answers only when it
// works. If the server refuses it, the account is what it was before.
func (m SiteManager) changeSFTP(ctx context.Context, r agent.Request) error {
	if r.Selection == nil {
		return agent.Refusal("invalid")
	}
	var before, next inventory.SFTPAccount
	err := m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) (err error) {
		var all []inventory.SFTPAccount
		if before, next, all, err = m.checkSFTP(ctx, db, s, r.Operation, r.Selection.SFTP); err != nil {
			return err
		}
		if next.On && canWork(s) {
			if err = m.startWorking(ctx, s); err != nil {
				return err
			}
		}
		if next.UID, err = m.sftpNumber(ctx, next, all); err != nil {
			return err
		}
		return db.SaveSFTP(before, next)
	})
	if err != nil {
		return sftpRefusal(err)
	}
	wrong, err := m.syncSFTP(ctx)
	if !next.On || err == nil && wrong[next.Name] == nil {
		return nil
	}
	err = errors.Join(err, wrong[next.Name])
	if sftp.Problem(err) == string(sftp.Failed) {
		err = errors.Join(sftp.Failed, err)
	}
	undo := m.atOnce(context.WithoutCancel(ctx), func(db *inventory.Store) error {
		if before.Name != "" {
			return db.SaveSFTP(next, before)
		}
		return errors.Join(db.StopSFTP(next.Site, next.Name), db.RemoveSFTP(next.Site, next.Name))
	})
	_, _ = m.syncSFTP(context.WithoutCancel(ctx))
	return errors.Join(sftpRefusal(err), undo)
}

// sftpNumber keeps the number of an account, unless it has none yet or somebody
// else got it.
func (m SiteManager) sftpNumber(ctx context.Context, a inventory.SFTPAccount, all []inventory.SFTPAccount) (int, error) {
	users, err := m.sftp().Users(a.Site)
	if err != nil {
		return 0, err
	}
	var used []int
	for _, o := range all {
		if o.Name != a.Name && o.UID != 0 {
			used = append(used, o.UID)
		}
	}
	// A user of this account is there already.
	if n := users[a.Name]; n != 0 && !slices.Contains(used, n) {
		return n, nil
	}
	return m.sftp().Number(ctx, used)
}

// ManagementSFTPChange makes one change at once.
func (m SiteManager) ManagementSFTPChange(ctx context.Context, id, action string, in management.SFTPInput) error {
	var err error
	check := func(db *inventory.Store, s site.Site) error {
		if action == management.EditSFTP {
			_, _, _, err := m.checkSFTP(ctx, db, s, action, &in)
			return err
		}
		list, err := db.SFTPAccounts(id)
		if err == nil && !slices.ContainsFunc(list, func(a inventory.SFTPAccount) bool { return a.Name == in.Username }) {
			err = inventory.SFTPMissing
		}
		return err
	}
	if err = m.deploymentRead(ctx, id, check); err != nil {
		return sftpRefusal(err)
	}
	switch action {
	case management.EditSFTP:
		if err = m.atOnce(ctx, func(db *inventory.Store) error { return db.EditSFTP(id, in.Username, in.Label, in.Home) }); err == nil {
			_, _ = m.syncSFTP(ctx) // The page names what does not work.
		}
	case management.StopSFTP:
		err = m.stopSFTP(ctx, id, in.Username)
	case management.RemoveSFTP:
		if err = m.stopSFTP(ctx, id, in.Username); err == nil {
			err = m.removeSFTP(ctx, id, in.Username)
		}
	default:
		err = agent.Refusal("invalid")
	}
	return sftpRefusal(err)
}

// stopSFTP turns an account off and ends its connections before it answers.
func (m SiteManager) stopSFTP(ctx context.Context, id, name string) error {
	if err := m.atOnce(ctx, func(db *inventory.Store) error { return db.StopSFTP(id, name) }); err != nil {
		return err
	}
	if err := m.endAccount(ctx, name); err != nil {
		return err
	}
	// The service or another account can have a problem of its own, which the
	// page names. This account is over.
	_, _ = m.syncSFTP(ctx)
	return nil
}

func (m SiteManager) endAccount(ctx context.Context, name string) error {
	wait, cancel := context.WithTimeout(ctx, sftpWait)
	defer cancel()
	done, err := m.sftp().Lock(wait)
	if err != nil {
		return errors.Join(sftp.Failed, err)
	}
	defer done()
	if err = m.sftp().End(wait, name); err != nil {
		return errors.Join(sftp.Failed, err)
	}
	return nil
}

func (m SiteManager) removeSFTP(ctx context.Context, id, name string) error {
	wait, cancel := context.WithTimeout(ctx, sftpWait)
	defer cancel()
	done, err := m.sftp().Lock(wait)
	if err != nil {
		return err
	}
	defer done()
	if err = m.sftp().Forget(wait, name, id); err != nil {
		return errors.Join(sftp.Failed, err)
	}
	return m.atOnce(ctx, func(db *inventory.Store) error { return db.RemoveSFTP(id, name) })
}

// accounts are the steps of a final deletion for the users of its accounts.
func (x purgeRunner) accounts(id string) (out []purgeAction, err error) {
	service := x.manager.sftp()
	users, err := service.Users(id)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(users))
	for name := range users {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		a := action("sftp_user", "remove the user "+name, []any{name, users[name]}, func(ctx context.Context) error {
			wait, cancel := context.WithTimeout(ctx, sftpWait)
			defer cancel()
			done, err := service.Lock(wait)
			if err != nil {
				return err
			}
			defer done()
			if err = service.Forget(wait, name, id); err != nil {
				return err
			}
			if left, err := service.Users(id); err != nil || left[name] != 0 {
				return errors.Join(err, errPurgeChanged)
			}
			return nil
		})
		a.shown = "the system user " + name + " of an SFTP account"
		out = append(out, a)
	}
	return out, nil
}

// ErrSFTPWarning stops no site.
var ErrSFTPWarning = errors.New("SFTP accounts do not work")

// sftpHealth looks at the service once an account is on.
func (m SiteManager) sftpHealth() []Check {
	on := false
	err := m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.SFTPAccounts("")
		on = slices.ContainsFunc(list, func(a inventory.SFTPAccount) bool { return a.On })
		return err
	})
	if err == nil && !on {
		return nil
	}
	c := Check{Name: "SFTP service"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err == nil && !m.sftp().Active(ctx) {
		err = sftp.Failed
	}
	if err != nil {
		c.Err = errors.Join(ErrSFTPWarning, err)
	}
	return []Check{c}
}
