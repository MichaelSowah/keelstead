// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func activePHP(s site.Site) string {
	if s.Type == "php" && s.Revision > 0 {
		if key, ok := runtimeKey(s.Type, s.Active.Runtime); ok {
			return key[1]
		}
	}
	return ""
}

func summary(s site.Site) management.Summary {
	return management.Summary{ID: s.ID, Domain: s.Domain, Type: s.Type, Revision: s.Revision, Private: s.Private}
}

// ManagementPreview returns the address of a private site or a copy that can
// answer.
func (m SiteManager) ManagementPreview(ctx context.Context, id string) (string, error) {
	var s site.Site
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
		if s, e = db.ActiveEnvironment(ctx, id); e == nil && s.ServerID != h.ID {
			e = site.ErrMissing
		}
		return
	})
	switch {
	case err != nil:
		return "", err
	case s.GuardedHost() == "":
		return "", agent.Refusal("invalid")
	case s.Revision == 0:
		return "", agent.Refusal("deployment_required")
	case s.Stopped:
		return "", agent.Refusal("site_stopped")
	}
	return s.GuardedHost(), nil
}

func (m SiteManager) ManagementList(ctx context.Context, after string, limit int) (items []management.SiteItem, err error) {
	var rows []site.Site
	procs := map[string][]site.Process{}
	ends := map[string]string{}
	found := map[string]*management.FoundAddress{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		page, e := db.ManagementPage(ctx, after, limit)
		if e != nil {
			return e
		}
		for _, s := range page {
			if s.ServerID != h.ID {
				return errors.New("foreign inventory row")
			}
			// Load the active release as the detail read does: state and
			// process records depend on it.
			if s, e = db.ActiveEnvironment(ctx, s.ID); e != nil {
				return e
			}
			if procs[s.ID], e = db.Processes(s); e != nil {
				return e
			}
			own, e := db.Certificates(s.ID)
			if e != nil {
				return e
			}
			if len(own) > 0 {
				first := slices.MinFunc(own, func(a, b inventory.SavedCertificate) int { return a.NotAfter.Compare(b.NotAfter) })
				ends[s.ID] = first.NotAfter.UTC().Format(time.RFC3339)
			}
			if s.Type == "proxy" {
				if found[s.ID], e = foundAddress(db, s); e != nil {
					return e
				}
			}
			rows = append(rows, s)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	backups, err := m.environmentBackups(ctx)
	if err != nil {
		return nil, err
	}
	health := m.workerHealth(ctx, rows, procs)
	failing := m.failingCron(ctx)
	items = make([]management.SiteItem, 0, len(rows))
	for _, s := range rows {
		item := management.SiteItem{PHPVersion: activePHP(s), Summary: summary(s), Environment: environmentOf(s), State: siteState(s), Restored: s.Recovery, Workers: health[s.ID], CronFailing: failing[s.ID], CertificateExpiresAt: ends[s.ID], NewAddress: found[s.ID]}
		if at, ok := backups[[2]string{s.ServerID, s.ID}]; ok {
			stamp := at.UTC().Format(time.RFC3339)
			item.LastBackupAt = &stamp
		}
		items = append(items, item)
	}
	return items, nil
}

// workerHealth summarizes worker groups for a page of sites. It shares the
// detail reads' inspection slots and budget, and reports "unknown" rather
// than waiting or failing the list when the engine is busy or slow.
func (m SiteManager) workerHealth(ctx context.Context, rows []site.Site, procs map[string][]site.Process) map[string]string {
	out := map[string]string{}
	var pending []site.Site
	for _, s := range rows {
		out[s.ID] = "none"
		for _, p := range procs[s.ID] {
			if p.Role == "worker" {
				out[s.ID] = "unknown"
				pending = append(pending, s)
				break
			}
		}
	}
	if len(pending) == 0 {
		return out
	}
	select {
	case inspectionSlots <- struct{}{}:
		defer func() { <-inspectionSlots }()
	default:
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	d, err := m.connect()
	if err != nil {
		return out
	}
	defer d.Close()
	ops, ok := d.(processEngine)
	if !ok {
		return out
	}
	for _, s := range pending {
		workers, _, err := projectProcesses(ctx, ops, s, procs[s.ID])
		if err != nil {
			continue
		}
		out[s.ID] = "healthy"
		for _, w := range workers {
			if w.Running < w.Desired {
				out[s.ID] = "below-target"
			}
		}
	}
	return out
}

// Recheck both journal identity and environment UUID. A later deployment
// may advance the revision without changing who owns its backup history.
func (m SiteManager) ManagementTarget(ctx context.Context, server, inventoryID, id, domain string) error {
	return m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		current, err := db.InventoryID()
		if err != nil {
			return err
		}
		if server != h.ID || inventoryID != current {
			return site.ErrMissing
		}
		s, err := db.ActiveEnvironment(ctx, id)
		if err != nil {
			return err
		}
		own, err := db.OwnName(ctx, s, domain)
		if err != nil {
			return err
		}
		if s.ServerID != server || !own {
			return site.ErrMissing
		}
		return nil
	})
}

// ManagementActive checks a page of job bindings in one inventory read. A
// binding is active only on the current server and inventory, with the
// environment still active under this name, or under the name it had before
// it went online.
func (m SiteManager) ManagementActive(ctx context.Context, targets []management.Target) ([]bool, error) {
	out := make([]bool, len(targets))
	if len(targets) == 0 {
		return out, nil
	}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		current, err := db.InventoryID()
		if err != nil {
			return err
		}
		for i, t := range targets {
			if t.Server != h.ID || t.Inventory != current {
				continue
			}
			s, err := db.ActiveEnvironment(ctx, t.Environment)
			if errors.Is(err, site.ErrMissing) {
				continue
			}
			if err != nil {
				return err
			}
			own, err := db.OwnName(ctx, s, t.Domain)
			if err != nil {
				return err
			}
			out[i] = s.ServerID == t.Server && own
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Leave control connections available even while Docker is unresponsive.
var inspectionSlots = make(chan struct{}, 2)

func (m SiteManager) ManagementEnvironment(ctx context.Context, id string) (out management.Environment, err error) {
	var s site.Site
	var ps []site.Process
	var limits map[string]int64
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		s, e = db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		if ps, e = db.Processes(s); e != nil {
			return e
		}
		if out.CISkipped, e = db.CISkipped(s.Active.ID); e != nil {
			return e
		}
		if limits, e = db.DiskLimits(); e != nil {
			return e
		}
		out.Recovery, e = recoveryState(ctx, db, s)
		return e
	})
	if err != nil {
		return out, err
	}
	out.Summary = summary(s)
	out.Disk = m.diskLimit(s.ID, limits[s.ID])
	out.PHPVersion, out.Environment = activePHP(s), environmentOf(s)
	out.State = siteState(s)
	out.SchedulerState = "disabled"
	out.Workers = []management.Worker{}
	if len(ps) > 0 {
		select {
		case inspectionSlots <- struct{}{}:
			defer func() { <-inspectionSlots }()
		default:
			return out, errors.New("inspection busy")
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var ops processEngine
		d, e := m.connect()
		if e == nil {
			defer d.Close()
			ops, _ = d.(processEngine)
		}
		if out.Workers, out.SchedulerState, e = projectProcesses(ctx, ops, s, ps); e != nil {
			return out, e
		}
	}
	backups, err := m.environmentBackups(ctx)
	if at, ok := backups[[2]string{s.ServerID, s.ID}]; ok && err == nil {
		stamp := at.UTC().Format(time.RFC3339)
		out.LastBackupAt = &stamp
	}
	// The page works without this. The backup page says what is wrong with it.
	if history, e := m.BackupHistory(); e == nil {
		out.BackupFailed = backupFailed(history, s, backups[[2]string{s.ServerID, s.ID}])
	}
	return out, err
}

// ManagementReleases lists the newest published revisions of an active site.
func (m SiteManager) ManagementReleases(ctx context.Context, id string, limit int) (out []management.Release, err error) {
	var s site.Site
	var rows []inventory.Release
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if s, e = db.ActiveEnvironment(ctx, id); e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		rows, e = db.Releases(ctx, s.ID, limit)
		return e
	})
	if err != nil {
		return nil, err
	}
	out = []management.Release{}
	for _, r := range rows {
		out = append(out, m.history(r, s.Revision))
	}
	return out, nil
}

// Keep certificate checks few and short: local Caddy may be reloading.
var certificateSlots = make(chan struct{}, 2)

// ManagementDomains lists a site's names, the main one first, with the
// certificate local Caddy presents for each and what DNS says. A check that
// cannot finish in time reports "unknown". See names_reads.go.
func (m SiteManager) ManagementDomains(ctx context.Context, id string) ([]management.Domain, error) {
	var s site.Site
	var imported []inventory.SavedCertificate
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if s, e = db.ActiveEnvironment(ctx, id); e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		imported, e = db.Certificates(s.ID)
		return e
	})
	if err != nil {
		return nil, err
	}
	return m.nameRows(ctx, s, imported), nil
}

func shownEngine(d site.Database) string {
	if d.MySQL() {
		return "mysql-8.0"
	}
	return "postgresql-16"
}

// databaseSize reads a database's size; tests replace it.
var databaseSize = func(ctx context.Context, d site.Database) (int64, error) { return serverOf(d).Size(ctx, d) }

// Keep size checks few and short: a database server may be busy with a backup.
var databaseSlots = make(chan struct{}, 2)

// ManagementDatabases lists a site's managed databases with their live size,
// the main one first. A size that cannot be read in time is left out; it never
// fails the read.
func (m SiteManager) ManagementDatabases(ctx context.Context, id string) ([]management.Database, error) {
	var s site.Site
	var target error
	var uses bool
	var vars map[string]site.Setting
	logins := map[string][]management.DatabaseUser{}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if s, e = db.ActiveEnvironment(ctx, id); e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		target = migrationTarget(db, s, s.Active.Names)
		if uses, e = db.UsesNames(s); e != nil {
			return e
		}
		for _, d := range s.Databases() {
			if logins[d.ID], e = databaseLogins(db, s, d); e != nil {
				return e
			}
		}
		vars, e = db.Settings(s, s.Config, nil)
		return e
	})
	if err != nil {
		return nil, err
	}
	out := []management.Database{}
	for _, d := range s.Databases() {
		main := d.ID == s.Database.ID
		v := management.Database{Name: d.Name, ConnectionDatabase: d.Physical(), Engine: shownEngine(d), Status: "incomplete", Main: main, Owner: d.Role(true), Variables: []string{}, Users: logins[d.ID], Removing: d.State == site.DatabaseRemoving}
		v.Variables = append(v.Variables, suppliedBy(s, d, vars, uses)...)
		if d.State == "complete" {
			v.Status, v.Access = "ready", "unknown"
			v.Applied = s.Active.ID != "" && !s.Stopped && s.Active.Config >= d.Config
		}
		out = append(out, v)
	}
	select {
	case databaseSlots <- struct{}{}:
		defer func() { <-databaseSlots }()
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		for i, d := range s.Databases() {
			if d.State != "complete" {
				continue
			}
			if m.tools.on(d.Engine).Managed(ctx, d) == nil {
				out[i].Access = "verified"
			}
			if size, e := databaseSize(ctx, d); e == nil {
				out[i].SizeBytes = &size
			}
			if out[i].Main && s.Type == "php" && out[i].Applied {
				out[i].Migrations = m.migrationsOffered(ctx, s, target)
			}
		}
	default:
	}
	if s.Provisioning() {
		if busy, e := m.host.reservations(ctx); e == nil && busy.WorkRequest != "" && busy.has(s.Domain) {
			for i := range out {
				if out[i].Status == "incomplete" && !out[i].Removing {
					out[i].Status = "provisioning"
				}
			}
		}
	}
	return out, nil
}

func (m SiteManager) migrationsOffered(ctx context.Context, s site.Site, target error) string {
	switch m.definition(ctx, s, s.Active, laravelMigrate) {
	case "":
	case "artisan_missing", "php_missing":
		return ""
	default:
		return "unverified"
	}
	if errors.Is(target, agent.Refusal("migration_target")) {
		return "own_connection"
	}
	if target != nil {
		return "unverified"
	}
	return "ready"
}

// ManagementRecentReleases lists the newest published revisions of all
// active sites, newest first.
func (m SiteManager) ManagementRecentReleases(ctx context.Context, limit int) ([]management.SiteRelease, error) {
	return m.recentReleases(ctx, func(db *inventory.Store) ([]inventory.Release, error) { return db.RecentReleases(ctx, limit) })
}

// ManagementOwnReleases is the same list for somebody who sees only these sites.
func (m SiteManager) ManagementOwnReleases(ctx context.Context, own []string, limit int) ([]management.SiteRelease, error) {
	return m.recentReleases(ctx, func(db *inventory.Store) ([]inventory.Release, error) { return db.RecentReleasesOf(ctx, own, limit) })
}

func (m SiteManager) recentReleases(ctx context.Context, find func(*inventory.Store) ([]inventory.Release, error)) (out []management.SiteRelease, err error) {
	var rows []inventory.Release
	sites := map[string]site.Site{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if rows, e = find(db); e != nil {
			return e
		}
		for _, r := range rows {
			if _, ok := sites[r.SiteID]; ok {
				continue
			}
			s, e := db.ActiveEnvironment(ctx, r.SiteID)
			if e != nil {
				return e
			}
			if s.ServerID != h.ID {
				return errors.New("foreign inventory row")
			}
			sites[r.SiteID] = s
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out = []management.SiteRelease{}
	for _, r := range rows {
		s := sites[r.SiteID]
		out = append(out, management.SiteRelease{EnvironmentID: s.ID, Domain: s.Domain, Type: s.Type, Release: m.history(r, s.Revision)})
	}
	return out, nil
}

// history is one row of the history, with the code of a version from files.
func (m SiteManager) history(r inventory.Release, live int64) management.Release {
	v := release(r, live)
	if v.Code = m.codeOf(site.Candidate{Image: r.Image, Tree: r.Tree, Digest: r.Digest, Static: r.Static}); v.Code != nil || r.Digest != "" {
		kept := m.hasFiles(r.Tree) && !r.Removed
		v.Kept = &kept
	}
	return v
}

// release maps an inventory record to the fixed codes of the public contract.
func release(r inventory.Release, live int64) management.Release {
	v := management.Release{
		Revision:    r.Revision,
		PublishedAt: r.Published.UTC().Format(time.RFC3339),
		Action:      releaseActions[r.Operation],
		Visibility:  "local",
		Source:      "operator",
		Live:        r.Revision == live,
		Folder:      r.Folder,
		Label:       r.Label,
		Request:     r.Request,
	}
	if v.Action == "" {
		v.Action = "other"
	}
	if r.Mode == "public" {
		v.Visibility = "public"
	}
	if r.CI {
		v.Source = "ci"
	}
	return v
}

var releaseActions = map[string]string{
	"site.activate": "deploy", "site.rollback": "rollback", "site.promote": "promote",
	"site.cutover": "cutover", "site.publish": "publish", "site.restart": "restart",
	inventory.RuntimeOp: "runtime",
}

func siteState(s site.Site) string {
	switch state := s.State(); state {
	case "registered", "stopped", "local-active", "public-active", "private-pulling", "private-creating", "private-starting", "private-probing", "private-removing", "private-ready":
		return state
	}
	return "unknown"
}

// projectProcesses reads worker groups and the scheduler state of one site.
func projectProcesses(ctx context.Context, ops processEngine, s site.Site, ps []site.Process) (workers []management.Worker, scheduler string, e error) {
	workers, scheduler = []management.Worker{}, "disabled"
	for _, p := range ps {
		if e = ctx.Err(); e != nil {
			return nil, "", e
		}
		state := observedProcess(ctx, ops, s, p)
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if p.Role == "scheduler" {
			switch state {
			case "running", "stopped", "missing", "restarting", "paused":
				scheduler = state
			case "repeated restarts within two minutes":
				scheduler = "restarting"
			default:
				scheduler = "unknown"
			}
			if p.Draining {
				scheduler = "draining"
			}
			continue
		}
		if p.Role != "worker" {
			continue
		}
		if p.Group == "" {
			p.Group, p.Replicas = "default", 1
		}
		if len(workers) == 0 || workers[len(workers)-1].Group != p.Group {
			workers = append(workers, management.Worker{Group: p.Group})
		}
		g := &workers[len(workers)-1]
		if p.Enabled {
			g.Desired, g.DrainSeconds = p.Replicas, p.GraceSeconds
		} else if g.DrainSeconds == 0 {
			g.DrainSeconds = p.GraceSeconds
		}
		if state == "unknown" || state == "conflict" {
			g.Unknown++
		}
		if state == "running" && p.Enabled {
			g.Running++
		}
	}
	return workers, scheduler, nil
}

// Attempt scopes can be reused domains, so only receipts count, and only while
// the archive itself is there.
// environmentBackups maps server and environment to the newest receipt that
// contains it: its own backup, or a whole-server one that lists it.
func (m SiteManager) environmentBackups(ctx context.Context) (map[[2]string]time.Time, error) {
	latest := map[[2]string]time.Time{}
	root := m.host.backups()
	if err := private(root, true); os.IsNotExist(err) {
		return latest, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !backup.ValidID(entry.Name()) {
			continue
		}
		r, e := m.readReceipt(entry.Name())
		// Doctor reports damaged receipts by ID. Keep the latest readable
		// observation available even if another environment lost its receipt.
		if e != nil {
			continue
		}
		if !m.host.archivePresent(r) {
			continue
		}
		for _, scope := range append(m.host.includedSites(r), r.Scope) {
			key := [2]string{r.ServerID, scope}
			if r.Completed.After(latest[key]) {
				latest[key] = r.Completed
			}
		}
	}
	return latest, nil
}

// Resolve only a current environment. Execute repeats the binding check
// under admission, before the queue may make its running transition.
func (m SiteManager) ManagementBackup(ctx context.Context, id string, revision int64) (domain string, b agent.Binding, err error) {
	if !backup.ValidID(id) {
		return "", b, site.ErrMissing
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return e
		}
		if s.ServerID != h.ID || s.Domain == "" {
			return site.ErrMissing
		}
		if s.Revision != revision {
			return agent.ErrRevision
		}
		if e = wholeDatabases(s); e != nil {
			return e
		}
		inv, e := db.InventoryID()
		if e != nil {
			return e
		}
		b = agent.Binding{Server: h.ID, Inventory: inv, Config: s.Config, Environment: id}
		domain = s.Domain
		return m.host.captureSpace(ctx)
	})
	return
}

// recoveryState projects what a restore left to review from stored state
// only. It never runs the cutover check or inspects containers.
func recoveryState(ctx context.Context, db *inventory.Store, s site.Site) (*management.Recovery, error) {
	r := &management.Recovery{}
	if s.Recovery {
		name, taken, err := db.RestoredName(s.ID)
		if err != nil {
			return nil, err
		}
		r.Private, r.PublicName, r.Cutover = true, name, cutoverBlocker(s, taken)
	}
	// Before the worker upgrade nothing can be saved except by a restore.
	if requireWorkerGroups(db) != nil {
		if !r.Private {
			return nil, nil
		}
		return r, nil
	}
	saved, err := db.SuspendedProcesses(ctx, s)
	if err != nil {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		// Unreadable records are unknown, never "nothing to resume".
		return r, nil
	}
	r.Suspended = []management.SuspendedGroup{}
	for _, p := range saved {
		// Disabled or superseded commands stay off, and a saved scheduler is
		// history once a scheduler runs.
		if !p.Enabled || p.Role == "scheduler" && p.Active {
			continue
		}
		g := management.SuspendedGroup{Role: p.Role, DrainSeconds: p.GraceSeconds, State: "manual-enable"}
		if p.Role == "worker" {
			g.Group, g.Replicas, g.State = p.Group, p.Replicas, "suspended"
			if p.Active {
				g.State = "name-in-use"
			}
		}
		r.Suspended = append(r.Suspended, g)
	}
	if !r.Private && len(r.Suspended) == 0 {
		return nil, nil
	}
	return r, nil
}

// cutoverBlocker mirrors the stored-state checks of Cutover and CutoverTarget.
func cutoverBlocker(s site.Site, taken bool) string {
	switch {
	case s.Private || s.EnvironmentName != "production" || s.Mode != "local" || s.Revision == 0:
		return "not_eligible"
	case s.Candidate.Open() || s.Active.Config != s.Config:
		return "pending_change"
	case !s.Direct() && !s.Stopped:
		return "stop_web"
	case taken:
		return "name_taken"
	}
	return "check"
}
