// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

type submissionHost struct {
	*readHost
	noDomain bool
}

func (h *submissionHost) ManagementBackup(_ context.Context, id string, revision int64) (string, Binding, error) {
	b := h.binding
	b.Environment = id
	if revision != 3 {
		return "", b, ErrRevision
	}
	if h.noDomain {
		return "", b, nil
	}
	return "one.test", b, h.failure
}
func (h *submissionHost) ManagementTarget(_ context.Context, server, inventory, id, domain string) error {
	if h.binding.Server != server || h.binding.Inventory != inventory || domain != "one.test" {
		return site.ErrMissing
	}
	return nil
}
func backupLab(t *testing.T) (*authLab, *submissionHost, management.Request) {
	l, h, _ := readLab(t)
	host := &submissionHost{readHost: h}
	l.queue.host = host
	session := l.check(l.credentials(), "login_ok")
	r := req("backup")
	rev := int64(3)
	r.Session, r.Proof = session.Token, session.Proof
	r.Target, r.Key, r.Revision = h.binding.Environment, uuid.NewString(), &rev
	return l, host, r
}
func assertCount(t *testing.T, db *sql.DB, want int, query string, args ...any) {
	t.Helper()
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM "+query, args...).Scan(&n))
	if n != want {
		t.Fatalf("%s: got %d want %d", query, n, want)
	}
}
func TestBrowserBackupParallelRetry(t *testing.T) {
	l, h, r := backupLab(t)
	q := l.queue
	cli := request("backup")
	cli.ID = r.Key
	submit(t, q, cli)
	calls := 0
	h.execute = func(_ context.Context, j Job, input Request, begin func() bool) Result {
		if j.Actor != localActor {
			calls++
			if j.Environment != r.Target || input.Domain != "one.test" || j.Fingerprint == [32]byte{} {
				t.Fatal("lost binding")
			}
		}
		if !begin() {
			t.Fatal("not started")
		}
		return Result{Success, "private result"}
	}
	const n = 32
	results := make(chan management.Response, n)
	for range n {
		go func() {
			// A read gives up when the accepting one is slow to commit. The page
			// says that nobody knows, and repeats with the same key.
			v := l.handle(t.Context(), r)
			for i := 0; v.Code == "unavailable" && i < 100; i++ {
				v = l.handle(t.Context(), r)
			}
			results <- v
		}()
	}
	var id string
	accepted := 0
	for range n {
		v := <-results
		if v.Code == "accepted" {
			accepted++
		} else if v.Code != "replayed" {
			t.Fatal(v.Code)
		}
		if id != "" && v.Submission.JobID != id {
			t.Fatal("duplicate job")
		}
		id = v.Submission.JobID
	}
	if id == cli.ID || accepted != 1 {
		t.Fatal(id, accepted)
	}
	cli.ID = id
	if _, err := q.Submit(cli); err == nil {
		t.Fatal("CLI collision")
	}
	other := r
	other.Target = uuid.NewString()
	l.check(other, "conflict")
	other = r
	rev := int64(4)
	other.Revision = &rev
	l.check(other, "conflict")
	run(t, q)
	run(t, q)
	if calls != 1 {
		t.Fatal(calls)
	}
	db := l.s.db
	assertCount(t, db, 1, "api_backups")
	assertCount(t, db, 1, "audit WHERE actor=(SELECT id FROM accounts) AND event='backup.accepted' AND job=?", id)
	assertCount(t, db, 3, "audit WHERE actor=(SELECT id FROM accounts) AND event='backup.transition' AND job=?", id)
	assertCount(t, db, 0, "audit WHERE job=? AND actor='local-root'", id)
	_, err := db.Exec("DELETE FROM requests WHERE id=?", id)
	must(t, err)
	if got := l.check(r, "replayed").Submission; got.JobID != id || got.State != Success {
		t.Fatal(got)
	}
	view := req("job")
	view.Session = r.Session
	view.Target = id
	if l.check(view, "job").Job.State != Success {
		t.Fatal("pruned result")
	}
	if _, err := q.Submit(cli); err == nil {
		t.Fatal("pruned API job reclaimed")
	}
	assertCount(t, db, 1, "requests")
}
func TestBackupFailureProjectionAndCooldown(t *testing.T) {
	for name, tc := range map[string]struct {
		out  Result
		code string
	}{
		"storage":   {Result{Failed, BackupStorageFailure}, "storage"},
		"stale":     {Result{Failed, "stale target or inventory"}, "failed"},
		"private":   {Result{Failed, BackupStorageFailure + " /private/path"}, "failed"},
		"cancelled": {Result{}, "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			l, _, r := backupLab(t)
			id := l.check(r, "accepted").Submission.JobID
			if name == "cancelled" {
				_, err := l.queue.Cancel(id)
				must(t, err)
			} else {
				must(t, l.s.finish(id, tc.out))
			}
			view := req("job")
			view.Session, view.Target = r.Session, id
			if got := l.check(view, "job").Job.ResultCode; got != tc.code {
				t.Fatal(got)
			}
			if l.check(r, "replayed").Submission.JobID != id {
				t.Fatal("changed job")
			}
			r.Key = uuid.NewString()
			l.at = l.at.Add(13 * time.Second)
			if delay := l.check(r, "backup_limit").Retry; delay != 887 {
				t.Fatal(delay)
			}
			l.at = l.at.Add(887 * time.Second)
			l.check(r, "accepted")
		})
	}
}

func TestBrowserBackupRefusalsAndLimits(t *testing.T) {
	l, h, r := backupLab(t)
	for _, key := range []string{"", "host", "one.test"} {
		b := r
		b.Target = key
		l.check(b, "invalid")
		b = r
		b.Key = key
		l.check(b, "invalid")
	}
	b := r
	b.Revision = nil
	l.check(b, "invalid")
	b = r
	b.Session = ""
	l.check(b, "session")
	b = r
	b.Proof = ""
	l.check(b, "csrf")
	b = r
	b.Origin = ""
	l.check(b, "origin")
	b = r
	rev := int64(4)
	b.Revision = &rev
	l.check(b, "stale_revision")
	h.noDomain = true
	l.check(r, "unavailable")
	h.noDomain = false
	h.failure = site.ErrMissing
	l.check(r, "not_found")
	h.failure = backup.ErrSpace
	l.check(r, "insufficient_storage")
	h.failure = nil
	db := l.s.db
	assertCount(t, db, 0, "requests")
	assertCount(t, db, 0, "audit WHERE event LIKE 'backup.%'")
	_, err := db.Exec("CREATE TRIGGER fail_accept BEFORE INSERT ON audit WHEN NEW.event='backup.accepted' BEGIN SELECT RAISE(ABORT,'full'); END;")
	must(t, err)
	l.check(r, "unavailable")
	assertCount(t, db, 0, "api_backups")
	assertCount(t, db, 0, "requests")
	_, err = db.Exec("DROP TRIGGER fail_accept")
	must(t, err)
	l.check(r, "accepted")
	b = r
	b.Key = uuid.NewString()
	l.check(b, "backup_limit")
	second := b
	second.Key = uuid.NewString()
	second.Target = uuid.NewString()
	l.check(second, "accepted")
	third := second
	third.Target = uuid.NewString()
	third.Key = uuid.NewString()
	l.check(third, "backup_limit")
	h.failure = backup.ErrSpace
	l.check(r, "replayed")
	h.failure = nil
	run(t, l.queue)
	if delay := l.check(b, "backup_limit").Retry; delay != 900 {
		t.Fatal(delay)
	}
	l.at = l.at.Add(15 * time.Minute)
	l.check(b, "accepted")
	l.check(third, "backup_limit")
	assertCount(t, db, 3, "audit WHERE event='backup.accepted'")
	assertCount(t, db, 3, "requests")
}
func TestBrowserBackupRevocation(t *testing.T) {
	for _, op := range []string{"operator.revoke", "operator.reset", "api.disable", "logout", "expiry"} {
		for _, phase := range []string{"queued", "waiting", "running"} {
			t.Run(op+"/"+phase, func(t *testing.T) {
				l, h, r := backupLab(t)
				id := l.check(r, "accepted").Submission.JobID
				q := l.queue
				cli := submit(t, q, request("backup"))
				revoke := func() {
					switch op {
					case "operator.reset":
						must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
					case "logout":
						out := req("logout")
						out.Session = r.Session
						out.Proof = r.Proof
						l.check(out, "logout_ok")
					case "expiry":
						l.at = l.at.Add(idleLife)
					case "operator.revoke":
						must(t, l.admin.Revoke(t.Context(), ""))
					default:
						must(t, l.admin.Control(t.Context(), op))
					}
				}
				withdrawn := op != "logout" && op != "expiry" && phase != "running"
				if phase == "queued" {
					revoke()
				}
				h.execute = func(ctx context.Context, j Job, _ Request, start func() bool) Result {
					if j.ID == id && phase == "waiting" {
						revoke()
						if withdrawn {
							select {
							case <-ctx.Done():
							case <-time.After(time.Second):
								t.Fatal("ticket not withdrawn")
							}
						}
					}
					if !start() {
						return Result{Blocked, "no admission"}
					}
					if j.ID == id && phase == "running" {
						revoke()
					}
					return Result{Success, "ok"}
				}
				if !(withdrawn && phase == "queued") {
					run(t, q)
				}
				run(t, q)
				want := Success
				if withdrawn {
					want = Cancelled
				}
				state(t, q, id, want)
				state(t, q, cli.ID, Success)
				assertCount(t, l.s.db, 1, "audit WHERE event='backup.transition' AND outcome=? AND job=?", want, id)
			})
		}
	}
}

// Exit without sending the acceptance response or closing the queue.
func TestBrowserBackupLostResponse(t *testing.T) {
	type fixture struct {
		Binding Binding
		Key     string
	}
	if dir := os.Getenv("KS_ACCEPT_DIR"); dir != "" {
		raw, err := os.ReadFile(filepath.Join(dir, "key"))
		must(t, err)
		q, err := Open(filepath.Join(dir, "queue.db"), raw, &fake{})
		must(t, err)
		a := authLab{t: t, at: time.Now(), admin: &Admin{q.store.db}}
		a.authenticator = &authenticator{s: q.store, queue: q, hash: testHash, now: time.Now, authority: func() string { return authority }}
		must(t, a.admin.password(t.Context(), false, []byte(testPassword), testHash))
		must(t, a.admin.Control(t.Context(), "api.enable"))
		h := &submissionHost{readHost: &readHost{fake: &fake{}, binding: Binding{Server: uuid.NewString(), Inventory: uuid.NewString(), Environment: uuid.NewString()}}}
		q.host = h
		signed := a.check(a.credentials(), "login_ok")
		r := req("backup")
		rev := int64(3)
		r.Revision = &rev
		r.Session = signed.Token
		r.Proof = signed.Proof
		r.Key = uuid.NewString()
		r.Target = h.binding.Environment
		raw, err = json.Marshal(fixture{h.binding, r.Key})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, "fixture"), raw, 0600))
		a.check(r, "accepted")
		os.Exit(77)
	}
	dir := t.TempDir()
	key := vault.Generate()
	must(t, os.WriteFile(filepath.Join(dir, "key"), key, 0600))
	child := exec.Command(os.Args[0], "-test.run=^TestBrowserBackupLostResponse$")
	child.Env = append(os.Environ(), "KS_ACCEPT_DIR="+dir)
	output, err := child.CombinedOutput()
	if err == nil || child.ProcessState.ExitCode() != 77 {
		t.Fatal(err, string(output))
	}
	data, err := os.ReadFile(filepath.Join(dir, "fixture"))
	must(t, err)
	var saved fixture
	must(t, json.Unmarshal(data, &saved))
	h := &submissionHost{readHost: &readHost{fake: &fake{}, binding: saved.Binding}}
	q, err := Open(filepath.Join(dir, "queue.db"), key, h)
	must(t, err)
	defer q.Close()
	a := authLab{t: t, authenticator: &authenticator{s: q.store, queue: q, hash: testHash, now: time.Now, authority: func() string { return authority }}}
	r := req("backup")
	rev := int64(3)
	r.Revision = &rev
	r.Target = saved.Binding.Environment
	r.Key = saved.Key
	signed := a.check(a.credentials(), "login_ok")
	r.Session = signed.Token
	r.Proof = signed.Proof
	job := a.check(r, "replayed").Submission
	run(t, q)
	state(t, q, job.JobID, Success)
	if got := a.check(r, "replayed").Submission; got.JobID != job.JobID || got.State != Success {
		t.Fatal(got)
	}
	assertCount(t, q.store.db, 1, "requests")
	assertCount(t, q.store.db, 1, "audit WHERE event='backup.accepted'")
}

func TestBrowserBackupSchemaUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	db, err := queueDB(path, true)
	must(t, err)
	defer db.Close()
	_, err = db.Exec(schema + accountSchema + "PRAGMA user_version=3;UPDATE control SET paused=1;")
	must(t, err)
	_, err = db.Exec("INSERT INTO operator(singleton,id,salt,verifier,enabled) VALUES(1,'first',zeroblob(16),zeroblob(32),1); INSERT INTO sessions VALUES(zeroblob(32),1,2)")
	must(t, err)
	must(t, DisableAccess(t.Context(), path))
	assertCount(t, db, 1, "operator WHERE enabled=0 AND generation=2")
	assertCount(t, db, 0, "sessions")
	must(t, prepareQueue(db))
	assertCount(t, db, 1, "pragma_user_version WHERE user_version=8")
	assertCount(t, db, 1, "control WHERE paused=1")
	assertCount(t, db, 1, "accounts WHERE id='first' AND enabled=1")
	assertCount(t, db, 0, "active_accounts")
	assertCount(t, db, 0, "api_backups")
}

func (h *submissionHost) Bind(Request) (Binding, error) { return h.binding, nil }

func TestBrowserBackupReviewHoldsDeployment(t *testing.T) {
	l, h, r := backupLab(t)
	q := l.queue
	id := l.check(r, "accepted").Submission.JobID
	h.execute = func(_ context.Context, j Job, _ Request, begin func() bool) Result {
		if !begin() {
			t.Fatal("start")
		}
		if j.ID == id {
			return Result{Review, "inspect"}
		}
		return Result{Success, "ok"}
	}
	deploy := request("deploy")
	deploy.Mode = "local"
	deploy.Image = "registry.test/app@sha256:" + strings.Repeat("a", 64)
	later := submit(t, q, deploy)
	run(t, q)
	state(t, q, id, Review)
	did, err := q.runOne()
	must(t, err)
	if did {
		t.Fatal("dispatched before review")
	}
	status := req("job")
	status.Session = r.Session
	status.Target = id
	v := l.check(status, "job").Job
	if !v.BlocksLaterChanges || v.HoldID != id || v.WaitCode != "review_hold" {
		t.Fatal(v)
	}
	_, err = q.acknowledge(id, false)
	must(t, err)
	if l.check(status, "job").Job.BlocksLaterChanges {
		t.Fatal("hold not released")
	}
	run(t, q)
	state(t, q, later.ID, Success)
}

// A waiter can miss the cancellation notification. The SQL transition
// must still reject it under the host writer before any capture starts.
func TestBrowserBackupGenerationGate(t *testing.T) {
	l, _, r := backupLab(t)
	id := l.check(r, "accepted").Submission.JobID
	db := l.s.db
	_, err := db.Exec("UPDATE requests SET state='waiting' WHERE id=?", id)
	must(t, err)
	j, err := l.s.lookup(id)
	must(t, err)
	var path string
	must(t, db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	other, err := OpenAdmin(path)
	must(t, err)
	defer other.Close()
	must(t, other.Revoke(t.Context(), ""))
	ok, err := l.s.startJob(j)
	must(t, err)
	if ok {
		t.Fatal("stale start resurrected cancelled work")
	}
	state(t, l.queue, id, Cancelled)
	assertCount(t, db, 0, "audit WHERE job=? AND outcome='running'", id)
}
