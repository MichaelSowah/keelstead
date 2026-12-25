// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type readHost struct {
	*fake
	binding Binding
	after   string
	during  func()
	wrong   bool
	failure error
	batches int
	ciRows  []management.CIRequest
	logs    []logCall
	before  time.Time
}
type logCall struct {
	id           string
	since, until time.Time
	limit        int
}

func (f *readHost) ManagementList(_ context.Context, after string, limit int) ([]management.SiteItem, error) {
	f.after = after
	if after != "" {
		return nil, nil
	}
	rows := make([]management.SiteItem, limit)
	for i := range rows {
		rows[i].ID = uuid.NewString()
	}
	return rows, f.failure
}
func (f *readHost) ManagementEnvironment(_ context.Context, id string) (management.Environment, error) {
	if f.during != nil {
		f.during()
	}
	if f.wrong {
		id = uuid.NewString()
	}
	return management.Environment{Summary: management.Summary{ID: id}}, f.failure
}
func (f *readHost) ManagementRelease(_ context.Context, id string, n int64) (management.ReleaseDetail, error) {
	if f.during != nil {
		f.during()
	}
	if f.wrong {
		n++
	}
	return management.ReleaseDetail{EnvironmentID: f.binding.Environment, Release: management.Release{Revision: n}}, f.failure
}
func (f *readHost) ManagementSources(_ context.Context, id string) (management.ApprovedSources, error) {
	if f.during != nil {
		f.during()
	}
	return management.ApprovedSources{EnvironmentID: f.binding.Environment, Repository: "registry.example.com/team/app", Origins: []management.ApprovedOrigin{}}, f.failure
}
func (f *readHost) ManagementCandidate(_ context.Context, id string) (management.CandidateStatus, error) {
	if f.during != nil {
		f.during()
	}
	return management.CandidateStatus{EnvironmentID: f.binding.Environment}, f.failure
}
func (f *readHost) ManagementCI(_ context.Context, id string) (management.CIHistory, error) {
	if f.during != nil {
		f.during()
	}
	return management.CIHistory{EnvironmentID: f.binding.Environment, Items: f.ciRows}, f.failure
}
func (f *readHost) ManagementReleases(_ context.Context, id string, limit int) ([]management.Release, error) {
	if f.during != nil {
		f.during()
	}
	if limit != pageSize {
		return nil, errors.New("unbounded release history")
	}
	return []management.Release{{Revision: 2, Action: "deploy", Live: true}, {Revision: 1, Action: "deploy"}}, f.failure
}
func (f *readHost) ManagementRecentReleases(_ context.Context, limit int) ([]management.SiteRelease, error) {
	if f.during != nil {
		f.during()
	}
	if limit != pageSize {
		return nil, errors.New("unbounded release history")
	}
	return []management.SiteRelease{{EnvironmentID: f.binding.Environment, Domain: "one.test", Release: management.Release{Revision: 1, Action: "deploy", Live: true}}}, f.failure
}
func (f *readHost) ManagementDomains(_ context.Context, id string) ([]management.Domain, error) {
	if f.during != nil {
		f.during()
	}
	return []management.Domain{{Domain: "one.test", Status: "issued", Issuer: "local"}}, f.failure
}
func (f *readHost) ManagementDatabases(_ context.Context, id string) ([]management.Database, error) {
	if f.during != nil {
		f.during()
	}
	return []management.Database{{Name: "app", Engine: "postgresql-16", Status: "ready"}}, f.failure
}
func (f *readHost) ManagementBackups(_ context.Context, id string) (management.BackupList, error) {
	if f.during != nil {
		f.during()
	}
	return management.BackupList{}, f.failure
}
func (f *readHost) ManagementSettings(_ context.Context, id string) (management.SiteSettings, error) {
	if f.during != nil {
		f.during()
	}
	return management.SiteSettings{}, f.failure
}
func (f *readHost) ManagementStagingPage(_ context.Context, id string, page, size int) (management.Staging, error) {
	if f.during != nil {
		f.during()
	}
	return management.Staging{Environment: "production"}, f.failure
}
func (f *readHost) ManagementLogs(_ context.Context, id string, since, until time.Time, limit int) (management.LogPage, time.Time, error) {
	f.logs = append(f.logs, logCall{id, since, until, limit})
	if f.during != nil {
		f.during()
	}
	if id != f.binding.Environment {
		return management.LogPage{}, time.Time{}, site.ErrMissing
	}
	return management.LogPage{Status: "ok", Lines: []management.LogLine{{Time: "2026-12-20T10:00:00Z", Stream: "out", Text: "ready"}}}, f.before, f.failure
}
func (f *readHost) ManagementServerSettings(context.Context) (management.ServerSettings, error) {
	return management.ServerSettings{InventorySchema: 27, Recovery: "confirmed"}, f.failure
}
func (f *readHost) ManagementServer(context.Context) (management.ServerFacts, error) {
	if f.during != nil {
		f.during()
	}
	return management.ServerFacts{System: "other"}, f.failure
}
func (f *readHost) ManagementHistory(_ context.Context, rangeCode string) (management.MetricHistory, error) {
	if f.during != nil {
		f.during()
	}
	return management.MetricHistory{Range: rangeCode, Points: []*management.MetricPoint{}}, f.failure
}
func (f *readHost) ManagementServerBackups(context.Context) (management.ServerBackups, error) {
	if f.during != nil {
		f.during()
	}
	return management.ServerBackups{Items: []management.RecoveryPoint{}, Offsite: "missing", Retired: []management.RetiredSite{}}, f.failure
}
func (f *readHost) ManagementStorage(context.Context) (management.DiskUsage, error) {
	if f.during != nil {
		f.during()
	}
	return management.DiskUsage{Categories: []management.DiskCategory{}}, f.failure
}
func (f *readHost) ManagementServices(context.Context) (management.ServiceList, error) {
	if f.during != nil {
		f.during()
	}
	return management.ServiceList{Services: []management.Service{}, Runtimes: []management.RuntimeUse{}}, f.failure
}
func (f *readHost) ManagementTarget(_ context.Context, server, inventory, id, domain string) error {
	if f.binding.Server != server || f.binding.Inventory != inventory || f.binding.Environment != id || domain != "one.test" && domain != "earlier.test" {
		return site.ErrMissing
	}
	return f.failure
}
func readLab(t *testing.T) (*authLab, *readHost, management.Request) {
	l := newAuth(t)
	h := &readHost{fake: &fake{}, binding: Binding{Server: uuid.NewString(), Inventory: uuid.NewString(), Environment: uuid.NewString()}}
	l.queue.host = h
	r := req("environments")
	r.Session = l.check(l.credentials(), "login_ok").Token
	r.Origin = ""
	return l, h, r
}

func TestManagementReadSessions(t *testing.T) {
	for _, action := range []string{"environments", "environment", "releases", "recent_releases", "domains", "databases", "backups", "settings", "staging", "server", "services", "server_backups", "storage", "audit", "server_settings", "job", "activity"} {
		t.Run(action, func(t *testing.T) {
			l, _, r := readLab(t)
			r.Action = action
			if action != "environments" && action != "recent_releases" && action != "server" && action != "services" && action != "server_backups" && action != "storage" && action != "audit" && action != "server_settings" {
				r.Target = uuid.NewString()
			}
			bad := r
			bad.Session = ""
			l.check(bad, "session")
			bad = r
			bad.Origin = "https://other.test"
			l.check(bad, "origin")
			l.at = l.at.Add(idleLife)
			l.check(r, "session")
		})
	}
	l, h, r := readLab(t)
	r.Action = "environment"
	r.Target = h.binding.Environment
	l.check(r, "environment")
	h.wrong = true
	l.check(r, "not_found")
	h.wrong = false
	h.failure = errors.New("private failure")
	l.check(r, "unavailable")
	h.failure = nil
	h.during = func() { must(t, l.admin.Control(t.Context(), "operator.revoke")) }
	if l.check(r, "session").Environment != nil {
		t.Fatal("stale response")
	}
}
func TestManagementRecentReleases(t *testing.T) {
	l, h, r := readLab(t)
	r.Action = "recent_releases"
	got := l.check(r, "recent_releases").Recent
	if got == nil || len(got.Items) != 1 || got.Items[0].EnvironmentID != h.binding.Environment || !got.Items[0].Live {
		t.Fatal(got)
	}
	for _, bad := range []func(*management.Request){
		func(q *management.Request) { q.Target = h.binding.Environment },
		func(q *management.Request) { q.Cursor = strings.Repeat("x", 80) },
		func(q *management.Request) { q.View = "all" },
	} {
		q := r
		bad(&q)
		l.check(q, "invalid")
	}
	h.failure = errors.New("private failure")
	l.check(r, "unavailable")
	h.failure = nil
	h.during = func() { must(t, l.admin.Control(t.Context(), "operator.revoke")) }
	if l.check(r, "session").Recent != nil {
		t.Fatal("stale response")
	}
}
func TestManagementHistoryRead(t *testing.T) {
	l, _, r := readLab(t)
	r.Action, r.View = "server_history", "24h"
	if got := l.check(r, "server_history").History; got == nil || got.Range != "24h" {
		t.Fatal(got)
	}
	for _, bad := range []func(*management.Request){
		func(q *management.Request) { q.View = "" },
		func(q *management.Request) { q.View = "2h" },
		func(q *management.Request) { q.View = "all" },
		func(q *management.Request) { q.Target = uuid.NewString() },
		func(q *management.Request) { q.Cursor = strings.Repeat("x", 80) },
	} {
		q := r
		bad(&q)
		l.check(q, "invalid")
	}
	q := r
	q.Action = "server"
	l.check(q, "invalid")
	q = r
	q.Action = "recent_releases"
	l.check(q, "invalid")
}
func TestManagementDomains(t *testing.T) {
	l, h, r := readLab(t)
	r.Action = "domains"
	r.Target = h.binding.Environment
	got := l.check(r, "domains").Domains
	if got == nil || len(got.Items) != 1 || got.Items[0].Status != "issued" {
		t.Fatal(got)
	}
	for _, bad := range []string{"", "one.test"} {
		q := r
		q.Target = bad
		l.check(q, "invalid")
	}
	q := r
	q.Cursor = strings.Repeat("x", 80)
	l.check(q, "invalid")
	h.during = func() { must(t, l.admin.Control(t.Context(), "operator.revoke")) }
	if l.check(r, "session").Domains != nil {
		t.Fatal("stale response")
	}
}
func TestManagementReadCursor(t *testing.T) {
	l, h, r := readLab(t)
	p := l.check(r, "environments").Page
	if len(p.Items) != 25 || len(p.NextCursor) != 80 {
		t.Fatal(p)
	}
	r.Cursor = p.NextCursor
	last := l.check(r, "environments").Page
	if h.after != p.Items[24].ID || last.Items == nil || len(last.Items) != 0 || last.NextCursor != "" {
		t.Fatal(last)
	}
	r.Cursor = uuid.NewString() + r.Cursor[36:]
	l.check(r, "invalid")
	r.Cursor = ""
	r.Target = h.binding.Environment
	l.check(r, "invalid")
	r.Action = "environment"
	r.Target = "one.test"
	l.check(r, "invalid")
}

func TestManagementJobVisibilityAndCodes(t *testing.T) {
	l, h, r := readLab(t)
	q := l.queue
	r.Action = "job"
	r.Target = uuid.NewString()
	l.check(r, "not_found")
	var actor string
	must(t, l.s.db.QueryRow("SELECT id FROM operator").Scan(&actor))
	set := func(id, owner, state string, b Binding) {
		t.Helper()
		binding, err := json.Marshal(b)
		must(t, err)
		_, err = l.s.db.Exec("UPDATE requests SET actor=?,state=?,binding=?,step='secret text',result='secret text' WHERE id=?", owner, state, string(binding), id)
		must(t, err)
	}
	// Option B: the main administrator sees terminal jobs, redacted.
	cli := submit(t, q, request("backup"))
	r.Target = cli.ID
	v := l.check(r, "job").Job
	if v.Source != "terminal" || v.SiteActive || v.EnvironmentID != "" || v.Domain != "" || v.Scope != "site" || v.Operation != "backup" || v.SubmittedAt == "" {
		t.Fatalf("terminal job before binding %+v", v)
	}
	set(cli.ID, cli.Actor, Review, h.binding)
	v = l.check(r, "job").Job
	if v.Source != "terminal" || !v.SiteActive || v.EnvironmentID != h.binding.Environment || v.Domain != "one.test" || v.HoldID != cli.ID || v.ResultCode != "review_required" {
		t.Fatalf("terminal review job %+v", v)
	}
	job := submit(t, q, request("backup"))
	r.Target = job.ID
	set(job.ID, uuid.NewString(), Success, h.binding)
	if v = l.check(r, "job").Job; v.Source != "dashboard" || !v.SiteActive {
		t.Fatalf("other operator %+v", v)
	}
	for i := range 3 {
		b := h.binding
		switch i {
		case 0:
			b.Environment = uuid.NewString()
		case 1:
			b.Server = uuid.NewString()
		case 2:
			b.Inventory = uuid.NewString()
		}
		set(job.ID, actor, Success, b)
		if v = l.check(r, "job").Job; v.SiteActive || v.EnvironmentID != "" || v.Domain != "" || v.ResultCode != "completed" {
			t.Fatalf("inactive binding %d %+v", i, v)
		}
	}
	h.failure = errors.New("private failure")
	set(job.ID, actor, Success, h.binding)
	l.check(r, "unavailable")
	h.failure = nil
	set(job.ID, actor, "queued", h.binding)
	check := func(wait, result, hold string, blocks bool) {
		t.Helper()
		v := l.check(r, "job").Job
		raw, _ := json.Marshal(v)
		if v.ID != job.ID || v.EnvironmentID != h.binding.Environment || v.Revision != 3 || v.WaitCode != wait || v.ResultCode != result || v.HoldID != hold || v.BlocksLaterChanges != blocks || strings.Contains(string(raw), "secret") {
			t.Fatalf("unexpected projection %s", raw)
		}
	}
	check("review_hold", "pending", cli.ID, true)
	set(cli.ID, actor, Review, h.binding)
	check("review_hold", "pending", cli.ID, true)
	// The held job can be older than the name of its site.
	rename := func(name string) {
		t.Helper()
		_, err := l.s.db.Exec("UPDATE requests SET domain=? WHERE id=?", name, cli.ID)
		must(t, err)
	}
	rename("earlier.test")
	check("review_hold", "pending", cli.ID, true)
	rename("two.test")
	check("review_hold", "pending", "", true)
	rename("one.test")
	set(cli.ID, cli.Actor, "queued", h.binding)
	check("older_job", "pending", "", true)
	set(cli.ID, cli.Actor, "running", h.binding)
	check("backup_slot", "pending", "", true)
	// The lane a queued change waits for belongs to another change.
	_, err := l.s.db.Exec("UPDATE requests SET operation='deploy' WHERE id IN (?,?)", cli.ID, job.ID)
	must(t, err)
	check("writer", "pending", "", true)
	_, err = l.s.db.Exec("UPDATE requests SET operation='backup' WHERE id IN (?,?)", cli.ID, job.ID)
	must(t, err)
	set(cli.ID, cli.Actor, Success, h.binding)
	q.paused = true
	check("paused", "pending", "", true)
	q.paused = false
	q.reason = "secret text"
	check("dispatch_blocked", "pending", "", true)
	q.reason = ""
	check("none", "pending", "", true)
	set(job.ID, actor, "waiting", h.binding)
	q.capture = &job
	q.captureWait = "writer"
	q.mu.Lock()
	time.AfterFunc(15*time.Millisecond, q.mu.Unlock)
	check("writer", "pending", "", true)
	q.capture = nil
	set(job.ID, actor, Review, h.binding)
	check("review_hold", "review_required", job.ID, true)
	for state, result := range map[string]string{Success: "completed", Failed: "failed", Cancelled: "cancelled", "running": "pending"} {
		set(job.ID, actor, state, h.binding)
		check("none", result, "", false)
	}
	set(job.ID, actor, "secret text", h.binding)
	check("unknown", "unknown", "", true)
	_, err = l.s.db.Exec("UPDATE requests SET operation='deploy' WHERE id=?", job.ID)
	must(t, err)
	if v = l.check(r, "job").Job; v.Operation != "deploy" {
		t.Fatalf("operation %+v", v)
	}
	_, err = l.s.db.Exec("UPDATE requests SET operation='secret text',domain='' WHERE id=?", job.ID)
	must(t, err)
	if v = l.check(r, "job").Job; v.Operation != "other" || v.Scope != "server" || v.SiteActive || v.Domain != "" {
		t.Fatalf("host job %+v", v)
	}
}

func TestManagementAuditRead(t *testing.T) {
	l, _, r := readLab(t)
	ctx := t.Context()
	db := l.queue.store.db
	// Setup recorded operator.create and api.enable; the lab signed in once.
	env, job := uuid.NewString(), uuid.NewString()
	_, err := db.ExecContext(ctx, `INSERT INTO audit(at,actor,event,target,revision,request,job,outcome) VALUES
 (unixepoch()-60,(SELECT id FROM operator),'backup.transition',?,7,?,?,'succeeded'),
 (unixepoch()-50,(SELECT id FROM operator),'backup.transition','../x',-3,'not-an-id','','Done!'),
 (unixepoch()-40,'local-root','future.event','',0,'','','success'),
 (unixepoch()-30,'someone','session.login','',0,'','','success'),
 (unixepoch()-7776100,'local-root','operator.reset','',0,'','','success')`, env, job, job)
	must(t, err)
	r.Action = "audit"
	// Refusals are counted in memory and written per minute.
	_, err = db.ExecContext(ctx, "INSERT INTO denials(minute,reason,total) VALUES(unixepoch()/60,'origin',3),(unixepoch()/60-1500,'session',9)")
	must(t, err)
	got := l.check(r, "audit").Audit
	if got == nil || len(got.Items) < 5 {
		t.Fatalf("%+v", got)
	}
	events := map[string]management.AuditEvent{}
	for i, e := range got.Items {
		if i > 0 && e.Time > got.Items[i-1].Time || !management.AuditEvents[e.Event] {
			t.Fatalf("%+v", got.Items)
		}
		if _, seen := events[e.Event]; !seen {
			events[e.Event] = e
		}
		if strings.Contains(e.Actor+e.Target+e.Job, "someone") || e.Actor != "operator" && e.Actor != "server" && e.Actor != "anonymous" {
			t.Fatalf("%+v", e)
		}
	}
	if e := events["denial"]; e.Actor != "anonymous" || e.Outcome != "origin" || e.Count != 3 {
		t.Fatalf("%+v", e)
	}
	if e := events["session.login"]; e.Actor != "operator" || e.Outcome != "success" {
		t.Fatalf("%+v", e)
	}
	if e := events["api.enable"]; e.Actor != "server" {
		t.Fatalf("%+v", e)
	}
	if _, ok := events["future.event"]; ok {
		t.Fatal("unknown event returned")
	}
	if _, ok := events["operator.reset"]; ok {
		t.Fatal("event older than 90 days returned")
	}
	var good, cleaned bool
	for _, e := range got.Items {
		if e.Event == "denial" && e.Outcome == "session" {
			t.Fatal("refusals older than a day returned")
		}
		good = good || e.Event == "backup.transition" && e.Target == env && e.Job == job && e.Revision == 7 && e.Outcome == "succeeded"
		cleaned = cleaned || e.Event == "backup.transition" && e.Target == "" && e.Job == "" && e.Revision == 0 && e.Outcome == "other"
	}
	if !good || !cleaned {
		t.Fatalf("%+v", got.Items)
	}
	bad := r
	bad.Target = uuid.NewString()
	l.check(bad, "invalid")
	bad = r
	bad.View = "all"
	l.check(bad, "invalid")
}

func TestManagementServerSettingsRead(t *testing.T) {
	l, _, r := readLab(t)
	r.Action = "server_settings"
	got := l.check(r, "server_settings").ServerSettings
	if got == nil || got.Version != Version || got.QueueSchema != queueSchemaVersion || got.InventorySchema != 27 || got.Recovery != "confirmed" {
		t.Fatalf("%+v", got)
	}
	bad := r
	bad.Target = uuid.NewString()
	l.check(bad, "invalid")
	bad = r
	bad.View = "all"
	l.check(bad, "invalid")
}

// flip changes one character of a cursor to another of the same kind.
func flip(s string, i int) string {
	c := byte('1')
	if s[i] == c {
		c = '2'
	}
	return s[:i] + string(c) + s[i+1:]
}

func TestManagementLogsRead(t *testing.T) {
	l, h, r := readLab(t)
	start := l.at.UTC().Truncate(24 * time.Hour)
	r.Action, r.Target, r.View = "logs", h.binding.Environment, "today/100"
	got := l.check(r, "logs").Logs
	if got == nil || got.Status != "ok" || len(got.Lines) != 1 || got.NextCursor != "" {
		t.Fatalf("%+v", got)
	}
	if c := h.logs[0]; c.id != h.binding.Environment || !c.since.Equal(start) || !c.until.Equal(l.at.UTC()) || c.limit != 100 {
		t.Fatalf("%+v", c)
	}
	r.View = "yesterday/10000"
	l.check(r, "logs")
	if c := h.logs[1]; !c.since.Equal(start.Add(-24*time.Hour)) || !c.until.Equal(start) || c.limit != 10000 {
		t.Fatalf("%+v", c)
	}
	// Older lines remain: the cursor ends the next page before them, on the same day.
	h.before = start.Add(-90 * time.Minute)
	cursor := l.check(r, "logs").Logs.NextCursor
	if len(cursor) != management.LogCursorSize {
		t.Fatal(cursor)
	}
	h.before = time.Time{}
	next := r
	next.Cursor = cursor
	l.check(next, "logs")
	if c := h.logs[3]; !c.since.Equal(start.Add(-24*time.Hour)) || !c.until.Equal(start.Add(-90*time.Minute)) || c.limit != 10000 {
		t.Fatalf("%+v", c)
	}
	calls := len(h.logs)
	for _, bad := range []func(*management.Request){
		func(q *management.Request) { q.View = "today/10000" },
		func(q *management.Request) { q.Target = uuid.NewString() },
		func(q *management.Request) { q.Cursor = flip(q.Cursor, 12) },
		func(q *management.Request) { q.Cursor = flip(q.Cursor, 30) },
		func(q *management.Request) { q.View = "today/7" },
		func(q *management.Request) { q.View = "" },
		func(q *management.Request) { q.Target = "" },
	} {
		q := next
		bad(&q)
		l.check(q, "invalid")
	}
	// A cursor belongs to the session that received it.
	other := next
	other.Session = l.check(l.credentials(), "login_ok").Token
	l.check(other, "invalid")
	if len(h.logs) != calls {
		t.Fatal("host read after a refused request")
	}
	// One log read at a time.
	inner := r
	inner.Session = other.Session
	h.during = func() {
		h.during = nil
		l.check(inner, "busy")
	}
	l.check(r, "logs")
	h.during = nil
	unknown := inner
	unknown.Target = uuid.NewString()
	l.check(unknown, "not_found")
}

func TestDeploymentReadAuthority(t *testing.T) {
	for _, action := range []string{"candidate", "ci", "release", "sources"} {
		t.Run(action, func(t *testing.T) {
			l, h, r := readLab(t)
			r.Action = action
			r.Target = h.binding.Environment
			if action == "release" {
				l.check(r, "invalid")
				for _, n := range []int64{-1, 0, 1 << 53} {
					r.Revision = &n
					l.check(r, "invalid")
				}
				r.Revision = new(int64(3))
				h.wrong = true
				l.check(r, "not_found")
				h.wrong = false
			}
			l.check(r, action)
			bad := r
			bad.Target = uuid.NewString()
			l.check(bad, "not_found")
			bad = r
			bad.Session = ""
			l.check(bad, "session")
			bad = r
			bad.Origin = "https://other.test"
			l.check(bad, "origin")
			h.during = func() { must(t, l.admin.Control(t.Context(), "operator.revoke")) }
			res := l.check(r, "session")
			if res.Sources != nil || res.CI != nil || res.Release != nil || res.Candidate != nil {
				t.Fatal("revoked read returned data")
			}
		})
	}
}

func TestDeploymentReadLimitsAndQueueProgress(t *testing.T) {
	l, h, r := readLab(t)
	r.Action, r.Target = "ci", h.binding.Environment
	h.ciRows = make([]management.CIRequest, pageSize+1)
	l.check(r, "unavailable")
	h.ciRows = []management.CIRequest{{Digest: strings.Repeat("a", 64<<10)}}
	l.check(r, "unavailable")
	h.ciRows = nil
	id := seed(t, l, 1, "queued")[0]
	entered, release := make(chan struct{}), make(chan struct{})
	h.during = func() { close(entered); <-release }
	done := make(chan management.Response, 1)
	go func() { done <- l.handle(t.Context(), r) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("CI read did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result, err := l.s.db.ExecContext(ctx, "UPDATE requests SET step='progress' WHERE id=?", id)
	close(release)
	res := <-done
	must(t, err)
	n, err := result.RowsAffected()
	must(t, err)
	if n != 1 || res.Code != "ci" || res.CI == nil || res.CI.Items == nil {
		t.Fatal(n, res.Code)
	}
	ctx, cancelDeadline := context.WithCancel(t.Context())
	defer cancelDeadline()
	h.during = cancelDeadline
	if res = l.handle(ctx, r); res.Code != "unavailable" || res.CI != nil {
		t.Fatal("returned a cancelled read", res.Code)
	}
}

func TestDeploymentReadDeadline(t *testing.T) {
	l, h, r := readLab(t)
	r.Action, r.Target = "candidate", h.binding.Environment
	held := make(chan struct{})
	defer close(held)
	h.during = func() { <-held }
	done := make(chan management.Response, 1)
	go func() { done <- l.handle(t.Context(), r) }()
	select {
	case res := <-done:
		if res.Code != "unavailable" || res.Candidate != nil {
			t.Fatal(res.Code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reader blocked the response past its budget")
	}
}

func TestMigrationPageBounds(t *testing.T) {
	l, h, r := readLab(t)
	r.Action, r.Target = "staging", h.binding.Environment
	for _, v := range []string{"", "2/25", "1/50", "3/100"} {
		r.View = v
		l.check(r, "staging")
	}
	for _, v := range []string{"1/101", "2/1", "0/25", "-1/25", "01/25", "9999999999999/100", "1/25/25"} {
		r.View = v
		l.check(r, "invalid")
	}
}
