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
	dir     string
	ctl     func(...string) error
}

func systemTimers(out io.Writer) scheduler {
	return scheduler{dir: "/etc/systemd/system", ctl: func(args ...string) error { return system(out, "/usr/bin/systemctl", args...) }}
}

func (m SiteManager) ScheduleBackup(domain, daily string, offsite bool, out io.Writer) (string, error) {
	t := systemTimers(out)
	t.offsite = offsite
	return m.schedule(domain, daily, t)
}
func (m SiteManager) UnscheduleBackup(id string, out io.Writer) error {
	if !backup.ValidID(id) {
		return errors.New("invalid schedule ID")
	}
	return m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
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
		return systemTimers(out).disable(id)
	})
}

func (m SiteManager) schedule(domain, daily string, t scheduler) (string, error) {
	if _, ok := management.ReadCalendar(daily); !ok {
		return "", errors.New("use --daily=HH:MM in UTC")
	}
	var id string
	err := m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		if t.offsite {
			if _, err := m.host.remote(); err != nil {
				return err
			}
		}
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
		return t.install(id, h.ID, scope, daily)
	})
	return id, err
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
