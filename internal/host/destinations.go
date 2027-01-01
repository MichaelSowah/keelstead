// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

var copyReasons = destination.Reasons()

var _ agent.StorageHost = SiteManager{}

// place is a destination as it is now. ID is empty for the one of offsite.json,
// which only root changes, in its file.
type place struct {
	inventory.Destination
	settings destination.Settings
	// digest changes with everything that decides where a copy goes.
	digest string
}

func (p place) file() bool { return p.ID == "" }

func fileName(id string) bool { return id == "" || id == management.FileDestination }

// savedPlace is the destination that a schedule keeps in the inventory. The one
// of offsite.json is not in it.
func savedPlace(in management.Selection) string {
	if in.Mode != "offsite" || fileName(in.To) {
		return ""
	}
	return in.To
}

func (m SiteManager) placeIn(db *inventory.Store, id string) (place, error) {
	if fileName(id) {
		_, digest, err := m.host.reviewedRemote()
		if err != nil {
			err = fmt.Errorf("configure off-site backups: %w", err)
		}
		return place{digest: digest}, err
	}
	d, err := db.Destination(id)
	if err != nil {
		return place{}, err
	}
	return placeOf(d)
}

func placeOf(d inventory.Destination) (p place, err error) {
	p.Destination = d
	if err = json.Unmarshal([]byte(d.Settings), &p.settings); err != nil {
		return p, errors.New("cannot read the settings of this destination; save it again")
	}
	p.settings.Kind = d.Kind
	p.digest = planHash("destination/v1", d.ID, d.Kind, d.Settings, d.Changed)
	return p, nil
}

func placeRefusal(err error) error {
	if errors.Is(err, site.ErrMissing) {
		return agent.Refusal("not_found")
	}
	return agent.Refusal("unavailable")
}

// placeNamed finds the ID for a name on the command line.
func (m SiteManager) placeNamed(db *inventory.Store, name string) (string, error) {
	list, err := db.Destinations()
	if err != nil {
		return "", err
	}
	for _, d := range list {
		if strings.EqualFold(d.Name, name) {
			return d.ID, nil
		}
	}
	if strings.EqualFold(name, management.FileDestinationName) || name == management.FileDestination {
		return management.FileDestination, nil
	}
	return "", fmt.Errorf("no destination with the name %q; the dashboard lists them under Backups", name)
}

// scheduledPlace is where a schedule sends its copies.
func scheduledPlace(db *inventory.Store, schedule string) (string, error) {
	row, _, err := scheduleByID(db, schedule)
	return cmp.Or(row.Destination, management.FileDestination), err
}

func scheduleByID(db *inventory.Store, id string) (row inventory.BackupSchedule, scope string, err error) {
	all, err := db.BackupSchedules()
	if err != nil || id == "" {
		return row, "", err
	}
	for site, b := range all {
		if b.ID == id {
			return b, scopeOf(site), nil
		}
	}
	return row, "", nil
}

// placeSecret is what a saved destination needs to sign in.
func (m SiteManager) placeSecret(db *inventory.Store, p place) (c destination.Secret, err error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return c, err
	}
	defer clear(key)
	if p.settings.OwnKey {
		c.Signer, _, err = destination.OwnKey(key)
		return c, err
	}
	raw, err := db.Secret(key, inventory.DestinationScope(p.ID))
	if err != nil {
		return c, err
	}
	defer clear(raw)
	if json.Unmarshal(raw, &c) != nil {
		return destination.Secret{}, errors.New("cannot read the access to this destination; save it again")
	}
	return c, nil
}

func (m SiteManager) openPlace(ctx context.Context, p place) (destination.Store, error) {
	if p.file() {
		raw, err := os.ReadFile(filepath.Join(m.host.config, "offsite.json"))
		if err != nil {
			return nil, err
		}
		defer clear(raw)
		return destination.OpenFile(raw)
	}
	var secret destination.Secret
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		secret, e = m.placeSecret(db, p)
		return e
	})
	if err != nil {
		return nil, err
	}
	return destination.Open(ctx, p.settings, secret)
}

// useDestination holds a destination while something is sent to it. Several can
// do that at once. Whoever deletes there, moves it or removes it is alone.
func (l layout) useDestination(id string, alone bool) (*os.File, error) {
	dir := filepath.Join(l.data, "destinations")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if err := private(dir, true); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, id), os.O_RDONLY|os.O_CREATE|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	how := unix.LOCK_SH
	if alone {
		how = unix.LOCK_EX
	}
	if err = unix.Flock(int(f.Fd()), how|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errDestinationBusy
	}
	return f, nil
}

var errDestinationBusy = fmt.Errorf("another transfer is using this destination; try again when it has ended: %w", agent.Refusal("destination_busy"))

// noteCopy writes a few words about a copy. It waits for a change that runs, but
// not for other backups. A transfer that ended is noted even if its job was
// stopped at the same moment.
func (m SiteManager) noteCopy(ctx context.Context, write func(context.Context, *inventory.Store) error) error {
	ctx, cancel := context.WithTimeout(asCaller(context.WithoutCancel(ctx), ciWriter), 10*time.Minute)
	defer cancel()
	return m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error { return write(ctx, db) })
}

// sendTo copies one checked backup. The list of copies gets it before anything is
// sent, so nothing of ours can be at a destination without an entry.
func (m SiteManager) sendTo(ctx context.Context, to place, r Receipt) error {
	if to.file() {
		return m.sendToFile(ctx, to, r)
	}
	using, err := m.host.useDestination(to.ID, false)
	if err != nil {
		return err
	}
	defer using.Close()
	// Opening sends nothing of the backup, so a wrong password needs no entry.
	store, err := m.openPlace(ctx, to)
	if err != nil {
		return stoppedOr(ctx, err)
	}
	defer store.Close()
	row := inventory.RemoteCopy{Destination: to.ID, Backup: r.ID, Scope: r.Scope, Size: r.Size}
	var again bool
	err = m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error {
		now, err := m.placeIn(db, to.ID)
		if err != nil || now.digest != to.digest {
			return errors.New("destination changed")
		}
		// It belongs to its schedule only where that schedule sends its copies.
		if b, _, err := scheduleByID(db, r.Schedule); err != nil {
			return err
		} else if b.Destination == to.ID {
			row.Schedule = b.ID
		}
		again, err = db.StartCopy(ctx, row)
		return err
	})
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(m.host.backups(), r.ID, backup.Archive))
	if err != nil {
		return err
	}
	defer file.Close()
	err = destination.Push(ctx, store, destination.Backup{ID: r.ID, Archive: file, Size: r.Size, SHA256: r.SHA256, Receipt: data, Retry: again, Started: func(upload string) error {
		return m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error {
			return db.NoteUpload(ctx, to.ID, r.ID, upload)
		})
	}})
	if err != nil {
		return stoppedOr(ctx, err)
	}
	return m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error { return db.KeepCopy(ctx, to.ID, r.ID) })
}

// stoppedOr tells a transfer that somebody stopped from one that failed.
func stoppedOr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// sendToFile is the way from before there were saved destinations. Nothing there
// is listed or deleted.
func (m SiteManager) sendToFile(ctx context.Context, to place, r Receipt) error {
	remote, digest, err := m.host.reviewedRemote()
	if err != nil || digest != to.digest {
		return errors.New("destination changed")
	}
	return m.sendChecked(backup.WithSendGuard(ctx, func() bool {
		_, now, e := m.host.reviewedRemote()
		return e == nil && now == digest && backup.MaySend(ctx)
	}), remote, r)
}

// dueCopies picks what a schedule no longer keeps at a destination. copies has
// the newest first. Of each site the newest two stay whatever their age, and
// never anything that is not surely this schedule's own.
func dueCopies(copies []inventory.RemoteCopy, schedule string, set management.ScheduleSettings, now time.Time) (due []string) {
	if set.Retention == 0 || schedule == "" {
		return nil
	}
	period := time.Duration(set.Retention) * 24 * time.Hour
	kept := map[string]int{}
	for _, c := range copies {
		if c.Schedule != schedule || c.State != inventory.CopyKept {
			continue
		}
		sent, err := time.Parse(time.DateTime, c.Sent)
		if err != nil || sent.After(now) {
			continue
		}
		if kept[c.Scope] >= max(2, set.Copies()) && now.Sub(sent) >= period-retentionSlack {
			due = append(due, c.Backup)
			continue
		}
		kept[c.Scope]++
	}
	slices.Reverse(due) // The oldest goes first.
	return due
}

// cleanCopies deletes the copies whose time is over, and what transfers and
// deletions that were cut off left behind. It comes after a transfer of the
// schedule, also after a failed one: a full destination has room again then.
func (m SiteManager) cleanCopies(ctx context.Context, scope string, now time.Time) error {
	var to place
	var schedule string
	var set management.ScheduleSettings
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		row, err := db.BackupSchedule(rowSite(scope))
		if err != nil || row.Destination == "" {
			return err
		}
		if to, err = m.placeIn(db, row.Destination); err != nil {
			return err
		}
		schedule = row.ID
		set = management.ScheduleSettings{Frequency: strings.ToUpper(row.Kind[:1]) + row.Kind[1:], Retention: to.Keep}
		return nil
	})
	if err != nil || to.file() {
		return err
	}
	using, err := m.host.useDestination(to.ID, true)
	if errors.Is(err, errDestinationBusy) {
		return nil // The next run does it.
	}
	if err != nil {
		return err
	}
	defer using.Close()
	a := Attempt{ID: uuid.NewString(), Kind: retentionKind, Scope: scope, Destination: to.ID}
	if err = m.cleanPlace(ctx, to, schedule, set, now); err != nil {
		// The page shows it until the next complete run.
		_, err = m.trackAttempt(a, func() (Receipt, error) { return Receipt{}, err })
	}
	return err
}

func (m SiteManager) cleanPlace(ctx context.Context, to place, schedule string, set management.ScheduleSettings, now time.Time) error {
	// Nobody sends to it now, so an entry that is still sending was cut off. Read
	// the list again, because one may have ended since.
	var copies []inventory.RemoteCopy
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		copies, err = db.RemoteCopies(to.ID)
		return err
	})
	if err != nil {
		return err
	}
	due := dueCopies(copies, schedule, set, now)
	leaving := slices.DeleteFunc(slices.Clone(copies), func(c inventory.RemoteCopy) bool {
		if c.State == inventory.CopyKept {
			return !slices.Contains(due, c.Backup)
		}
		// Without a period the access may not be able to delete. An upload in parts
		// can be ended all the same.
		return to.Keep == 0 && c.Upload == ""
	})
	if len(leaving) == 0 {
		return nil
	}
	slices.Reverse(leaving)
	if len(due) > 0 {
		if err = m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error { return db.LeaveCopies(ctx, to.ID, due) }); err != nil {
			return err
		}
	}
	store, err := m.openPlace(ctx, to)
	if err != nil {
		return err
	}
	defer store.Close()
	for _, c := range leaving {
		if err = retentionStep(ctx, "copy"); err != nil {
			return err
		}
		whole := false
		if c.State == inventory.CopySending {
			// It may have ended just before the server stopped.
			if whole, err = destination.Complete(ctx, store, c.Backup); err != nil {
				return err
			}
		}
		if whole {
			err = m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error { return db.KeepCopy(ctx, to.ID, c.Backup) })
		} else if to.Keep == 0 {
			// Its parts cost money, but nobody loses a backup if they stay.
			if destination.Abandon(ctx, store, c.Backup, c.Upload) == nil {
				err = m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error { return db.NoteUpload(ctx, to.ID, c.Backup, "") })
			}
		} else if err = destination.Remove(ctx, store, c.Backup, c.Upload); err == nil {
			err = m.noteCopy(ctx, func(ctx context.Context, db *inventory.Store) error { return db.ForgetCopy(ctx, to.ID, c.Backup) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ManagementDestinationKey asks an SFTP server which key it shows. Nothing else
// is sent.
func (m SiteManager) ManagementDestinationKey(ctx context.Context, server string, port int) (string, error) {
	fingerprint, _, err := destination.LookUpHostKey(ctx, server, port)
	return fingerprint, err
}

// newPlace is a form that fits what is saved, with the access for it.
type newPlace struct {
	inventory.Destination
	settings destination.Settings
	secret   destination.Secret
	old      *place // nil for a new one
}

// ManagementDestinationCheck finds what is wrong with a form without asking the
// destination.
func (m SiteManager) ManagementDestinationCheck(ctx context.Context, in management.DestinationInput) error {
	_, err := m.newPlace(ctx, in)
	return err
}

func (m SiteManager) newPlace(ctx context.Context, in management.DestinationInput) (n newPlace, err error) {
	n.Destination = inventory.Destination{ID: cmp.Or(in.ID, uuid.NewString()), Name: in.Name, Keep: in.Keep}
	n.settings = settingsOf(in)
	n.Kind = n.settings.Kind
	if err = n.settings.Validate(); err != nil {
		return n, err
	}
	var saved destination.Secret
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if err := serverReady(db); err != nil {
			return err
		}
		list, err := db.Destinations()
		if err != nil {
			return err
		}
		if management.ReservedDestination(in.Name) || slices.ContainsFunc(list, func(d inventory.Destination) bool { return d.ID != n.ID && strings.EqualFold(d.Name, in.Name) }) {
			return agent.Refusal("name_taken")
		}
		if in.ID == "" {
			return nil
		}
		was, err := m.placeIn(db, in.ID)
		if err != nil {
			return err
		}
		n.old = &was
		if was.settings.SameAccess(n.settings) && !n.settings.OwnKey {
			saved, err = m.placeSecret(db, was)
		}
		return err
	})
	if err != nil {
		return n, err
	}
	if n.settings.OwnKey {
		key, err := os.ReadFile(m.host.key())
		if err != nil {
			return n, err
		}
		defer clear(key)
		if n.secret.Signer, _, err = destination.OwnKey(key); err != nil {
			return n, err
		}
	} else if n.secret = (destination.Secret{AccessKey: in.AccessKey, SecretKey: in.SecretKey, Password: in.Secret}); n.secret == (destination.Secret{}) {
		n.secret = saved
	}
	return n, n.settings.Complete(n.secret)
}

// serverReady refuses settings of the server in an inventory from before them.
func serverReady(db *inventory.Store) error {
	ready, err := db.ServerReady()
	if err != nil || ready {
		return err
	}
	command, err := db.NextStep()
	return errors.Join(&management.RoutingError{Code: "upgrade_required", Command: command}, err)
}

// ManagementDestinationSave tests a destination with the access from the form and
// saves it only if everything worked. allow is asked once more right before that.
// left says that the test file stays there.
func (m SiteManager) ManagementDestinationSave(ctx context.Context, in management.DestinationInput, step func(string), allow func() error) (left bool, err error) {
	n, err := m.newPlace(ctx, in)
	if err != nil {
		return false, err
	}
	if n.Kind == destination.SFTP {
		if n.old != nil && n.old.settings.SameServer(n.settings) {
			n.settings.HostKey = n.old.settings.HostKey
		} else {
			fingerprint, line, e := destination.LookUpHostKey(ctx, n.settings.Server, n.settings.Port)
			if e != nil {
				return false, e
			}
			if fingerprint != in.Fingerprint {
				return false, destination.HostKey
			}
			n.settings.HostKey = line
		}
	}
	moved := n.old != nil && !n.old.settings.SamePlace(n.settings)
	if moved {
		using, e := m.host.useDestination(n.ID, true)
		if e != nil {
			return false, e
		}
		defer using.Close()
	}
	step(destination.StepWrite)
	store, err := destination.Open(ctx, n.settings, n.secret)
	if err != nil {
		return false, err
	}
	defer store.Close()
	if left, err = destination.Test(ctx, store, in.Keep != 0, step); err != nil {
		return left, err
	}
	data, err := json.Marshal(n.settings)
	if err != nil {
		return left, err
	}
	n.Settings = string(data)
	var sealed []byte
	if !n.settings.OwnKey {
		if sealed, err = json.Marshal(n.secret); err != nil {
			return left, err
		}
		defer clear(sealed)
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return left, err
	}
	defer clear(key)
	if err = allow(); err != nil {
		return left, err
	}
	return left, m.saveServer(ctx, func(ctx context.Context, db *inventory.Store) error {
		if n.old == nil {
			return db.AddDestination(ctx, key, n.Destination, sealed)
		}
		now, err := m.placeIn(db, n.ID)
		if err != nil || now.digest != n.old.digest {
			return errors.Join(agent.Refusal("stale_plan"), err)
		}
		return db.ReplaceDestination(ctx, key, n.Destination, sealed, moved)
	})
}

// saveServer writes settings of the whole server, unless somebody else is busy
// for too long.
func (m SiteManager) saveServer(ctx context.Context, write func(context.Context, *inventory.Store) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := m.inventoryContext(asCaller(ctx, interactive), true, func(db *inventory.Store, _ inventory.Server) error { return write(ctx, db) })
	switch {
	case errors.Is(err, site.ErrConflict):
		return agent.Refusal("name_taken")
	case errors.Is(err, inventory.ErrInUse):
		return agent.Refusal("destination_used")
	case errors.Is(err, ErrAdmissionTimeout):
		return agent.Refusal("busy")
	}
	return err
}

func settingsOf(in management.DestinationInput) destination.Settings {
	s := destination.Settings{Kind: kindOfType[in.Type]}
	switch s.Kind {
	case destination.S3:
		s.Provider, s.Endpoint, s.Region, s.Bucket, s.Folder = in.Provider, in.Endpoint, in.Region, in.Bucket, in.Folder
	case destination.SFTP:
		s.Server, s.Port, s.User, s.Folder, s.OwnKey = in.Server, in.Port, in.User, in.Folder, in.Auth == management.DestinationKeyLogin
	case destination.WebDAV:
		s.Address, s.User = in.Address, in.User
	}
	return s
}

var kindOfType = map[string]string{"S3": destination.S3, "SFTP": destination.SFTP, "WebDAV": destination.WebDAV}

func typeOfKind(kind string) string {
	for name, k := range kindOfType {
		if k == kind {
			return name
		}
	}
	return ""
}

// ManagementDestinationTest does the same with the saved access and changes
// nothing.
func (m SiteManager) ManagementDestinationTest(ctx context.Context, id string, step func(string)) (left bool, err error) {
	var p place
	if err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		p, e = m.placeIn(db, id)
		return e
	}); err != nil {
		return false, err
	}
	step(destination.StepWrite)
	store, err := m.openPlace(ctx, p)
	if err != nil {
		return false, err
	}
	defer store.Close()
	return destination.Test(ctx, store, p.Keep != 0, step)
}

// ManagementDestinationRemove forgets a destination and its access. The copies
// there stay.
func (m SiteManager) ManagementDestinationRemove(ctx context.Context, id string) error {
	if fileName(id) {
		return agent.Refusal("invalid")
	}
	using, err := m.host.useDestination(id, true)
	if err != nil {
		return err
	}
	defer using.Close()
	if err = m.saveServer(ctx, func(ctx context.Context, db *inventory.Store) error { return db.RemoveDestination(ctx, id) }); err == nil {
		_ = os.Remove(filepath.Join(m.host.data, "destinations", id))
	}
	return err
}

// destinationNames is the choice for a backup or a schedule. Nobody learns an
// address from it.
func (m SiteManager) destinationNames(db *inventory.Store) ([]management.DestinationName, error) {
	list, err := db.Destinations()
	if err != nil {
		return nil, err
	}
	names := make([]management.DestinationName, 0, len(list)+1)
	if _, _, err = m.host.reviewedRemote(); err == nil {
		names = append(names, management.DestinationName{ID: management.FileDestination, Name: management.FileDestinationName})
	}
	for _, d := range list {
		names = append(names, management.DestinationName{ID: d.ID, Name: d.Name})
	}
	return names, nil
}

// ManagementDestinations is the page Destinations. It has no secret.
func (m SiteManager) ManagementDestinations(ctx context.Context) (out management.DestinationList, err error) {
	out.Items = []management.Destination{}
	var list []inventory.Destination
	var copies []inventory.RemoteCopy
	var names map[string]string
	var schedules map[string]inventory.BackupSchedule
	var server string
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
		server = h.ID
		ready, e := db.ServerReady()
		if e != nil {
			return e
		}
		if !ready {
			if out.Upgrade, e = db.NextStep(); e != nil {
				return e
			}
		}
		if list, e = db.Destinations(); e != nil {
			return e
		}
		if copies, e = db.RemoteCopies(""); e != nil {
			return e
		}
		if schedules, e = db.BackupSchedules(); e != nil {
			return e
		}
		sites, e := db.Sites()
		names = map[string]string{"": "Server"}
		for _, s := range sites {
			names[s.ID] = s.Domain
		}
		return e
	})
	if err != nil {
		return out, err
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return out, err
	}
	defer clear(key)
	if _, out.PublicKey, err = destination.OwnKey(key); err != nil {
		return out, err
	}
	history, err := m.BackupHistory()
	if err != nil {
		return out, err
	}
	if row, found := m.fileDestination(); found {
		// Its schedules are known only to their timers.
		for id, b := range schedules {
			if disk, e := timerFor(server, id).disk(); e == nil && disk.Offsite && b.Destination == "" && disk.timer {
				row.Schedules = append(row.Schedules, names[id])
			}
		}
		for _, a := range history {
			if a.Kind == "offsite" && a.Destination == "" && a.State == "complete" {
				row.LastAt = utcTime(a.Finished)
				break
			}
		}
		out.Items = append(out.Items, row)
	}
	for _, d := range list {
		p, e := placeOf(d)
		if e != nil {
			return out, e
		}
		row := shownDestination(p)
		for id, b := range schedules {
			if b.Destination == d.ID {
				row.Schedules = append(row.Schedules, names[id])
			}
		}
		for _, c := range copies {
			if c.Destination == d.ID && c.State == inventory.CopyKept {
				row.LastAt = utc(c.Sent)
				break
			}
		}
		out.Items = append(out.Items, row)
	}
	for i := range out.Items {
		row := &out.Items[i]
		slices.Sort(row.Schedules)
		id := row.ID
		if row.Fixed {
			id = ""
		}
		for _, a := range history {
			if a.Kind == "offsite" && a.Destination == id && a.State != "unfinished" {
				if a.State == "failed" {
					row.Failed = cmp.Or(a.Reason, "other")
				}
				break
			}
		}
	}
	return out, nil
}

func utcTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func shownDestination(p place) management.Destination {
	s := p.settings
	row := management.Destination{ID: p.ID, Name: p.Name, Type: typeOfKind(p.Kind), Address: s.Place(), Keep: p.Keep, Schedules: []string{},
		Provider: s.Provider, Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Folder: s.Folder, Server: s.Server, Port: s.Port, User: s.User}
	if s.Kind == destination.SFTP {
		row.Auth = management.DestinationPasswordLogin
		if s.OwnKey {
			row.Auth = management.DestinationKeyLogin
		}
	}
	return row
}

// fileDestination is offsite.json as a row. Only the name of its server is shown,
// because a folder in the address can be a secret.
func (m SiteManager) fileDestination() (row management.Destination, found bool) {
	budget := metadataBudget(metadataLimit)
	raw, err := budget.read(filepath.Join(m.host.config, "offsite.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return row, false
	}
	defer clear(raw)
	row = management.Destination{ID: management.FileDestination, Name: management.FileDestinationName, Type: "WebDAV", Schedules: []string{}, Fixed: true}
	if _, e := backup.NewRemote(raw); err != nil || e != nil {
		row.Failed = "invalid"
		return row, true
	}
	row.Address = destination.FileHost(bytes.Clone(raw))
	return row, true
}
