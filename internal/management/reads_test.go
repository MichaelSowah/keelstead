// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExactPublicContracts(t *testing.T) {
	const (
		id        = "11111111-1111-4111-8111-111111111111"
		job       = "22222222-2222-4222-8222-222222222222"
		requestID = "33333333-3333-4333-8333-333333333333"
		base      = "/api/v1/"
		summary   = `{"id":"` + id + `","domain":"one.test","type":"static","revision":3}`
		jobItem   = `{"id":"` + job + `","operation":"backup","scope":"site","environmentId":"` + id + `","domain":"one.test","siteActive":true,"revision":3,"source":"terminal","state":"queued","resultCode":"pending","acknowledged":false,"submittedAt":"2026-12-19T10:00:00Z","startedAt":"","finishedAt":""}`
	)
	item := JobSummary{ID: job, Operation: "backup", Scope: "site", EnvironmentID: id, Domain: "one.test", SiteActive: true, Revision: 3,
		Source: "terminal", State: "queued", ResultCode: "pending", SubmittedAt: "2026-12-19T10:00:00Z"}
	s := Summary{ID: id, Domain: "one.test", Type: "static", Revision: 3}
	for _, tc := range []struct{ method, path, action, code, want string }{
		{"GET", "session", "session", "challenge", `{"authenticated":false,"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z","twoFactor":false}`},
		{"GET", "session", "session", "authenticated", `{"authenticated":true,"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z","twoFactor":false}`},
		{"POST", "login", "login", "login_ok", `{"csrfToken":"example","expiresAt":"1970-01-01T00:01:40Z"}`},
		{"POST", "logout", "logout", "logout_ok", ""},
		{"GET", "environments", "environments", "environments", `{"items":[` + strings.TrimSuffix(summary, "}") + `,"environment":"production","state":"stopped","lastBackupAt":null,"workers":"below-target"}],"nextCursor":""}`},
		{"GET", "environments/" + id, "environment", "environment", `{"id":"` + id + `","domain":"one.test","type":"static","revision":3,"state":"local-active","schedulerState":"disabled","lastBackupAt":null,"workers":[{"group":"imports","desired":2,"running":1,"drainSeconds":30}],"recovery":{"private":true,"publicName":"orders.test","cutover":"stop_web","suspended":[{"role":"worker","group":"mail","replicas":2,"drainSeconds":30,"state":"suspended"}]}}`},
		{"GET", "environments/" + id + "/releases", "releases", "releases", `{"items":[{"revision":3,"publishedAt":"2026-12-19T10:00:00Z","action":"rollback","visibility":"public","source":"ci","live":true,"folder":"","label":""}]}`},
		{"GET", "environments/" + id + "/domains", "domains", "domains", `{"items":[{"domain":"one.test","status":"none","issuer":"","expiresAt":null}]}`},
		{"GET", "environments/" + id + "/databases", "databases", "databases", `{"items":[{"name":"app","connectionDatabase":"app","engine":"postgresql-16","main":true,"owner":"app_owner","variables":["PGHOST"],"users":[{"name":"app_owner","permission":"owner","system":true,"status":"incomplete","pendingAction":"password"}],"status":"incomplete","sizeBytes":null}]}`},
		{"GET", "environments/" + id + "/backups", "backups", "backups", `{"items":[{"id":"` + id + `","completedAt":"2026-12-19T03:30:00Z","sizeBytes":4096,"offsite":true,"check":"passed"}],"schedule":{"installed":true,"enabled":true,"inconsistent":false,"daily":"03:30","offsite":true,"destinationId":"offsite.json","active":true,"settings":{"frequency":"Daily","time":"03:30","minute":0,"weekday":"","retention":0,"enabled":true},"health":"active","healthText":""},"destinations":[{"id":"offsite.json","name":"Off-site"}],"scheduleStats":null,"scheduleUpgrade":"keelstead inventory upgrade --to=35"}`},
		{"GET", "environments/" + id + "/settings", "settings", "settings", `{"savedConfig":0,"activeConfig":0,"mount":"","processMount":"","total":0,"port":8080,"healthPath":"/up","memoryMiB":256,"liveMemoryMiB":null,"uploads":true,"spa":false,"variables":[{"name":"APP_KEY","secret":true,"value":null,"hidden":false,"pending":false}],"pending":false,"folder":{"ready":false,"active":"","base":"","files":null}}`},
		{"GET", "environments/" + id + "/staging", "staging", "staging", `{"environment":"production","copy":{"id":"` + id + `","domain":"stage.one.test","type":"php","revision":2,"clonedFrom":35,"productionChanged":false,"database":"separate","uploads":true},"production":null}`},
		{"GET", "server/history?range=6h", "server_history", "server_history", `{"range":"6h","end":"2026-12-19T12:00:00Z","stepSeconds":360,"points":[null,{"cpuPercent":23.8,"memoryPercent":42.75,"diskPercent":null,"load1":0.82}]}`},
		{"GET", "server/backups", "server_backups", "server_backups", `{"items":[{"id":"7b0c9a64-4c51-4f5e-9d4a-2f1f3a5b6c7d","completedAt":"2026-12-19T02:15:04Z","sizeBytes":4096,"offsite":false,"check":"passed"}],"schedule":{"installed":true,"enabled":true,"inconsistent":false,"daily":"","offsite":false,"active":true,"settings":{"frequency":"Weekly","time":"02:15","minute":0,"weekday":"Sunday","retention":30,"enabled":true},"health":"attention","healthText":"The last backup is late."},"offsite":"missing","retired":[{"id":"1d2e3f40-5a6b-4c7d-8e9f-0a1b2c3d4e5f","domain":"old.test","type":"static","environment":"production","retiredAt":"2026-12-18T09:00:00Z","purgePending":false}],"destinations":[],"scheduleStats":{"lastBytes":null,"freeBytes":9000,"count":3,"scheduled":1,"capacity":4096}}`},
		{"GET", "environments/" + id + "/logs?day=today&lines=100&source=cron", "logs", "logs", `{"status":"ok","lines":[{"time":"2026-12-20T10:00:00.5Z","stream":"err","text":"[redacted]"}],"nextCursor":"","truncated":true}`},
		{"GET", "environments/" + id + "/cron", "cron", "cron", `{"jobs":[],"max":20,"paused":false,"scheduler":false}`},
		{"GET", "environments/" + id + "/cron/" + id + "/runs", "cron_runs", "cron_runs", `{"runs":[]}`},
		{"GET", "environments/" + id + "/logs?day=today&lines=100", "logs", "logs", `{"status":"ok","lines":[{"time":"2026-12-20T10:00:00.5Z","stream":"err","text":"[redacted]"}],"nextCursor":"","truncated":true}`},
		{"GET", "server/settings", "server_settings", "server_settings", `{"version":"v0.3.7","inventorySchema":27,"queueSchema":4,"recovery":"confirmed","display":"Web","region":"Berlin","timeZone":"Europe/Berlin","hostname":"vps-1","system":"Ubuntu 24.04","addresses":["192.0.2.7"],"hardware":"4 CPU cores, 8 GB memory, 160 GB disk"}`},
		{"GET", "server/audit", "audit", "audit", `{"items":[{"time":"2026-12-19T14:02:00Z","event":"session.login","actor":"operator","target":"","revision":0,"job":"","outcome":"success","count":0,"person":{"id":"","name":"Ama"}}],"people":[]}`},
		{"GET", "server/storage", "storage", "storage", `{"usedBytes":8192,"totalBytes":16384,"categories":[{"name":"images","sizeBytes":4096},{"name":"other","sizeBytes":null}]}`},
		{"GET", "server/services", "services", "services", `{"services":[{"name":"caddy","version":"2.10.2","memoryBytes":4096,"state":"running"},{"name":"network","version":"","memoryBytes":null,"state":"active"}],"runtimes":[{"runtime":"php","version":"8.4","sites":2,"template":true}],"phpVersions":[{"phpVersion":"8.5","version":"8.5.10","supportUntil":"2029-12-31","imageDate":"2026-12-20","state":"installed","sites":[{"id":"` + id + `","domain":"shop.test","newerImage":true}]}],"nodeVersions":[{"nodeVersion":"26","version":"26.15.1","state":"available","sites":[]}],"pythonVersions":[{"pythonVersion":"3.14","version":"3.14.11","state":"available","sites":[]}],"databaseEngines":[{"name":"postgresql","engine":"postgresql-16","version":"16.11","available":true},{"name":"mysql","engine":"mysql-8.0","version":"","available":false,"reason":"not_installed","command":"keelstead database install mysql"}]}`},
		{"GET", "server", "server", "server", `{"hostname":"vps-1.example.net","system":"ubuntu-24.04","cpus":4,"cpuPercent":23.8,"memory":{"usedBytes":3,"totalBytes":8},"disk":null,"load1":0.82}`},
		{"GET", "releases", "recent_releases", "recent_releases", `{"items":[{"environmentId":"` + id + `","domain":"one.test","type":"static","revision":3,"publishedAt":"2026-12-19T10:00:00Z","action":"deploy","visibility":"local","source":"operator","live":true,"folder":"","label":""}]}`},
		{"GET", "jobs/" + job, "job", "job", strings.TrimSuffix(jobItem, "}") + `,"waitCode":"paused","blocksLaterChanges":true}`},
		{"GET", "jobs", "jobs", "jobs", `{"total":1,"items":[` + jobItem + `],"nextCursor":""}`},
		{"GET", "environments/" + id + "/activity", "activity", "activity", `{"total":1,"items":[` + jobItem + `],"nextCursor":""}`},
	} {
		t.Run(tc.code, func(t *testing.T) {
			for _, test := range []struct {
				code   string
				status int
			}{{tc.code, 200}, {"invalid", 400}, {"origin", 403}, {"unavailable", 503}, {"private error", 503}, {"busy", 429}, {"login", 401}, {"csrf", 403}, {"throttled", 429}, {"session", 401}, {"not_found", 404}} {
				var data string
				if tc.action == "login" {
					data = `{"password":"fixture"}`
				}
				r := httptest.NewRequest(tc.method, base+tc.path, strings.NewReader(data))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				sessionHTTP(func(q *Request) Response {
					if q.Action != tc.action || q.Action == "job" && q.Target != job || q.Action == "environment" && q.Target != id || q.Action == "releases" && q.Target != id || q.Action == "domains" && q.Target != id || q.Action == "databases" && q.Target != id || q.Action == "backups" && q.Target != id || q.Action == "settings" && q.Target != id || q.Action == "staging" && q.Target != id || q.Action == "activity" && q.Target != id || q.Action == "logs" && (q.Target != id || strings.TrimSuffix(q.View, CronLogs) != "today/100") {
						t.Fatal(q.Action)
					}
					cpu, load, memory, used := 23.8, 0.82, 42.75, int64(4096)
					res := Response{Code: test.code, ID: requestID, Token: "private", Proof: "example", Expiry: 100,
						Page: &Page{Items: []SiteItem{{Summary: s, Environment: "production", State: "stopped", Workers: "below-target"}}}, Environment: &Environment{Summary: s, State: "local-active", SchedulerState: "disabled", Workers: []Worker{{Group: "imports", Desired: 2, Running: 1, DrainSeconds: 30}},
							Recovery: &Recovery{Private: true, PublicName: "orders.test", Cutover: "stop_web", Suspended: []SuspendedGroup{{Role: "worker", Group: "mail", Replicas: 2, DrainSeconds: 30, State: "suspended"}}}},
						ServerBackups: &ServerBackups{Items: []RecoveryPoint{{ID: "7b0c9a64-4c51-4f5e-9d4a-2f1f3a5b6c7d", CompletedAt: "2026-12-19T02:15:04Z", SizeBytes: 4096, Check: "passed"}},
							Schedule: &BackupSchedule{Installed: true, Enabled: true, Active: true, Settings: ScheduleSettings{Frequency: Weekly, Time: "02:15", Weekday: "Sunday", Retention: 30, Enabled: true}, Health: ScheduleAttention, HealthText: "The last backup is late."}, Offsite: "missing", Destinations: []DestinationName{},
							ScheduleFacts: ScheduleFacts{Stats: &ScheduleStats{FreeBytes: 9000, Count: 3, Scheduled: 1, Capacity: BackupSlots}},
							Retired:       []RetiredSite{{ID: "1d2e3f40-5a6b-4c7d-8e9f-0a1b2c3d4e5f", Domain: "old.test", Type: "static", Environment: "production", RetiredAt: "2026-12-18T09:00:00Z"}}},
						Cron: &CronState{Jobs: []CronJob{}, Max: 20}, CronRuns: &CronRuns{Runs: []CronRun{}},
						Logs:           &LogPage{Status: "ok", Lines: []LogLine{{Time: "2026-12-20T10:00:00.5Z", Stream: "err", Text: "[redacted]"}}, Truncated: true},
						ServerSettings: &ServerSettings{Version: "v0.3.7", InventorySchema: 27, QueueSchema: 4, Recovery: "confirmed", Display: "Web", Region: "Berlin", TimeZone: "Europe/Berlin", Hostname: "vps-1", System: "Ubuntu 24.04", Addresses: []string{"192.0.2.7"}, Hardware: "4 CPU cores, 8 GB memory, 160 GB disk"},
						Audit:          &AuditList{Items: []AuditEvent{{Time: "2026-12-19T14:02:00Z", Event: "session.login", Actor: "operator", Outcome: "success", Person: &PersonRef{Name: "Ama"}}}, People: []PersonRef{}},
						Storage:        &DiskUsage{UsedBytes: 8192, TotalBytes: 16384, Categories: []DiskCategory{{Name: "images", SizeBytes: &used}, {Name: "other"}}},
						Services:       &ServiceList{Services: []Service{{Name: "caddy", Version: "2.10.2", MemoryBytes: &used, State: "running"}, {Name: "network", State: "active"}}, Runtimes: []RuntimeUse{{Runtime: "php", Version: "8.4", Sites: 2, Template: true}}, PHPVersions: []PHPImage{{PHP: "8.5", Version: "8.5.10", SupportUntil: "2029-12-31", ImageDate: "2026-12-20", State: "installed", Sites: []PHPSite{{ID: id, Domain: "shop.test", Newer: true}}}}, NodeVersions: []PHPImage{{Node: "26", Version: "26.15.1", State: "available", Sites: []PHPSite{}}}, PythonVersions: []PHPImage{{Python: "3.14", Version: "3.14.11", State: "available", Sites: []PHPSite{}}}, DatabaseEngines: []DatabaseEngine{{Name: "postgresql", Engine: "postgresql-16", Version: "16.11", Available: true}, {Name: "mysql", Engine: "mysql-8.0", Reason: "not_installed", Command: "keelstead database install mysql"}}},
						History:        &MetricHistory{Range: "6h", End: "2026-12-19T12:00:00Z", StepSeconds: 360, Points: []*MetricPoint{nil, {CPUPercent: &cpu, MemoryPercent: &memory, Load1: &load}}},
						Server:         &ServerFacts{Hostname: "vps-1.example.net", System: "ubuntu-24.04", CPUs: 4, CPUPercent: &cpu, Memory: &Usage{UsedBytes: 3, TotalBytes: 8}, Load1: &load},
						Staging:        &Staging{Environment: "production", Copy: &StageCopy{Summary: Summary{ID: id, Domain: "stage.one.test", Type: "php", Revision: 2}, ClonedFrom: 35, Database: "separate", Uploads: true}},
						Settings:       &SiteSettings{Port: 8080, HealthPath: "/up", MemoryMiB: 256, Uploads: true, Variables: []Variable{{Name: "APP_KEY", Secret: true}}},
						Backups:        &BackupList{Items: []RecoveryPoint{{ID: id, CompletedAt: "2026-12-19T03:30:00Z", SizeBytes: 4096, Offsite: true, Check: "passed"}}, ScheduleFacts: ScheduleFacts{Upgrade: "keelstead inventory upgrade --to=35"}, Destinations: []DestinationName{{ID: FileDestination, Name: FileDestinationName}}, Schedule: &BackupSchedule{To: FileDestination, Settings: ScheduleSettings{Frequency: Daily, Time: "03:30", Enabled: true}, Health: ScheduleActive, Installed: true, Enabled: true, Daily: "03:30", Offsite: true, Active: true}},
						Databases:      &DatabaseList{Items: []Database{{Name: "app", ConnectionDatabase: "app", Engine: "postgresql-16", Status: "incomplete", Main: true, Owner: "app_owner", Variables: []string{"PGHOST"}, Users: []DatabaseUser{{Name: "app_owner", Permission: "owner", System: true, Status: "incomplete", PendingAction: "password"}}}}},
						Domains:        &DomainList{Items: []Domain{{Domain: "one.test", Status: "none"}}},
						Recent:         &RecentReleases{Items: []SiteRelease{{EnvironmentID: id, Domain: "one.test", Type: "static", Release: Release{Revision: 3, PublishedAt: "2026-12-19T10:00:00Z", Action: "deploy", Visibility: "local", Source: "operator", Live: true}}}},
						Releases:       &ReleaseList{Items: []Release{{Revision: 3, PublishedAt: "2026-12-19T10:00:00Z", Action: "rollback", Visibility: "public", Source: "ci", Live: true}}},
						Jobs:           &JobPage{Total: 1, Items: []JobSummary{item}},
						Job:            &JobStatus{JobSummary: item, WaitCode: "paused", BlocksLaterChanges: true}}
					if test.code == "throttled" {
						res.Retry = 2
					}
					return res
				}).ServeHTTP(w, r)
				want := tc.want
				if test.status != 200 {
					code := test.code
					if test.status == 503 {
						code = "unavailable"
					}
					want = `{"code":"` + code + `","requestId":"` + requestID + `"`
					if code == "throttled" {
						want += `,"retryAfterSeconds":2`
					}
					want += "}"
				} else if tc.action == "logout" {
					test.status = 204
				}
				if w.Code != test.status || strings.TrimSuffix(w.Body.String(), "\n") != want || w.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("%s %d %s", test.code, w.Code, w.Body)
				}
			}
		})
	}
}

func TestReadQueryAndPath(t *testing.T) {
	cursor := strings.Repeat("x", 80)
	for _, path := range []string{"environments?cursor=" + cursor + "&cursor=" + cursor, "environments?limit=1", "environments?cursor=", "environments?", "environments/one.test", "environments/" + strings.Repeat("a", 36) + "/releases?all=true", "environments/" + strings.Repeat("a", 36) + "/releases/", "environments//releases", "environments/" + strings.Repeat("a", 35) + "/releases", "jobs/" + strings.Repeat("a", 36) + "/releases", "releases?", "releases?cursor=" + cursor, "environments/" + strings.Repeat("a", 36) + "/domains?all=true", "environments/" + strings.Repeat("a", 36) + "/domains/x", "environments//domains", "environments/" + strings.Repeat("a", 36) + "/databases?x", "environments//databases", "environments/" + strings.Repeat("a", 36) + "/backups?x", "environments//backups", "environments/" + strings.Repeat("a", 36) + "/settings?x", "environments//settings", "environments/" + strings.Repeat("a", 36) + "/staging?x", "environments//staging", "server?x", "server/", "server/history", "server/history?range=2h", "server/history?range=1h&range=1h", "server/history?view=1h", "server/history?range=1h&x=1", "server/history/", "server/services?x", "server/services/", "server/backups?x", "server/storage/", "server/audit?limit=5", "server/settings/x",
		"environments/" + strings.Repeat("a", 36) + "/logs", "environments/" + strings.Repeat("a", 36) + "/logs?day=today", "environments/" + strings.Repeat("a", 36) + "/logs?lines=100",
		"environments/" + strings.Repeat("a", 36) + "/logs?day=monday&lines=100", "environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=7",
		"environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=100&day=today", "environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=100&tail=5",
		"environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=100&source=worker", "environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=100/cron",
		"environments/" + strings.Repeat("a", 36) + "/cron/runs", "environments/" + strings.Repeat("a", 36) + "/cron/" + strings.Repeat("b", 36), "environments/" + strings.Repeat("a", 36) + "/cron/b/runs",
		"environments/" + strings.Repeat("a", 36) + "/logs?day=today&lines=100&cursor=short", "environments/" + strings.Repeat("a", 36) + "/logs?day=to%64ay&lines=100",
		"environments/" + strings.Repeat("a", 36) + "/logs/?day=today&lines=100", "environments//logs?day=today&lines=100", "server/" + strings.Repeat("a", 36), "releases/", "releases/" + strings.Repeat("a", 36), "jobs/" + strings.Repeat("b", 36) + "?debug=true", "%65nvironments",
		"jobs?", "jobs?view=", "jobs?view=other", "jobs?view=all&view=all", "jobs?cursor=" + cursor[1:], "jobs?cursor=" + cursor + "&cursor=" + cursor,
		"jobs?size=", "jobs?size=025", "jobs?size=101", "jobs?size=-1", "jobs?size=25&size=50", "jobs?size=%32%35", "jobs?view=all/25",
		"jobs?limit=5", "jobs?view=all&", "jobs?view=al%6C", "jobs?view=all;cursor=" + cursor, "jobs/", "jobs?cursor"} {
		r := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		sessionHTTP(func(q *Request) Response {
			if q.Action != "invalid" {
				t.Error(path)
			}
			return Response{Code: "invalid"}
		}).ServeHTTP(httptest.NewRecorder(), r)
	}
	var q Request
	parseRead(httptest.NewRequest("GET", "/api/v1/environments?cursor="+cursor, nil), &q)
	if q.Cursor != cursor || q.Action != "environments" || q.View != "" {
		t.Fatal("cursor")
	}
	for path, want := range map[string][2]string{
		"jobs?size=25": {"all/25", ""}, "jobs?view=review&size=50": {"review/50", ""},
		"jobs?cursor=" + cursor + "&size=100&view=finished": {"finished/100", cursor},
		"jobs": {"all", ""}, "jobs?view=review": {"review", ""}, "jobs?cursor=" + cursor: {"all", cursor},
		"jobs?view=finished&cursor=" + cursor: {"finished", cursor}, "jobs?cursor=" + cursor + "&view=active": {"active", cursor},
	} {
		q = Request{}
		parseRead(httptest.NewRequest("GET", "/api/v1/"+path, nil), &q)
		if q.Action != "jobs" || q.View != want[0] || q.Cursor != want[1] || q.Target != "" {
			t.Error(path, q)
		}
	}
	logCursor, id := strings.Repeat("1", 19)+"."+strings.Repeat("c", 43), "7b0c9a64-4c51-4f5e-9d4a-2f1f3a5b6c7d"
	q = Request{}
	parseRead(httptest.NewRequest("GET", "/api/v1/environments/"+id+"/logs?cursor="+logCursor+"&lines=10000&day=yesterday", nil), &q)
	if q.Action != "logs" || q.Target != id || q.View != "yesterday/10000" || q.Cursor != logCursor {
		t.Error(q)
	}
}
