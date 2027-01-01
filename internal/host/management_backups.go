// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// scheduleDir holds the backup timers; tests replace it.
var scheduleDir = "/etc/systemd/system"

// The newest recovery points shown for a site.
const recoveryPoints = 50

// ManagementBackups lists a current site's own local backups, newest first,
// and its daily schedule. Damaged receipts are left out: doctor reports them.
func (m SiteManager) ManagementBackups(ctx context.Context, id string) (out management.BackupList, err error) {
	var server string
	var row scheduleRow
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		server = h.ID
		if row, out.ScheduleFacts, e = m.scheduleFacts(ctx, db, h, id); e != nil {
			return e
		}
		out.Destinations, e = m.destinationNames(db)
		return e
	})
	if err != nil {
		return
	}
	if out.Items, err = m.listRecoveryPoints(ctx, server, id); err != nil {
		return
	}
	out.Schedule = m.scheduleStatus(ctx, server, id, row)
	return out, nil
}

// listRecoveryPoints lists a scope's completed local backups, newest first.
func (m SiteManager) listRecoveryPoints(ctx context.Context, server, scope string) (items []management.RecoveryPoint, err error) {
	items = []management.RecoveryPoint{}
	root := m.host.backups()
	if e := private(root, true); e != nil && !os.IsNotExist(e) {
		return items, e
	} else if e == nil {
		entries, e := os.ReadDir(root)
		if e != nil {
			return items, e
		}
		var sets []Receipt
		for _, entry := range entries {
			if err = ctx.Err(); err != nil {
				return
			}
			if !backup.ValidID(entry.Name()) {
				continue
			}
			if r, e := m.readReceipt(entry.Name()); e == nil && r.ServerID == server && r.Scope == scope && !r.Completed.IsZero() {
				sets = append(sets, r)
			}
		}
		slices.SortFunc(sets, func(a, b Receipt) int {
			if c := b.Completed.Compare(a.Completed); c != 0 {
				return c
			}
			return bytes.Compare([]byte(a.ID), []byte(b.ID))
		})
		if len(sets) > recoveryPoints {
			sets = sets[:recoveryPoints]
		}
		offsite, checks, e := m.backupResults()
		if e != nil {
			return items, e
		}
		for _, r := range sets {
			check := checks[r.ID]
			if check == "" {
				check = "unchecked"
			}
			items = append(items, management.RecoveryPoint{
				ID: r.ID, CompletedAt: r.Completed.UTC().Format(time.RFC3339), SizeBytes: r.Size,
				Offsite: offsite[r.ID], Check: check, KeptWarnings: keptFolderWarnings(r.Kept, r.KeptMore),
			})
		}
	}
	return items, nil
}

// backupResults reads confirmed off-site copies and the latest finished
// verification of each backup from the attempt history.
func (m SiteManager) backupResults() (offsite map[string]bool, checks map[string]string, err error) {
	history, err := m.BackupHistory()
	if err != nil {
		return nil, nil, err
	}
	offsite, checks = map[string]bool{}, map[string]string{}
	latest := map[string]time.Time{}
	for _, a := range history {
		switch {
		case a.Kind == "offsite" && a.State == "complete":
			offsite[a.Scope] = true
		case a.Kind == "verify" && (a.State == "complete" || a.State == "failed") && a.Finished.After(latest[a.Scope]):
			latest[a.Scope] = a.Finished
			checks[a.Scope] = map[string]string{"complete": "passed", "failed": "failed"}[a.State]
		}
	}
	return offsite, checks, nil
}

// readSchedule recognises only exact Keelstead renderings of a site's timer
// and service. It reads files and never calls systemctl. Active means the
// timer is enabled; unscheduling disables it and keeps the files.
func readSchedule(dir, server, id, scope string) *management.BackupSchedule {
	unit := func(name string) []byte {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		return b
	}
	name := "keelstead-backup-" + id
	calendar := timerCalendar(unit(name + ".timer"))
	if calendar == "" {
		return nil
	}
	s := &management.BackupSchedule{Daily: calendar}
	switch service := unit(name + ".service"); {
	case bytes.Equal(service, serviceFile(server, scope, true)):
		s.Offsite = true
	case bytes.Equal(service, serviceFile(server, scope, false)):
	default:
		return nil
	}
	link, err := os.Lstat(filepath.Join(dir, "timers.target.wants", name+".timer"))
	s.Active = err == nil && link.Mode()&os.ModeSymlink != 0
	return s
}

func keptFolderWarnings(list []KeptWarning, more int) (out management.KeptWarnings) {
	for _, w := range list {
		k := management.KeptWarning{Site: w.Site, Folder: w.Path, Count: w.Count, NotSaved: w.Count - w.Changed, Changed: w.Changed, Files: []management.KeptFile{}}
		if w.Path == "" {
			k.Folder, k.Uploads = "uploads", true
		}
		for _, n := range w.Named {
			k.Files = append(k.Files, management.KeptFile{Path: n.Path, Reason: n.Reason, Text: n.Text(), Saved: n.Saved()})
		}
		out.Kept = append(out.Kept, k)
	}
	out.KeptMore = more
	return
}

// ManagementJobBackup has the warnings of the backup that a job made.
func (m SiteManager) ManagementJobBackup(id string) (out management.KeptWarnings, err error) {
	attempts, err := m.BackupHistory()
	for _, a := range attempts {
		if a.RequestID == id && a.State == "complete" && (a.Kind == "manual" || a.Kind == "promotion") {
			return keptFolderWarnings(m.BackupWarnings(a.Archive)), err
		}
	}
	return
}
