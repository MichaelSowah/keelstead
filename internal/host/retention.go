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
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

type scheduleKey struct{}

// markScheduled notes which schedule makes this backup. It runs under the
// writer that starts the copy, so no change of the schedule is in between.
func (m SiteManager) markScheduled(ctx context.Context, db *inventory.Store, h inventory.Server, scope string) error {
	id, ok := ctx.Value(scheduleKey{}).(*string)
	if !ok {
		return nil
	}
	row, err := db.BackupSchedule(rowSite(scope))
	*id = row.ID
	return err
}

func scheduleOf(ctx context.Context) string {
	if id, ok := ctx.Value(scheduleKey{}).(*string); ok {
		return *id
	}
	return ""
}

// rowSite is the site of a schedule in the inventory. It is empty for the
// whole server.
func rowSite(scope string) string {
	if scope == "host" {
		return ""
	}
	return scope
}

// retentionProbe lets a test stop or change something halfway.
type retentionProbe struct{}

func retentionStep(ctx context.Context, at string) error {
	if f, ok := ctx.Value(retentionProbe{}).(func(string) error); ok {
		return f(at)
	}
	return nil
}

// The copy of today can take a while longer than the one a week ago.
const retentionSlack = time.Hour

var (
	errKeptDamaged   = errors.New("nothing was deleted, because one of the newest two backups of this schedule failed its check")
	errRetainChanged = errors.New("nothing was deleted, because a backup or the schedule changed meanwhile")
)

// dueSets splits the backups of one schedule and one scope, the newest first.
// guards are the newest two that no check found damaged. They always stay, and
// without two nothing goes. A backup goes only if it is older than the period
// and also beyond the number of copies the period gives. So a clock that jumps
// ahead cannot make everything old at once.
func dueSets(own []Receipt, set management.ScheduleSettings, failed map[string]bool, now time.Time) (guards, due []Receipt) {
	if set.Retention == 0 {
		return nil, nil
	}
	for _, r := range own {
		if len(guards) < 2 && !failed[r.ID] {
			guards = append(guards, r)
		}
	}
	if len(guards) < 2 {
		return nil, nil
	}
	period := time.Duration(set.Retention) * 24 * time.Hour
	seen := map[string]bool{}
	stay := 0
	for i, r := range own {
		date := r.Completed.UTC().Format(time.DateOnly)
		// Of each day, the last good one stays.
		thinned := set.Frequency == management.Hourly && i >= management.HourlyKept && (seen[date] || failed[r.ID])
		seen[date] = seen[date] || !failed[r.ID]
		old := now.Sub(r.Completed) >= period-retentionSlack && stay >= set.Copies()
		if (thinned || old) && r.ID != guards[0].ID && r.ID != guards[1].ID {
			due = append(due, r)
			continue
		}
		stay++
	}
	return guards, due
}

// guarded is one of the two that stay, with the file that was checked.
type guarded struct {
	receipt Receipt
	file    upgradeFile
}

type retentionPlan struct {
	row      inventory.BackupSchedule
	settings management.ScheduleSettings
	guards   []guarded
	due      []Receipt
	// left are backups of any schedule whose deletion was cut off, and empty
	// what is left of one after its last file.
	left  []Receipt
	empty []string
	odd   []string
}

func (p retentionPlan) nothing() bool {
	return len(p.due)+len(p.left)+len(p.empty)+len(p.odd) == 0
}

// planRetention finds what one schedule may delete now. A backup that cannot be
// read, or that is from the time ahead of a wrong clock, is left out: it is
// never deleted and never one of the two that must stay.
func (m SiteManager) planRetention(ctx context.Context, db *inventory.Store, h inventory.Server, scope string, now time.Time) (p retentionPlan, err error) {
	root := m.host.backups()
	entries, err := os.ReadDir(root)
	if err != nil {
		return p, err
	}
	// Whatever began a deletion that was cut off, it ends here. The schedule can
	// be another one by now, or keep everything.
	for _, e := range entries {
		id, cut := strings.CutPrefix(e.Name(), pruning)
		if !cut || !backup.ValidID(id) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if r, bad := m.receiptAt(dir, id); bad == nil && r.ServerID == h.ID {
			p.left = append(p.left, r)
		} else if files, e := os.ReadDir(dir); bad != nil && e == nil && len(files) == 0 {
			p.empty = append(p.empty, dir)
		}
	}
	if p.row, err = db.BackupSchedule(rowSite(scope)); err != nil || p.row.ID == "" || p.row.Keep == 0 {
		return p, err
	}
	disk, err := timerFor(h.ID, rowSite(scope)).disk()
	if err != nil {
		return p, err
	}
	if !disk.Enabled {
		return p, nil
	}
	set, ok := management.ReadCalendar(disk.Daily)
	if !ok || strings.ToLower(set.Frequency) != p.row.Kind {
		return p, errors.New("nothing was deleted, because the timer and the saved schedule differ; save the schedule again")
	}
	set.Retention = p.row.Keep
	p.settings = set
	needed, err := db.NeededArchives()
	if err != nil {
		return p, err
	}
	_, checks, err := m.backupResults()
	if err != nil {
		return p, err
	}
	failed := map[string]bool{}
	for id, result := range checks {
		failed[id] = result == "failed"
	}
	// A run of the whole server that fails saves the sites one by one. Those
	// belong to the schedule too, and each site has its own newest two.
	own := map[string][]Receipt{}
	here := map[string]bool{}
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			return p, err
		}
		id := e.Name()
		if !backup.ValidID(id) {
			continue
		}
		r, bad := m.receiptAt(filepath.Join(root, id), id)
		if bad != nil || r.ServerID != h.ID {
			continue
		}
		here[id] = !failed[id]
		if r.Schedule == p.row.ID && !r.Completed.After(now) {
			own[r.Scope] = append(own[r.Scope], r)
		}
	}
	for _, list := range needed.OneOf {
		for _, id := range list {
			needed.Named[id] = true
			if here[id] {
				break
			}
		}
	}
	var guards, due []Receipt
	scopes := slices.Sorted(maps.Keys(own))
	for _, name := range scopes {
		sortReceipts(own[name])
		two, some := dueSets(own[name], set, failed, now)
		if name == scope && len(two) < 2 {
			// Without two good ones there is nothing to fall back on.
			p.guards = nil
			return p, nil
		}
		if name == scope || len(some) > 0 {
			guards, due = append(guards, two...), append(due, some...)
		}
	}
	if own[scope] == nil {
		return p, nil
	}
	for _, r := range guards {
		// A file that is gone has no identity, and its check fails.
		file, _ := upgradeIdentity(filepath.Join(root, r.ID, backup.Archive))
		p.guards = append(p.guards, guarded{r, file})
	}
	for _, r := range due {
		if needed.Named[r.ID] {
			continue
		}
		files, e := os.ReadDir(filepath.Join(root, r.ID))
		if e != nil {
			return p, e
		}
		if len(files) != 2 || files[0].Name() != backup.Archive || files[1].Name() != "receipt.json" {
			p.odd = append(p.odd, r.ID)
			continue
		}
		p.due = append(p.due, r)
	}
	return p, nil
}

// retain deletes what a schedule no longer keeps. It reads the two backups that
// stay once more without holding up the server. After that it plans again, and
// anything that differs from the first plan ends it.
func (m SiteManager) retain(ctx context.Context, server, scope string, now time.Time) (gone []Receipt, err error) {
	var plan retentionPlan
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
		if h.ID != server {
			return errStaleBinding
		}
		plan, e = m.planRetention(ctx, db, h, scope, now)
		return e
	})
	if err != nil || plan.nothing() {
		return nil, err
	}
	for _, g := range plan.guards {
		path := filepath.Join(m.host.backups(), g.receipt.ID, backup.Archive)
		if e := checkArchive(ctx, path, g.receipt); ctx.Err() != nil {
			return nil, ctx.Err()
		} else if e != nil {
			// The page shows this check. The next run knows about it as well.
			a := Attempt{ID: uuid.NewString(), Kind: "verify", Scope: g.receipt.ID, Schedule: plan.row.ID}
			_, e = m.trackAttempt(a, func() (Receipt, error) { return Receipt{ID: a.Scope}, e })
			return nil, errors.Join(errKeptDamaged, e)
		}
	}
	if err = retentionStep(ctx, "checked"); err != nil {
		return nil, err
	}
	var domain string
	if scope != "host" {
		if err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
			domain, e = db.ScheduledDomain(scope)
			return e
		}); err != nil {
			return nil, err
		}
	}
	for more := true; more; {
		var some []Receipt
		some, more, err = m.retainPart(ctx, plan, server, scope, domain, now)
		gone = append(gone, some...)
		if err != nil {
			return gone, err
		}
		if more {
			if err = retentionStep(ctx, "part"); err != nil {
				return gone, err
			}
		}
	}
	return gone, nil
}

// retainPart deletes up to removalPart backups under the writer. more says that
// others are still due.
func (m SiteManager) retainPart(ctx context.Context, plan retentionPlan, server, scope, domain string, now time.Time) (gone []Receipt, more bool, err error) {
	// Deletions wait in line with the copies, but not for as long.
	limited, cancel := context.WithTimeout(ctx, budgets(ctx).ci+budgets(ctx).margin)
	defer cancel()
	err = m.inventoryContext(targets(asCaller(limited, nightlyCopy), domain), true, func(db *inventory.Store, h inventory.Server) error {
		again, e := m.planRetention(ctx, db, h, scope, now)
		if e != nil {
			return e
		}
		if h.ID != server || again.row != plan.row || again.settings != plan.settings || !slices.EqualFunc(again.guards, plan.guards, guarded.same) {
			return errRetainChanged
		}
		for _, r := range again.left {
			if e = m.finishRemoval(ctx, cmp.Or(rowSite(r.Scope), h.ID), r); e != nil {
				return e
			}
		}
		for _, dir := range again.empty {
			if e = os.Remove(dir); e != nil {
				return e
			}
		}
		// The oldest goes first.
		target := cmp.Or(rowSite(scope), h.ID)
		sortReceipts(again.due)
		for _, r := range slices.Backward(again.due) {
			if e = ctx.Err(); e != nil {
				return e
			}
			if len(gone) == removalPart {
				more = true
				return nil
			}
			done, e := m.removeScheduled(ctx, target, r)
			if done {
				gone = append(gone, r)
			}
			if e != nil {
				return e
			}
		}
		if len(again.odd) > 0 {
			return fmt.Errorf("unexpected files in backup %s", strings.Join(again.odd, ", "))
		}
		return nil
	})
	return gone, more, err
}

func (g guarded) same(o guarded) bool {
	a, _ := json.Marshal(g.receipt)
	b, _ := json.Marshal(o.receipt)
	return g.file == o.file && g.file != upgradeFile{} && bytes.Equal(a, b)
}

// A backup that is being deleted has this before its name, so nothing takes it
// for a whole one.
const pruning = ".pruning-"

// removalPart is how many backups go before other changes get their turn.
const removalPart = 25

// removeScheduled leaves a backup alone that something reads now, such as a
// copy to another place. The next run looks at it again.
func (m SiteManager) removeScheduled(ctx context.Context, target string, r Receipt) (bool, error) {
	root := m.host.backups()
	dir, trash := filepath.Join(root, r.ID), filepath.Join(root, pruning+r.ID)
	pin, err := tryLock(dir)
	if err != nil || pin == nil {
		return false, err
	}
	defer pin.Close()
	if err = renameNew(dir, trash); err != nil {
		return false, err
	}
	if err = retentionStep(ctx, "moved"); err != nil {
		return false, err
	}
	if err = m.auditTerminal(ctx, management.BackupDeleted, target, r.ID); err != nil {
		return false, errors.Join(err, renameNew(trash, dir))
	}
	if err = retentionStep(ctx, "recorded"); err != nil {
		return true, err
	}
	return true, m.clearRemoval(ctx, r.ID)
}

// finishRemoval ends a deletion that was cut off.
func (m SiteManager) finishRemoval(ctx context.Context, target string, r Receipt) error {
	known, err := m.auditHas(ctx, management.BackupDeleted, r.ID)
	if err == nil && !known {
		err = m.auditTerminal(ctx, management.BackupDeleted, target, r.ID)
	}
	if err != nil {
		return err
	}
	return m.clearRemoval(ctx, r.ID)
}

// clearRemoval removes the receipt last. Without it nobody knows whose this was.
func (m SiteManager) clearRemoval(ctx context.Context, id string) error {
	trash := filepath.Join(m.host.backups(), pruning+id)
	for _, step := range []struct{ path, at string }{
		{m.host.siteList(id), ""}, {filepath.Join(trash, backup.Archive), "no archive"},
		{filepath.Join(trash, "receipt.json"), "no receipt"}, {trash, "done"},
	} {
		if err := os.Remove(step.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if step.at == "" {
			continue
		}
		if err := retentionStep(ctx, step.at); err != nil {
			return err
		}
	}
	return nil
}
