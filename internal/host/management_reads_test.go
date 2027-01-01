// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestManagementReusedDomain(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	spec := site.Spec{Domain: "reuse.test", Type: "static", Health: "/"}
	s, err := m.Create(spec)
	must(t, err)
	var inv string
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		inv, e = db.InventoryID()
		return e
	}))
	target := func() error { return m.ManagementTarget(ctx, s.ServerID, inv, s.ID, s.Domain) }
	must(t, target())
	if !errors.Is(m.ManagementTarget(ctx, s.ServerID, uuid.NewString(), s.ID, s.Domain), site.ErrMissing) {
		t.Fatal("inventory mismatch")
	}
	for i, scope := range []string{s.ID, "host", uuid.NewString()} {
		r := Receipt{ID: uuid.NewString(), Scope: scope, ServerID: s.ServerID, Completed: time.Unix(100+int64(i), 0)}
		saveReceipt(t, l, r, nil)
	}
	// A site that was never deployed has no releases; other sites cannot be read.
	releases, err := m.ManagementReleases(ctx, s.ID, 25)
	must(t, err)
	if releases == nil || len(releases) != 0 {
		t.Fatal(releases)
	}
	if _, err = m.ManagementReleases(ctx, uuid.NewString(), 25); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if recent, err := m.ManagementRecentReleases(ctx, 25); err != nil || recent == nil || len(recent) != 0 {
		t.Fatal(recent, err)
	}
	// Never published: no certificate to check.
	domains, err := m.ManagementDomains(ctx, s.ID)
	must(t, err)
	if len(domains) != 1 || domains[0] != (management.Domain{Domain: s.Domain, Status: "none", Name: s.Domain, Main: true, Mode: "serve", Source: "automatic"}) {
		t.Fatal(domains)
	}
	if _, err = m.ManagementDomains(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	env, err := m.ManagementEnvironment(ctx, s.ID)
	must(t, err)
	if env.LastBackupAt == nil || *env.LastBackupAt != "1970-01-01T00:01:40Z" || env.State != "registered" || env.Workers == nil || env.SchedulerState != "disabled" {
		t.Fatal(env)
	}
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	if len(list) != 1 || list[0].LastBackupAt == nil || *list[0].LastBackupAt != *env.LastBackupAt || list[0].State != "registered" || list[0].Workers != "none" {
		t.Fatal(list)
	}
	// A whole-server backup counts for the sites it contains, and no others.
	for i, sites := range [][]string{{s.ID}, {uuid.NewString()}} {
		saveReceipt(t, l, Receipt{ID: uuid.NewString(), Scope: "host", ServerID: s.ServerID, Completed: time.Unix(200+int64(i), 0)}, sites)
	}
	env, err = m.ManagementEnvironment(ctx, s.ID)
	must(t, err)
	if env.LastBackupAt == nil || *env.LastBackupAt != "1970-01-01T00:03:20Z" {
		t.Fatal(env.LastBackupAt)
	}
	if env.BackupFailed {
		t.Fatal("no backup failed")
	}
	_, _ = m.track("manual", s.Domain, func() (Receipt, error) { return Receipt{}, errors.New("full") })
	if env, err = m.ManagementEnvironment(ctx, s.ID); err != nil || !env.BackupFailed || env.LastBackupAt == nil {
		t.Fatal(env, err)
	}
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	replacement, err := m.Create(spec)
	must(t, err)
	if s.ID == replacement.ID || !errors.Is(target(), site.ErrMissing) {
		t.Fatal("retired identity accepted")
	}
	if _, err = m.ManagementEnvironment(ctx, s.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = m.ManagementReleases(ctx, s.ID, 25); !errors.Is(err, site.ErrMissing) {
		t.Fatal("retired site releases")
	}
	if _, err = m.ManagementRelease(ctx, s.ID, 1); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = m.ManagementSources(ctx, s.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = m.ManagementCI(ctx, s.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = m.ManagementCandidate(ctx, s.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	env, err = m.ManagementEnvironment(ctx, replacement.ID)
	must(t, err)
	if env.LastBackupAt != nil {
		t.Fatal("inherited old backup")
	}
	list, err = m.ManagementList(ctx, "", 26)
	must(t, err)
	if len(list) != 1 || list[0].Summary != env.Summary || list[0].State != env.State || list[0].LastBackupAt != nil {
		t.Fatal(list)
	}
	list, err = m.ManagementList(ctx, replacement.ID, 26)
	must(t, err)
	if len(list) != 0 {
		t.Fatal(list)
	}
}

func TestManagementWorkerProjection(t *testing.T) {
	ctx := t.Context()
	m, d := replicaFixture(t)
	must(t, m.SetProcess(ctx, stageSource, groupRequest("imports", 2)))
	must(t, m.SetProcess(ctx, stageSource, schedulerProcess()))
	d.restarting = "imports/1"
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	for _, s := range list {
		if s.Domain != stageSource {
			continue
		}
		env, err := m.ManagementEnvironment(ctx, s.ID)
		must(t, err)
		if env.Summary != s.Summary || s.Workers != "below-target" || len(env.Workers) != 1 || env.Workers[0].Group != "imports" || env.Workers[0].Desired != 2 || env.Workers[0].Running != 1 || env.Workers[0].DrainSeconds != 30 || env.SchedulerState != "running" {
			t.Fatal(env)
		}
		return
	}
	t.Fatal("missing production")
}

type stalledInspection struct {
	*replicaDocker
	entered chan struct{}
}

func (d stalledInspection) InspectProcessHealth(ctx context.Context, s site.Site, p site.Process) (string, error) {
	d.entered <- struct{}{}
	<-ctx.Done()
	return "", ctx.Err()
}
func TestManagementInspectionBound(t *testing.T) {
	m, d := replicaFixture(t)
	ctx := t.Context()
	must(t, m.SetProcess(ctx, stageSource, groupRequest("imports", 1)))
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	var id string
	for _, s := range list {
		if s.Domain == stageSource {
			id = s.ID
		}
	}
	stalled := stalledInspection{d, make(chan struct{}, 3)}
	m.connect = func() (candidateEngine, error) { return stalled, nil }
	result := make(chan error, 2)
	for range 2 {
		go func() { _, e := m.ManagementEnvironment(ctx, id); result <- e }()
		select {
		case <-stalled.entered:
		case err := <-result:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("inspection never started")
		}
	}
	start := time.Now()
	if _, err = m.ManagementEnvironment(ctx, id); err == nil || time.Since(start) > time.Second {
		t.Fatal("excess detail not rejected immediately")
	}
	// The list never waits for a busy engine: worker health is unknown.
	start = time.Now()
	list, err = m.ManagementList(ctx, "", 26)
	must(t, err)
	if time.Since(start) > time.Second {
		t.Fatal("list waited for inspection")
	}
	for _, s := range list {
		if s.ID == id && s.Workers != "unknown" {
			t.Fatal(s)
		}
	}
	for range 2 {
		if !errors.Is(<-result, context.DeadlineExceeded) {
			t.Fatal("inspection not bounded")
		}
	}
}

// saveReceipt stands for a finished backup with a small archive.
func saveReceipt(t *testing.T, l layout, r Receipt, sites []string) {
	t.Helper()
	r.Size = 1
	dir := filepath.Join(l.backups(), r.ID)
	must(t, os.MkdirAll(dir, 0700))
	raw, err := json.Marshal(r)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "receipt.json"), raw, 0600))
	must(t, os.WriteFile(filepath.Join(dir, backup.Archive), []byte("x"), 0600))
	if sites != nil {
		must(t, l.saveSiteList(r, sites))
	}
}

func TestManagementUnreadableReceipt(t *testing.T) {
	m, _ := replicaFixture(t)
	list, err := m.ManagementList(t.Context(), "", 26)
	must(t, err)
	id := uuid.NewString()
	dir := filepath.Join(m.host.backups(), id)
	must(t, os.MkdirAll(dir, 0700))
	path := filepath.Join(dir, "receipt.json")
	must(t, os.WriteFile(path, []byte("{"), 0600))
	for _, mode := range []os.FileMode{0600, 0644} {
		must(t, os.Chmod(path, mode))
		for _, s := range list {
			_, err = m.ManagementEnvironment(t.Context(), s.ID)
			must(t, err)
		}
		if e := m.backupHealth(time.Now()).Err; !errors.Is(e, ErrBackupWarning) || !strings.Contains(e.Error(), id) {
			t.Fatal(e)
		}
	}
}

func TestManagementBackupBinding(t *testing.T) {
	for _, change := range []string{"retire", "replace", "settings", "revision"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			m, _ := backupFixture(t)
			s, err := m.Create(site.Spec{Domain: "bound.test", Type: "docker", Port: 8080, Health: "/"})
			must(t, err)
			if _, _, err = m.ManagementBackup(ctx, "", 0); !errors.Is(err, site.ErrMissing) {
				t.Fatal(err)
			}
			if _, _, err = m.ManagementBackup(ctx, s.ID, 1); !errors.Is(err, agent.ErrRevision) {
				t.Fatal(err)
			}
			if _, _, err = m.ManagementBackup(lowSpace(ctx), s.ID, 0); !errors.Is(err, backup.ErrSpace) {
				t.Fatal(err)
			}
			domain, b, err := m.ManagementBackup(ctx, s.ID, 0)
			must(t, err)
			r := agent.Request{ID: uuid.NewString(), Domain: domain, Operation: "backup"}
			switch change {
			case "retire", "replace":
				must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
				if change == "replace" {
					_, err = m.Create(s.Spec)
					must(t, err)
				}
			case "settings":
				_, err = m.ChangeSettings(s.Domain, map[string]site.Setting{"VALUE": {Value: "changed"}})
				must(t, err)
			case "revision":
				r.ExpectedRevision = 1
			}
			result := m.Execute(ctx, agent.Job{ID: r.ID, Actor: uuid.NewString(), Binding: b}, r, func() bool { t.Fatal("stale request reached running"); return false })
			if result.State != agent.Failed {
				t.Fatal(result)
			}
			attempts, err := m.BackupHistory()
			must(t, err)
			if len(attempts) != 0 {
				t.Fatal("unexpected capture")
			}
		})
	}
}

func TestManagementActiveBatch(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	spec := site.Spec{Domain: "batch.test", Type: "static", Health: "/"}
	s, err := m.Create(spec)
	must(t, err)
	var inv string
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		inv, e = db.InventoryID()
		return e
	}))
	good := management.Target{Server: s.ServerID, Inventory: inv, Environment: s.ID, Domain: s.Domain}
	wrongDomain, wrongServer, wrongInventory, missing := good, good, good, good
	wrongDomain.Domain = "other.test"
	wrongServer.Server = uuid.NewString()
	wrongInventory.Inventory = uuid.NewString()
	missing.Environment = uuid.NewString()
	got, err := m.ManagementActive(ctx, []management.Target{good, wrongDomain, wrongServer, wrongInventory, missing})
	must(t, err)
	if len(got) != 5 || !got[0] || got[1] || got[2] || got[3] || got[4] {
		t.Fatal(got)
	}
	if got, err = m.ManagementActive(ctx, nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	if got, err = m.ManagementActive(ctx, []management.Target{good}); err != nil || got[0] {
		t.Fatal("retired environment reported active")
	}
}

func TestReleaseCodes(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		in   inventory.Release
		want management.Release
	}{
		{inventory.Release{Revision: 3, Operation: "site.rollback", Mode: "public", CI: false, Label: "v1.4.2", Published: at},
			management.Release{Revision: 3, PublishedAt: "2026-12-19T10:00:00Z", Action: "rollback", Visibility: "public", Source: "operator", Live: true, Label: "v1.4.2"}},
		{inventory.Release{Revision: 2, Operation: "site.activate", Mode: "local", CI: true, Published: at},
			management.Release{Revision: 2, PublishedAt: "2026-12-19T10:00:00Z", Action: "deploy", Visibility: "local", Source: "ci"}},
		{inventory.Release{Revision: 1, Operation: "site.unexpected", Mode: "other", Published: at},
			management.Release{Revision: 1, PublishedAt: "2026-12-19T10:00:00Z", Action: "other", Visibility: "local", Source: "operator"}},
	} {
		if got := release(tc.in, 3); got != tc.want {
			t.Fatal(got)
		}
	}
}

func TestManagementDatabases(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	s, err := m.Create(site.Spec{Domain: "data.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	list, err := m.ManagementDatabases(ctx, s.ID)
	must(t, err)
	if list == nil || len(list) != 0 {
		t.Fatal("database without provisioning", list)
	}
	key, err := os.ReadFile(l.key())
	must(t, err)
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		_, e := db.PlanDatabase(s, "app", key)
		return e
	}))
	sizes := 0
	defer func(before func(context.Context, site.Database) (int64, error)) { databaseSize = before }(databaseSize)
	databaseSize = func(ctx context.Context, d site.Database) (int64, error) {
		sizes++
		if _, ok := ctx.Deadline(); !ok || d.Name != "app" {
			return 0, errors.New("unbounded size check")
		}
		return 1 << 20, nil
	}
	// Provisioning stopped: no size check and no size.
	list, err = m.ManagementDatabases(ctx, s.ID)
	must(t, err)
	if len(list) != 1 || list[0].Name != "app" || list[0].Engine != "postgresql-16" || list[0].Status != "incomplete" || !list[0].Main || list[0].Access != "" || list[0].SizeBytes != nil || sizes != 0 {
		t.Fatal(list)
	}
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		current, e := db.Site(s.Domain)
		if e != nil {
			return e
		}
		return db.FinishDatabase(current)
	}))
	list, err = m.ManagementDatabases(ctx, s.ID)
	must(t, err)
	if len(list) != 1 || list[0].Status != "ready" || list[0].SizeBytes == nil || *list[0].SizeBytes != 1<<20 {
		t.Fatal(list)
	}
	databaseSize = func(context.Context, site.Database) (int64, error) {
		return 0, errors.New("PostgreSQL operation failed")
	}
	list, err = m.ManagementDatabases(ctx, s.ID)
	must(t, err)
	if len(list) != 1 || list[0].Status != "ready" || list[0].SizeBytes != nil {
		t.Fatal("size failure must not fail the read", list)
	}
	if _, err = m.ManagementDatabases(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

func TestManagementBackups(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	s, err := m.Create(site.Spec{Domain: "points.test", Type: "static", Health: "/"})
	must(t, err)
	defer func(before string) { scheduleDir = before }(scheduleDir)
	scheduleDir = t.TempDir()
	list, err := m.ManagementBackups(ctx, s.ID)
	must(t, err)
	if list.Items == nil || len(list.Items) != 0 || list.Schedule != nil {
		t.Fatal(list)
	}
	// Three of the site's own backups, one host set and another site's set.
	var ids []string
	for i, scope := range []string{s.ID, s.ID, s.ID, "host", uuid.NewString()} {
		r := Receipt{ID: uuid.NewString(), Scope: scope, ServerID: s.ServerID, Size: int64(1000 + i), Completed: time.Unix(100+int64(i), 0)}
		dir := filepath.Join(l.backups(), r.ID)
		must(t, os.MkdirAll(dir, 0700))
		raw, err := json.Marshal(r)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "receipt.json"), raw, 0600))
		ids = append(ids, r.ID)
	}
	// A damaged receipt is left out.
	must(t, os.MkdirAll(filepath.Join(l.backups(), uuid.NewString()), 0700))
	record := func(kind, id string, fail error) {
		_, _ = m.track(kind, id, func() (Receipt, error) { return Receipt{ID: id}, fail })
	}
	record("offsite", ids[2], nil)
	record("offsite", ids[1], errors.New("storage"))
	record("verify", ids[2], errors.New("mismatch"))
	time.Sleep(10 * time.Millisecond)
	record("verify", ids[2], nil)
	// The operator's check of a missing archive is a failed check.
	if _, err = m.CheckBackup(ids[1]); err == nil {
		t.Fatal("verified a backup without an archive")
	}
	if _, err = m.CheckBackup("../x"); err == nil {
		t.Fatal("invalid ID")
	}
	list, err = m.ManagementBackups(ctx, s.ID)
	must(t, err)
	want := []management.RecoveryPoint{
		{ID: ids[2], CompletedAt: "1970-01-01T00:01:42Z", SizeBytes: 1002, Offsite: true, Check: "passed"},
		{ID: ids[1], CompletedAt: "1970-01-01T00:01:41Z", SizeBytes: 1001, Check: "failed"},
		{ID: ids[0], CompletedAt: "1970-01-01T00:01:40Z", SizeBytes: 1000, Check: "unchecked"},
	}
	if !reflect.DeepEqual(list.Items, want) {
		t.Fatal(list.Items)
	}
	// Doctor ignores verify records.
	if c := m.backupHealth(time.Now()); c.Err != nil && strings.Contains(c.Err.Error(), "verify") {
		t.Fatal(c.Err)
	}
	// Only an exact rendering counts; enabling is the wants link.
	timers := scheduler{dir: scheduleDir, ctl: func(...string) error { return nil }, offsite: true}
	must(t, timers.install(s.ID, s.ServerID, s.ID, "03:30"))
	list, err = m.ManagementBackups(ctx, s.ID)
	must(t, err)
	if list.Schedule == nil || *list.Schedule != (management.BackupSchedule{Daily: "03:30", Offsite: true, To: "offsite.json", Settings: management.ScheduleSettings{Frequency: management.Daily, Time: "03:30"}, Health: management.ScheduleDisabled}) {
		t.Fatal(list.Schedule)
	}
	name := "keelstead-backup-" + s.ID + ".timer"
	must(t, os.MkdirAll(filepath.Join(scheduleDir, "timers.target.wants"), 0755))
	must(t, os.Symlink(filepath.Join(scheduleDir, name), filepath.Join(scheduleDir, "timers.target.wants", name)))
	if list, err = m.ManagementBackups(ctx, s.ID); err != nil || list.Schedule == nil || !list.Schedule.Active {
		t.Fatal(list.Schedule, err)
	}
	must(t, os.WriteFile(filepath.Join(scheduleDir, name), []byte("[Timer]\nOnCalendar=*-*-* 03:30:00 UTC\n"), 0644))
	if list, err = m.ManagementBackups(ctx, s.ID); err != nil || list.Schedule != nil {
		t.Fatal("edited timer", list.Schedule, err)
	}
	if _, err = m.ManagementBackups(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

func TestManagementSettings(t *testing.T) {
	ctx := t.Context()
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check { return nil }}
	app, err := m.Create(site.Spec{Domain: "settings.test", Type: "docker", Port: 8080, Health: "/up"})
	must(t, err)
	got, err := m.ManagementSettings(ctx, app.ID)
	must(t, err)
	if got.Folder.Ready || got.Folder.Active != "" {
		t.Fatal("schema 27 cannot save folders", got.Folder)
	}
	if got.Port != 8080 || got.HealthPath != "/up" || got.MemoryMiB != 256 || got.Uploads || got.SPA || got.Variables == nil || len(got.Variables) != 0 || got.Pending {
		t.Fatal(got)
	}
	_, err = m.ChangeSettings(app.Domain, map[string]site.Setting{"APP_ENV": {Value: "production"}, "APP_KEY": {Value: "do-not-send", Secret: true}})
	must(t, err)
	got, err = m.ManagementSettings(ctx, app.ID)
	must(t, err)
	if !reflect.DeepEqual(got.Variables, []management.Variable{{Name: "APP_ENV", Hidden: true, Pending: true}, {Name: "APP_KEY", Secret: true, Pending: true}}) || !got.Pending {
		t.Fatal(got)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "production") || strings.Contains(string(raw), "do-not-send") {
		t.Fatal("setting value sent", string(raw))
	}
	static, err := m.Create(site.Spec{Domain: "spa.test", Type: "static", Health: "/", SPA: true})
	must(t, err)
	got, err = m.ManagementSettings(ctx, static.ID)
	must(t, err)
	if got.Port != 0 || got.MemoryMiB != 0 || got.HealthPath != "" || !got.SPA || len(got.Variables) != 0 {
		t.Fatal(got)
	}
	if _, err = m.ManagementSettings(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

func TestManagementStaging(t *testing.T) {
	ctx := t.Context()
	m, _, b := stagingFixture(t, "docker", "")
	list, err := m.ManagementList(ctx, "", 26)
	must(t, err)
	ids := map[string]management.SiteItem{}
	for _, s := range list {
		ids[s.Domain] = s
	}
	prod, stage := ids[stageSource], ids[stageTarget]
	if prod.Environment != "production" || stage.Environment != "staging" {
		t.Fatal(list)
	}
	got, err := m.ManagementStaging(ctx, prod.ID)
	must(t, err)
	want := management.StageCopy{Summary: stage.Summary, ClonedFrom: b.Revision, Database: "none"}
	if got.Environment != "production" || got.Production != nil || got.Copy == nil || *got.Copy != want {
		t.Fatal(got, got.Copy)
	}
	got, err = m.ManagementStaging(ctx, stage.ID)
	must(t, err)
	if got.Environment != "staging" || got.Copy != nil || got.Production == nil || *got.Production != prod.Summary {
		t.Fatal(got)
	}
	// A production deployment after the copy was made.
	c, err := m.Launch(ctx, stageSource, sourceImage, 1)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	got, err = m.ManagementStaging(ctx, prod.ID)
	must(t, err)
	if got.Copy == nil || !got.Copy.ProductionChanged || got.Copy.ClonedFrom != b.Revision {
		t.Fatal(got.Copy)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), b.ID) || strings.Contains(string(raw), b.Digest) {
		t.Fatal("baseline identity sent", string(raw))
	}
	if _, err = m.ManagementStaging(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	// A site without a staging copy.
	solo, err := m.Create(site.Spec{Domain: "solo.test", Type: "static", Health: "/"})
	must(t, err)
	if got, err = m.ManagementStaging(ctx, solo.ID); err != nil || got.Environment != "production" || got.Copy != nil || got.Production != nil {
		t.Fatal(got, err)
	}
}

func TestManagementServer(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	write := func(name, body string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)) }
	write("meminfo", "MemTotal:        8000000 kB\nMemFree:          100000 kB\nMemAvailable:    5000000 kB\n")
	write("loadavg", "0.82 0.70 0.55 1/300 4242\n")
	write("stat", "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n")
	write("os-release", "NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nVERSION_CODENAME=noble\n")
	oldProc, oldRelease, oldName, oldWait := procDir, osRelease, hostName, cpuWait
	t.Cleanup(func() { procDir, osRelease, hostName, cpuWait = oldProc, oldRelease, oldName, oldWait })
	procDir, osRelease = dir, filepath.Join(dir, "os-release")
	hostName = func() (string, error) { return "vps-1.example.net", nil }
	// 150 busy of 200 more jiffies between the samples.
	cpuWait = func(context.Context) error { write("stat", "cpu  200 0 150 740 110 0 0 0 0 0\n"); return nil }
	m := SiteManager{host: layout{data: dir}}
	got, err := m.ManagementServer(ctx)
	must(t, err)
	if got.Hostname != "vps-1.example.net" || got.System != "ubuntu-24.04" || got.CPUs < 1 || got.CPUPercent == nil || *got.CPUPercent != 75 ||
		got.Memory == nil || *got.Memory != (management.Usage{UsedBytes: 3000000 << 10, TotalBytes: 8000000 << 10}) ||
		got.Load1 == nil || *got.Load1 != 0.82 || got.Disk == nil || got.Disk.TotalBytes <= 0 || got.Disk.UsedBytes > got.Disk.TotalBytes {
		t.Fatalf("%+v", got)
	}
	// Unreadable or odd inputs give empty readings, never a failure.
	write("meminfo", "MemTotal: 10 kB\nMemAvailable: 20 kB\n")
	write("loadavg", "busy\n")
	write("stat", "intr 1 2\n")
	write("os-release", "ID=debian\nVERSION_ID=\"12\"\n")
	hostName = func() (string, error) { return "Bad Host!", nil }
	m.host.data = filepath.Join(dir, "missing")
	got, err = m.ManagementServer(ctx)
	must(t, err)
	if got.Hostname != "" || got.System != "other" || got.CPUPercent != nil || got.Memory != nil || got.Disk != nil || got.Load1 != nil {
		t.Fatalf("%+v", got)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	write("stat", "cpu  1 0 1 1 1\n")
	cpuWait = oldWait
	if _, err = m.ManagementServer(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMetricHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	m := SiteManager{host: layout{data: dir}}
	path := m.host.historyPath()
	now := time.Date(2026, 12, 19, 12, 0, 30, 0, time.UTC)
	oldNow := historyNow
	t.Cleanup(func() { historyNow = oldNow })
	historyNow = func() time.Time { return now }
	// A new server has no file yet. Opening the charts must not create one.
	if h, err := m.ManagementHistory(ctx, "1h"); err != nil || len(h.Points) != 60 || h.Points[59] != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("a read created the history")
	}
	end := now.Unix() / 60
	// Ten minutes recorded, then a gap, then the last two minutes.
	for i := int64(0); i < 60; i++ {
		if i >= 10 && i < 58 {
			continue
		}
		must(t, writeSample(path, metricSample{Minute: end - 59 + i, CPU: uint16(1000 + i*100), Memory: 5000, Disk: noReading16, Load: 82}))
	}
	if info, err := os.Stat(path); err != nil || info.Size() != historySize || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}
	h, err := m.ManagementHistory(ctx, "1h")
	must(t, err)
	if h.Range != "1h" || h.StepSeconds != 60 || h.End != "2026-12-19T12:00:00Z" || len(h.Points) != 60 {
		t.Fatal(h.Range, h.StepSeconds, h.End, len(h.Points))
	}
	p := h.Points[0]
	if p == nil || *p.CPUPercent != 10 || *p.MemoryPercent != 50 || p.DiskPercent != nil || *p.Load1 != 0.82 || h.Points[10] != nil || h.Points[57] != nil || *h.Points[59].CPUPercent != 69 {
		t.Fatal(p, h.Points[10], h.Points[59])
	}
	// Six-minute points average what was recorded in each.
	h, err = m.ManagementHistory(ctx, "6h")
	must(t, err)
	if h.StepSeconds != 360 || h.Points[59] == nil || *h.Points[59].CPUPercent != 68.5 || h.Points[0] != nil {
		t.Fatal(h.Points[59], h.Points[0])
	}
	// A week later the same slots hold newer minutes: old ones are gone.
	must(t, writeSample(path, metricSample{Minute: end + historySlots, CPU: 4200, Memory: 1, Disk: 2, Load: 3}))
	now = now.Add(historySlots * time.Minute)
	h, err = m.ManagementHistory(ctx, "7d")
	must(t, err)
	count := 0
	for _, p := range h.Points {
		if p != nil {
			count++
		}
	}
	if count != 1 || h.Points[59] == nil || *h.Points[59].CPUPercent != 42 {
		t.Fatal(count, h.Points[59])
	}
	// A damaged slot reads as empty; a damaged file starts fresh.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	_, err = f.WriteAt([]byte{0xff}, historyHeader+((end+historySlots)%historySlots)*historySlot+9)
	must(t, err)
	must(t, f.Close())
	if h, err = m.ManagementHistory(ctx, "1h"); err != nil || h.Points[59] != nil {
		t.Fatal(err, h.Points[59])
	}
	must(t, os.WriteFile(path, []byte("not history"), 0o600))
	if h, err = m.ManagementHistory(ctx, "24h"); err != nil || len(h.Points) != 60 || h.Points[59] != nil {
		t.Fatal(err)
	}
	// Only the writer starts a fresh file. A reader that did it could wipe the
	// minute being written.
	if raw, _ := os.ReadFile(path); string(raw) != "not history" {
		t.Fatal("a read changed the file")
	}
	must(t, writeSample(path, metricSample{Minute: end + historySlots, CPU: 4200, Memory: 1, Disk: 2, Load: 3}))
	if h, err = m.ManagementHistory(ctx, "1h"); err != nil || h.Points[59] == nil || *h.Points[59].CPUPercent != 42 {
		t.Fatal(err, h.Points[59])
	}
	if _, err = m.ManagementHistory(ctx, "2h"); err == nil {
		t.Fatal("unknown range")
	}
	// A symlinked file is refused, not followed.
	must(t, os.Remove(path))
	must(t, os.Symlink(filepath.Join(dir, "elsewhere"), path))
	if _, err = m.ManagementHistory(ctx, "1h"); err == nil {
		t.Fatal("followed a symlink")
	}
	if _, err = os.Stat(filepath.Join(dir, "elsewhere")); !os.IsNotExist(err) {
		t.Fatal("wrote through a symlink")
	}
}

func TestRecordHistory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)) }
	write("meminfo", "MemTotal: 8000 kB\nMemAvailable: 6000 kB\n")
	write("loadavg", "1.50 1 1 1/1 1\n")
	write("stat", "cpu  100 0 0 900 0 0 0 0\n")
	oldProc := procDir
	t.Cleanup(func() { procDir = oldProc })
	procDir = dir
	m := SiteManager{host: layout{data: dir}}
	ctx, cancel := context.WithCancel(t.Context())
	tick := make(chan time.Time)
	done := make(chan struct{})
	go func() { defer close(done); m.recordHistory(ctx, tick) }()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	tick <- at // the counters have not moved since the start: no CPU reading
	// The first sample must be on disk before the counters move. Reading it with
	// readSamples could recreate the file under the writer.
	for slot := at.Unix() / 60 % historySlots; ; time.Sleep(time.Millisecond) {
		if b, _ := os.ReadFile(m.host.historyPath()); len(b) == historySize {
			if _, ok := decodeSample(b[historyHeader+slot*historySlot:][:historySlot], slot); ok {
				break
			}
		}
	}
	write("stat", "cpu  200 0 0 1000 0 0 0 0\n")
	tick <- at.Add(time.Minute)
	cancel()
	<-done
	samples, err := readSamples(m.host.historyPath(), at.Unix()/60+1, 2)
	must(t, err)
	first, second := samples[at.Unix()/60], samples[at.Unix()/60+1]
	if first.CPU != noReading16 || first.Memory != 2500 || first.Load != 150 || second.CPU != 5000 || second.Disk == noReading16 {
		t.Fatalf("%+v %+v", first, second)
	}
}

func TestManagementServices(t *testing.T) {
	ctx := t.Context()
	// A PHP 8.4 production site; its staging copy has no live release yet.
	m, _, _ := stagingFixture(t, "php", "FrankenPHP v1.9.0 PHP 8.4.12 extensions Core,json,pdo_pgsql")
	oldRun, oldNetwork := runCommand, networkCheck
	t.Cleanup(func() { runCommand, networkCheck = oldRun, oldNetwork })
	var ran [][]string
	var mu sync.Mutex
	runCommand = func(_ context.Context, path string, args ...string) ([]byte, error) {
		mu.Lock()
		ran = append(ran, append([]string{path}, args...))
		mu.Unlock()
		switch path {
		case "/usr/bin/caddy":
			return []byte("v2.10.2 h1:abc=\n"), nil
		case "/usr/lib/postgresql/16/bin/postgres":
			return []byte("postgres (PostgreSQL) 16.11 (Ubuntu 16.11-0ubuntu0.24.04.1)\n"), nil
		case "/usr/bin/docker":
			return []byte("29.1.3\n"), nil
		case "/usr/local/bin/keelstead-api":
			return []byte("keelstead-api v0.3.8 dashboard-sha256=abc\n"), nil
		case "/usr/bin/systemctl":
			return []byte("Id=caddy.service\nActiveState=active\nMemoryCurrent=100663296\n\n" +
				"Id=postgresql@16-main.service\nActiveState=failed\nMemoryCurrent=[not set]\n\n" +
				"Id=docker.service\nActiveState=active\nMemoryCurrent=18446744073709551615\n\n" +
				"Id=keelstead-agent.service\nActiveState=active\nMemoryCurrent=42991616\n\n" +
				"Id=keelstead-api.service\nActiveState=inactive\nMemoryCurrent=1000\n\n" +
				"Id=keelstead-network.service\nActiveState=active\n"), nil
		}
		return nil, errors.New("unexpected command")
	}
	networkCheck = func() error { return nil }
	got, err := m.ManagementServices(ctx)
	must(t, err)
	mem := func(n int64) *int64 { return &n }
	want := []management.Service{
		{Name: "caddy", Version: "2.10.2", MemoryBytes: mem(100663296), State: "running"},
		{Name: "postgresql", Version: "16.11", State: "failed"},
		{Name: "docker", Version: "29.1.3", State: "running"},
		{Name: "agent", Version: strings.TrimPrefix(agent.Version, "v"), MemoryBytes: mem(42991616), State: "running"},
		{Name: "api", Version: "0.3.8", State: "stopped"},
		{Name: "network", State: "active"},
	}
	if raw, _ := json.Marshal(got.Services); string(raw) != string(must2(json.Marshal(want))) {
		t.Fatal(string(raw))
	}
	if len(ran) != 5 || !slices.ContainsFunc(ran, func(c []string) bool {
		return c[0] == "/usr/bin/systemctl" && slices.Contains(c, "postgresql@16-main.service")
	}) {
		t.Fatal(ran)
	}
	runtimes := []management.RuntimeUse{
		{Runtime: "php", Version: "8.5", Template: true}, {Runtime: "php", Version: "8.4", Sites: 1, Template: true},
		{Runtime: "node", Version: "26", Template: true}, {Runtime: "node", Version: "24", Template: true},
		{Runtime: "python", Version: "3.15", Template: true}, {Runtime: "python", Version: "3.14", Template: true}, {Runtime: "python", Version: "3.13", Template: true},
	}
	if !slices.Equal(got.Runtimes, runtimes) {
		t.Fatal(got.Runtimes)
	}
	// Unreadable output gives empty versions and unknown states, never values.
	runCommand = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Id=caddy.service\nActiveState=reloading\n"), nil
	}
	networkCheck = func() error { return errors.New("rules changed") }
	got, err = m.ManagementServices(ctx)
	must(t, err)
	for _, s := range got.Services {
		if s.Name != "agent" && s.Version != "" || s.MemoryBytes != nil || s.Name != "network" && s.State != "unknown" || s.Name == "network" && s.State != "missing" {
			t.Fatalf("%+v", s)
		}
	}
	for runtime, want := range map[string][2]string{"go1.26.0": {"go", "1.26"}, "Node.js v24.11.0": {"node", "24"}, "FrankenPHP v1.9.0 PHP 8.5.0 extensions Core": {"php", "8.5"}} {
		kind := want[0]
		if got, ok := runtimeKey(kind, runtime); !ok || got != want {
			t.Fatal(runtime, got)
		}
	}
	if _, ok := runtimeKey("php", "PHP 8.4"); ok || compareVersions("1.10", "1.9") <= 0 {
		t.Fatal("bad parse")
	}
}

func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestManagementServerBackups(t *testing.T) {
	ctx := t.Context()
	m, _ := previewLab(t)
	defer func(before string) { scheduleDir = before }(scheduleDir)
	scheduleDir = t.TempDir()
	list, err := m.ManagementServerBackups(ctx)
	must(t, err)
	if list.Items == nil || len(list.Items) != 0 || list.Schedule != nil || list.Offsite != "missing" || list.Retired == nil || len(list.Retired) != 0 {
		t.Fatalf("%+v", list)
	}
	// Retire a published static site, then take a whole-server backup.
	s, err := m.Create(site.Spec{Domain: "asset.test", Type: "static", Health: "/"})
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("kept"), 0600))
	c, err := m.Prepare(ctx, s.Domain, "static", dir, 0, false)
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	live, err := m.Create(site.Spec{Domain: "live.test", Type: "static", Health: "/"})
	must(t, err)
	receipt, err := m.Backup(ctx, "", "test")
	must(t, err)
	// The site's own backup is not a server recovery point.
	if _, err = m.Backup(ctx, live.Domain, "test"); err != nil {
		t.Fatal(err)
	}
	timers := scheduler{dir: scheduleDir, ctl: func(...string) error { return nil }}
	must(t, timers.install(s.ServerID, s.ServerID, "host", "02:15"))
	must(t, os.WriteFile(filepath.Join(m.host.config, "offsite.json"), []byte("{"), 0600))
	list, err = m.ManagementServerBackups(ctx)
	must(t, err)
	if len(list.Items) != 1 || list.Items[0].ID != receipt.ID || list.Items[0].Check != "unchecked" || list.Items[0].SizeBytes != receipt.Size {
		t.Fatalf("%+v", list.Items)
	}
	if list.Schedule == nil || list.Schedule.Daily != "02:15" || list.Schedule.Offsite || list.Offsite != "invalid" {
		t.Fatalf("%+v %s", list.Schedule, list.Offsite)
	}
	if len(list.Retired) != 1 {
		t.Fatal(list.Retired)
	}
	r := list.Retired[0]
	if r.ID != s.ID || r.Domain != "asset.test" || r.Type != "static" || r.Environment != "production" || r.PurgePending {
		t.Fatalf("%+v", r)
	}
	if at, e := time.Parse(time.RFC3339, r.RetiredAt); e != nil || time.Since(at) > time.Hour {
		t.Fatal(r.RetiredAt)
	}
	// A site timer is not the server's schedule.
	must(t, os.Remove(filepath.Join(scheduleDir, "keelstead-backup-"+s.ServerID+".timer")))
	must(t, timers.install(live.ID, s.ServerID, live.ID, "04:00"))
	if list, err = m.ManagementServerBackups(ctx); err != nil || list.Schedule != nil {
		t.Fatal(list.Schedule, err)
	}
	if retiredAt("2026-12-19 10:11:12") != "2026-12-19T10:11:12Z" || retiredAt("yesterday") != "" {
		t.Fatal("retired time")
	}
}

func TestManagementStorage(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	defer func(s, p string, i func(context.Context) (int64, error), b time.Duration) {
		staticRoot, postgresData, imageBytes, measureBudget = s, p, i, b
	}(staticRoot, postgresData, imageBytes, measureBudget)
	root := t.TempDir()
	staticRoot, postgresData = filepath.Join(root, "public"), filepath.Join(root, "postgresql")
	imageBytes = func(context.Context) (int64, error) { return 5 << 30, nil }
	write := func(dir string, n int) {
		must(t, os.MkdirAll(dir, 0700))
		must(t, os.WriteFile(filepath.Join(dir, uuid.NewString()), make([]byte, n), 0600))
	}
	write(filepath.Join(staticRoot, "a", "b"), 64<<10)
	write(postgresData, 128<<10)
	write(filepath.Join(l.sites, "x", "uploads"), 32<<10)
	must(t, os.Symlink("/etc", filepath.Join(staticRoot, "link")))
	got, err := m.ManagementStorage(t.Context())
	must(t, err)
	if got.TotalBytes <= 0 || got.UsedBytes <= 0 || got.UsedBytes > got.TotalBytes || len(got.Categories) != 6 {
		t.Fatalf("%+v", got)
	}
	size := map[string]int64{}
	for i, c := range got.Categories {
		if c.Name != []string{"images", "backups", "static", "uploads", "postgresql", "other"}[i] || c.SizeBytes == nil {
			t.Fatalf("%+v", got.Categories)
		}
		size[c.Name] = *c.SizeBytes
	}
	// Allocated sizes: at least the bytes written, never the link's target.
	if size["images"] != 5<<30 || size["static"] < 64<<10 || size["static"] > 1<<20 || size["postgresql"] < 128<<10 || size["uploads"] < 32<<10 {
		t.Fatal(size)
	}
	// A category not measured in time is null, and so is other.
	measureBudget = 50 * time.Millisecond
	imageBytes = func(ctx context.Context) (int64, error) { <-ctx.Done(); return 0, ctx.Err() }
	got, err = m.ManagementStorage(t.Context())
	must(t, err)
	if got.Categories[0].SizeBytes != nil || got.Categories[5].SizeBytes != nil || got.Categories[2].SizeBytes == nil {
		t.Fatalf("%+v", got.Categories)
	}
}

func TestManagementServerSettings(t *testing.T) {
	read := func(l layout) management.ServerSettings {
		t.Helper()
		got, err := SiteManager{host: l, supported: func() error { return nil }}.ManagementServerSettings(t.Context())
		must(t, err)
		return got
	}
	// An export written to mounted storage.
	l, o, _ := sandbox(t)
	_, err := initFirst(l, o)
	must(t, err)
	if got := read(l); got.Recovery != "mounted" || got.InventorySchema < 1 || got.InventorySchema > inventory.PurgeSchemaVersion || got.Version != "" || got.QueueSchema != 0 || got.Arch != runtime.GOARCH {
		t.Fatalf("%+v", got)
	}
	// A downloaded export, refused until its checksum is confirmed.
	l, o, _ = sandbox(t)
	o.RecoveryDir = ""
	_, err = initFirst(l, o)
	must(t, err)
	if _, err = (SiteManager{host: l, supported: func() error { return nil }}).ManagementServerSettings(t.Context()); !errors.Is(err, ErrPending) {
		t.Fatal("read before confirmation", err)
	}
	var file bytes.Buffer
	_, err = l.recovery("export", "", &file)
	must(t, err)
	_, err = l.recovery("confirm", fmt.Sprintf("%x", sha256.Sum256(file.Bytes())), io.Discard)
	must(t, err)
	if got := read(l); got.Recovery != "confirmed" {
		t.Fatalf("%+v", got)
	}
}

func TestManagementProcessDetail(t *testing.T) {
	ctx := t.Context()
	m, d := replicaFixture(t)
	p := groupRequest("mail", 32)
	p.Args = []string{"not-for-display", "private-arg"}
	must(t, m.SetProcess(ctx, stageSource, p))
	s, _, e := m.Settings(stageSource)
	must(t, e)
	m.connect = func() (candidateEngine, error) { return workerInspectionFailure{d}, nil }
	start := time.Now()
	r, e := m.ManagementProcesses(ctx, s.ID, 1, 25, "mail")
	must(t, e)
	raw, _ := json.Marshal(r)
	if r.Total != 1 || len(r.Groups) != 1 || r.Groups[0].Running != 31 || r.Groups[0].Slots[1].State != "conflict" || r.Groups[0].Definition != "" || bytes.Contains(raw, []byte("private-arg")) || bytes.Contains(raw, []byte("abc")) {
		t.Fatal(string(raw))
	}
	t.Log("32 slots", time.Since(start), len(raw))
	m.connect = func() (candidateEngine, error) { return nil, errors.New("unavailable") }
	r, e = m.ManagementProcesses(ctx, s.ID, 1, 25, "")
	must(t, e)
	if r.Groups[0].Unknown != 32 || len(r.Groups[0].Slots) > 0 {
		t.Fatal(r)
	}
	if _, e = m.ManagementProcesses(ctx, uuid.NewString(), 1, 25, ""); !errors.Is(e, site.ErrMissing) {
		t.Fatal(e)
	}
}

func TestManagementFullSettingsRead(t *testing.T) {
	m, prod, _ := runtimeFixture(t)
	stage, err := m.Create(site.Spec{Domain: "other.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	values := make(map[string]site.Setting)
	for i := range 511 {
		values[fmt.Sprintf("K%0127d", i)] = site.Setting{Secret: true, Value: "value-private"}
	}
	values["PRODUCTION_ONLY"] = site.Setting{Value: "another-private"}
	prod.Config, err = m.ChangeSettings(prod.Domain, values)
	must(t, err)
	delete(values, "PRODUCTION_ONLY")
	values["STAGING_ONLY"] = site.Setting{Secret: true, Value: "another-private"}
	values[fmt.Sprintf("K%0127d", 1)] = site.Setting{Secret: true, Value: "different-private"}
	stage.Config, err = m.ChangeSettings(stage.Domain, values)
	must(t, err)
	var p management.DeploymentPlan
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		return compareNames(db, prod, stage, &p)
	}))
	if !slices.Equal(p.OnlyProduction, []string{"PRODUCTION_ONLY"}) || !slices.Equal(p.OnlyStage, []string{"STAGING_ONLY"}) {
		t.Fatal("expected only unique names")
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		now := time.Now()
		_, e := m.ChangeSettings(prod.Domain, map[string]site.Setting{"PRODUCTION_ONLY": {Value: "rotated-private"}})
		if e != nil {
			t.Error(e)
		}
		t.Log("concurrent writer including settings commit", time.Since(now))
	})
	close(start)
	defer wg.Wait()
	for i := range 3 {
		now := time.Now()
		got, e := m.ManagementSettings(t.Context(), prod.ID)
		must(t, e)
		if len(got.Variables) != 512 || got.SavedConfig < prod.Config || got.SavedConfig > prod.Config+1 {
			t.Fatal("inconsistent read")
		}
		got.Total = len(got.Variables)
		got.Variables = got.Variables[:100]
		b, e := json.Marshal(management.Response{Settings: &got})
		must(t, e)
		if len(b) > 64<<10 || bytes.Contains(b, []byte("-private")) {
			t.Fatal("bad settings response")
		}
		t.Log("read", i, time.Since(now), "page bytes", len(b))
	}
}
