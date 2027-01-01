// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Fallback sets are individual site archives, never an incomplete host snapshot.
type PartialBackup struct {
	Cause   error
	Saved   []Receipt
	Skipped []string
}

func (p *PartialBackup) Error() string {
	return fmt.Sprintf("host backup incomplete (%v); %d site archives saved; skipped: %s", p.Cause, len(p.Saved), strings.Join(p.Skipped, ", "))
}
func (p *PartialBackup) Unwrap() error { return p.Cause }

type Attempt struct {
	Reason string `json:",omitempty"`
	// Blame is the site, with its kept folder or its uploads, that had more than
	// there was room for.
	Blame     string `json:",omitempty"`
	RequestID string `json:",omitempty"`
	RetryOf   string `json:",omitempty"`
	Schedule  string `json:",omitempty"`
	// Destination is the saved one that a copy goes to, and empty for the one of
	// offsite.json.
	Destination                     string `json:",omitempty"`
	ID, Kind, Scope, State, Archive string
	Started, Finished               time.Time
	Skipped                         []string
}

func (l layout) attempts() string { return filepath.Join(l.data, "backup-attempts") }

// Persist intent before waiting for the inventory. A killed process leaves
// a visible unfinished record. Avoid writing application or transport errors.
func (m SiteManager) track(kind, scope string, run func() (Receipt, error)) (r Receipt, err error) {
	return m.trackRequest("", kind, scope, run)
}
func (m SiteManager) trackRequest(request, kind, scope string, run func() (Receipt, error)) (Receipt, error) {
	return m.trackAttempt(Attempt{RequestID: request, ID: uuid.NewString(), Kind: kind, Scope: scope}, run)
}

var errAttemptHistory = errors.New("could not finalize backup history")

func (m SiteManager) trackAttempt(a Attempt, run func() (Receipt, error)) (r Receipt, err error) {
	if err = m.supported(); err != nil {
		return
	}
	if err = m.host.directories(false); err != nil {
		return
	}
	root := m.host.attempts()
	if err = os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return
	}
	if err = private(root, true); err != nil {
		return
	}
	a.Started, a.State = time.Now().UTC(), "unfinished"
	path := filepath.Join(root, a.ID+".json")
	data, _ := json.Marshal(a)
	if err = writeNew(path, data); err != nil {
		return
	}
	r, err = run()
	a.Finished = time.Now().UTC()
	a.State = "complete"
	a.Archive = r.ID
	if err != nil {
		a.State = "failed"
		var copied destination.Reason
		switch {
		case storageError(err):
			a.Reason = "storage"
		case errors.Is(err, errStaleBinding), errors.Is(err, site.ErrMissing):
			a.Reason = "stale_target"
		case errors.As(err, &copied):
			a.Reason = string(copied)
		default:
			a.Reason = "other"
		}
		var kept retainError
		if errors.As(err, &kept) {
			a.Reason = kept.reason()
		}
		if copied == "" && !errors.Is(err, database.ErrDumpCleanup) && (errors.Is(err, errYield) || errors.Is(err, context.Canceled)) {
			a.State, a.Reason = "cancelled", "cancelled"
		}
		var b *backup.Blame
		if errors.As(err, &b) {
			a.Blame = b.Site + " " + cmp.Or(b.Folder, "uploads")
		}
		var p *PartialBackup
		if errors.As(err, &p) {
			a.Skipped = p.Skipped
			if len(p.Saved) > 0 {
				a.State = "partial"
			}
		}
	}
	data, _ = json.Marshal(a)
	if e := publishWith(path, func(tmp string) error { return os.WriteFile(tmp, data, 0600) }, os.Rename); e != nil {
		err = errors.Join(err, errAttemptHistory, e)
	}
	return
}

func (m SiteManager) BackupHistory() ([]Attempt, error) {
	if err := m.supported(); err != nil {
		return nil, err
	}
	if err := m.host.directories(false); err != nil {
		return nil, err
	}
	root := m.host.attempts()
	if err := private(root, true); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var history []Attempt
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(root, e.Name())
		if err = private(path, false); os.IsNotExist(err) {
			continue // A schedule forgets its oldest runs.
		} else if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var a Attempt
		if json.Unmarshal(b, &a) != nil || !backup.ValidID(a.ID) || a.ID+".json" != e.Name() || a.Started.IsZero() {
			return nil, errors.New("invalid backup history entry")
		}
		switch a.Reason {
		case "", "storage", "stale_target", "cancelled", "other", stillRunning, keptDamaged, notRetained:
		default:
			if !slices.Contains(copyReasons, a.Reason) {
				a.Reason = "other"
			}
		}

		history = append(history, a)
	}
	slices.SortFunc(history, func(a, b Attempt) int { return b.Started.Compare(a.Started) })
	return history, nil
}

func storageError(err error) bool {
	return errors.Is(err, backup.ErrSpace) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) || errors.Is(err, syscall.EIO)
}

// storageStops reports that no other backup would fit either. It is not so if one
// site has filled its kept folders.
func storageStops(err error) bool {
	var b *backup.Blame
	return storageError(err) && !errors.As(err, &b)
}

func (m SiteManager) fallback(ctx context.Context, db *inventory.Store, h inventory.Server, version string, cause error) error {
	items, err := db.Sites()
	if err != nil || len(items) == 0 {
		return cause
	}
	p := &PartialBackup{Cause: cause}
	retired, e := db.Retired()
	if e != nil {
		return errors.Join(cause, e)
	}
	for _, s := range retired {
		p.Skipped = append(p.Skipped, "retired/"+s.ID)
	}
	// The site with too much comes last, so the others have the room.
	var b *backup.Blame
	if errors.As(cause, &b) {
		if i := slices.IndexFunc(items, func(s site.Site) bool { return s.ID == b.SiteID }); i >= 0 {
			items = append(slices.Delete(slices.Clone(items), i, i+1), items[i])
		}
	}
	for _, s := range items {
		if ctx.Err() != nil {
			return errors.Join(p, ctx.Err())
		}
		request := db.RequestID()
		if plan := captureSnapshot(ctx); plan != nil {
			request = plan.request
			if !plan.protected(s) {
				p.Skipped = append(p.Skipped, s.Domain)
				continue
			}
		}
		r, err := m.trackRequest(request, "fallback", s.Domain, func() (Receipt, error) { return m.captureLocked(ctx, db, h, s.Domain, version, "") })
		if err != nil {
			p.Skipped = append(p.Skipped, s.Domain)
			if storageStops(err) || errors.Is(err, database.ErrDumpCleanup) || errors.Is(err, errYield) {
				return errors.Join(p, err)
			}
			continue
		}
		p.Saved = append(p.Saved, r)
	}
	return p
}

var ErrBackupWarning = errors.New("backup attention required")

func (m SiteManager) backupHealth(now time.Time) Check {
	return m.backupHealthContext(context.Background(), now)
}

func (m SiteManager) backupHealthContext(ctx context.Context, now time.Time) Check {
	history, err := m.BackupHistory()
	if err != nil {
		return Check{"Backup history", err}
	}
	var issues []string
	latest := map[string]bool{}
	for _, a := range history {
		// The verify command reports its own result; a pruned archive's old
		// check must not warn forever.
		if a.Kind == "fallback" || a.Kind == "verify" || a.Kind == retentionKind || a.State == skippedState {
			continue
		}
		k := a.Kind + "/" + a.Scope
		if latest[k] {
			continue
		}
		latest[k] = true
		if a.State != "complete" {
			issues = append(issues, k+" "+a.State+" "+strings.Join(a.Skipped, ","))
		}
	}
	var last time.Time
	limit := backupAge(management.ScheduleSettings{})
	err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		schedules, e := db.BackupSchedules()
		if e != nil {
			return e
		}
		for site := range schedules {
			scope := cmp.Or(site, "host")
			if r := recordOf(history, scope); r.retention != nil {
				issues = append(issues, "old backups of schedule "+cmp.Or(site, h.ID)+" stay: "+r.retention.Reason)
			}
		}
		if disk, e := timerFor(h.ID, "").disk(); e == nil && disk.Enabled {
			set, _ := management.ReadCalendar(disk.Daily)
			limit = backupAge(set)
		}
		id, _, e := db.PendingPurge()
		if e != nil {
			return e
		}
		if id != "" {
			issues = append(issues, "unfinished purge, inspect keelstead site purge "+id+" --status")
		}
		sets, e := m.localReceipts(h.ID)
		if e != nil {
			return e
		}
		for _, r := range sets {
			if r.Scope == "host" && r.Completed.After(last) {
				last = r.Completed
			}
		}
		return nil
	})
	if err != nil {
		return Check{"Backup inventory", err}
	}
	label := "Last complete local host backup: never"
	if !last.IsZero() {
		age := now.Sub(last)
		label = "Last complete local host backup: " + age.Round(time.Second).String() + " ago"
		if age > limit || age < 0 {
			issues = append(issues, "check host backup age")
		}
	}
	if e := m.host.captureSpace(ctx); e != nil {
		issues = append(issues, e.Error())
	}
	if e := m.listWarning(); e != "" {
		issues = append(issues, e)
	}

	if len(issues) > 0 {
		return Check{label, fmt.Errorf("%w: %s; %s", ErrBackupWarning, label, strings.Join(issues, ", "))}
	}
	return Check{label, nil}
}
