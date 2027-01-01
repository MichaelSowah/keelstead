// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type scheduler struct {
	offsite bool
	// to names a saved destination. Without one the copies go where they went
	// before, or to the one of offsite.json.
	to string
	// keep is how many days its backups stay. Without it the present choice does.
	keep *int
	dir  string
	ctl  func(...string) error
}

func systemTimers(out io.Writer) scheduler {
	return scheduler{dir: "/etc/systemd/system", ctl: func(args ...string) error { return system(out, "/usr/bin/systemctl", args...) }}
}

// ScheduleBackup takes a calendar, see ScheduleSettings.Calendar. Without keep
// the backups stay as long as before.
func (m SiteManager) ScheduleBackup(domain, calendar string, keep *int, offsite bool, to string, out io.Writer) (string, management.ScheduleSettings, error) {
	t := systemTimers(out)
	t.offsite, t.keep, t.to = offsite, keep, to
	return m.schedule(domain, calendar, t)
}
func (m SiteManager) UnscheduleBackup(id string, out io.Writer) error {
	if !backup.ValidID(id) {
		return errors.New("invalid schedule ID")
	}
	return m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		if e := m.checkTimerReservation(id); e != nil {
			return e
		}
		target, _, e := db.PendingPurge()
		if e != nil {
			return e
		}
		if id == target {
			return errors.New("schedule reserved by interrupted purge")
		}
		return m.unschedule(db, h, id, systemTimers(out))
	})
}

// unschedule turns the timer off before it forgets the schedule.
func (m SiteManager) unschedule(db *inventory.Store, h inventory.Server, id string, t scheduler) error {
	if e := t.disable(id); e != nil {
		return e
	}
	if id == h.ID {
		id = ""
	}
	return db.RemoveBackupSchedule(id)
}

func (m SiteManager) schedule(domain, calendar string, t scheduler) (id string, set management.ScheduleSettings, err error) {
	set, ok := management.ReadCalendar(calendar)
	if !ok {
		return "", set, errors.New("use --hourly=MM, --daily=HH:MM or --weekly=DAY@HH:MM in UTC")
	}
	set.Enabled = true
	err = m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		scope := "host"
		id = h.ID
		if domain != "" {
			d, err := site.Domain(domain)
			if err != nil {
				return err
			}
			s, err := db.Site(d)
			if err != nil {
				return err
			}
			if s.ServerID != h.ID {
				return errors.New("wrong server")
			}
			id = s.ID
			scope = s.ID
		}
		if e := m.checkTimerReservation(id); e != nil {
			return e
		}
		return m.installSchedule(db, h, id, scope, &set, t)
	})
	return id, set, err
}

func (m SiteManager) installSchedule(db *inventory.Store, h inventory.Server, id, scope string, set *management.ScheduleSettings, t scheduler) error {
	key := rowSite(scope)
	row, facts, err := m.scheduleFacts(context.Background(), db, h, key)
	if err != nil {
		return err
	}
	set.Retention = row.Keep
	if t.keep != nil {
		set.Retention = *t.keep
	}
	if !set.Valid() {
		if set.Frequency == management.Weekly {
			return errors.New("a weekly schedule keeps its backups for 14, 30 or 90 days, or use --keep=manual")
		}
		return errors.New("a schedule keeps its backups for 7, 14, 30 or 90 days, or use --keep=manual")
	}
	if _, err = checkSchedule(row, facts, *set); err != nil {
		return err
	}
	to := ""
	if t.offsite {
		if to = row.Destination; t.to != "" {
			if to, err = m.placeNamed(db, t.to); err != nil {
				return err
			}
		}
		if _, err = m.placeIn(db, to); err != nil {
			return err
		}
		if to == management.FileDestination {
			to = ""
		}
	}
	// A run that starts right away must know its destination.
	if to != "" {
		if err = saveScheduleRow(db, key, set.Calendar(), *set, to); err != nil {
			return err
		}
	}
	disk, err := timerTarget{h.ID, id, scope, t.dir}.disk()
	same := err == nil && disk.Enabled && disk.Daily == set.Calendar() && disk.Offsite == t.offsite
	// Only another retention or destination does not touch the timer, so no missed
	// run starts.
	if !same || set.Retention == row.Keep && to == row.Destination {
		if err = t.install(id, h.ID, scope, set.Calendar()); err != nil {
			return err
		}
	}
	return saveScheduleRow(db, key, set.Calendar(), *set, to)
}

// systemTime is the calendar as systemd writes it. The text of a daily one is
// the same as in every version before.
func systemTime(calendar string) string {
	if day, clock, weekly := strings.Cut(calendar, " "); weekly {
		return day + " *-*-* " + clock + ":00 UTC"
	}
	return "*-*-* " + calendar + ":00 UTC"
}

// timerFile takes a calendar. See ScheduleSettings.Calendar.
func timerFile(calendar string) []byte {
	kind := management.Daily
	if s, ok := management.ReadCalendar(calendar); ok {
		kind = s.Frequency
	}
	return fmt.Appendf(nil, `[Unit]
Description=Keelstead %s backup

[Timer]
OnCalendar=%s
Persistent=true
AccuracySec=1s

[Install]
WantedBy=timers.target
`, strings.ToLower(kind), systemTime(calendar))
}

// timerCalendar reads a timer that Keelstead wrote. It is empty for any other
// file, also for one with a single different byte.
func timerCalendar(file []byte) string {
	found := calendarInUnit.FindSubmatch(file)
	if found == nil {
		return ""
	}
	calendar := string(found[2])
	if len(found[1]) > 0 {
		calendar = string(found[1]) + " " + calendar
	}
	if _, ok := management.ReadCalendar(calendar); !ok || !bytes.Equal(timerFile(calendar), file) {
		return ""
	}
	return calendar
}

var calendarInUnit = regexp.MustCompile(`(?m)^OnCalendar=(?:([A-Z][a-z]{2}) )?\*-\*-\* ([0-9*]+:[0-9]{2}):00 UTC$`)

func serviceFile(server, scope string, offsite bool) []byte {
	if offsite {
		scope += " --offsite"
	}
	return fmt.Appendf(nil, `[Unit]
Description=Keelstead encrypted backup
After=postgresql.service network-online.target

[Service]
Type=oneshot
UMask=0077
TimeoutStartSec=6h
ExecStart=/usr/local/bin/keelstead backup run %s %s
`, server, scope)
}

func (t scheduler) timer(id string) string {
	return filepath.Join(t.dir, "keelstead-backup-"+id+".timer")
}

// Only replace an exact prior rendering. Refuse symlinks, changed permissions,
// unrelated units and locally edited schedules.
func (t scheduler) existing(id string) ([]byte, error) {
	path := t.timer(id)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024 {
		return nil, errors.New("unexpected backup timer")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if timerCalendar(b) == "" {
		return nil, errors.New("unrecognized backup timer")
	}
	return b, managedFile(path, b)
}

func (t scheduler) install(id, server, scope, daily string) error {
	path := t.timer(id)
	prior, err := t.existing(id)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	service := filepath.Join(t.dir, "keelstead-backup-"+id+".service")
	if err = managedFile(service, serviceFile(server, scope, t.offsite)); err != nil {
		// A prior exact rendering is the only permitted mode change.
		if managedFile(service, serviceFile(server, scope, !t.offsite)) != nil {
			return err
		}
		if err = replaceUnit(service, serviceFile(server, scope, t.offsite)); err != nil {
			return err
		}
	}

	data := timerFile(daily)
	if prior == nil {
		err = managedFile(path, data)
	} else if !bytes.Equal(prior, data) {
		err = replaceUnit(path, data)
	}
	if err != nil {
		return err
	}
	if err = t.ctl("daemon-reload"); err != nil {
		return err
	}
	if err = t.ctl("enable", filepath.Base(path)); err != nil {
		return err
	}
	return t.ctl("restart", filepath.Base(path))
}
func (t scheduler) disable(id string) error {
	if _, err := t.existing(id); err != nil {
		return err
	}
	return t.ctl("disable", "--now", filepath.Base(t.timer(id)))
}

// Queue timers separately so simultaneous persistent jobs after reboot can
// each finish. Acquire the inventory writer only after reaching the front.
func (m SiteManager) ScheduledBackup(ctx context.Context, server, scope, version string) (Receipt, error) {
	if !backup.ValidID(server) || scope != "host" && !backup.ValidID(scope) {
		return Receipt{}, errors.New("invalid schedule binding")
	}
	ctx, cancel := context.WithTimeout(ctx, budgets(ctx).timerTotal)
	defer cancel()
	ctx = context.WithValue(ctx, scheduleKey{}, new(string))
	run := func() (Receipt, error) {
		return m.backup(standalone(ctx, nightlyCopy), "", version, server, scope)
	}
	first := Attempt{ID: uuid.NewString(), Kind: "scheduled", Scope: scope}
	r, err := m.trackAttempt(first, run)
	// Only an explicit yield with durable history is retryable. A timeout,
	// process shutdown, uncertain publication or recording failure is final.
	if err != errYield {
		return r, err
	}
	if err = m.waitForRollback(ctx); err != nil {
		return Receipt{}, fmt.Errorf("nightly retry skipped after rollback: %w", err)
	}
	return m.trackAttempt(Attempt{ID: uuid.NewString(), Kind: "scheduled", Scope: scope, RetryOf: first.ID}, run)
}

func replaceUnit(path string, data []byte) error {
	return publishWith(path, func(tmp string) error {
		if err := os.WriteFile(tmp, data, 0600); err != nil {
			return err
		}
		return os.Chmod(tmp, 0644)
	}, os.Rename)
}
