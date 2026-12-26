// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/management"
)

func (l *scopeLab) claim(a actionRow, want bool) {
	l.t.Helper()
	ok, e := l.s.claimData(l.t.Context(), a.Job, a.Operation)
	must(l.t, e)
	if ok != want {
		l.t.Fatalf("claim %s = %t", a.Operation, ok)
	}
}

func (l *scopeLab) ordinary() string {
	r := request("backup")
	data, e := json.Marshal(r)
	must(l.t, e)
	must(l.t, l.s.insert(l.t.Context(), l.s.db, localActor, r, l.first, data))
	return r.ID
}

func (l *scopeLab) waitClaim(id string, want bool) {
	l.t.Helper()
	ok, e := changed(l.s.db.Exec(claimWaiting, id))
	must(l.t, e)
	if ok != want {
		l.t.Fatal("ordinary waiting", ok)
	}
	if ok {
		j, e := l.s.lookup(id)
		must(l.t, e)
		j.Started = now()
		ok, e = l.s.startJob(j)
		must(l.t, e)
		if !ok {
			l.t.Fatal("ordinary job not started")
		}
	}
}

func TestQueueSixLanes(t *testing.T) {
	ctx := t.Context()
	for _, op := range strings.Split(strings.ReplaceAll(longOps, "'", ""), ",") {
		t.Run(op, func(t *testing.T) {
			l := newScopes(t)
			must(t, checkedLayout(ctx, inspect.Queries(l.s.db), currentHash))
			b := l.first
			if serverAction(op) {
				b = l.server
			}
			if op == copyUploads {
				b = l.stage
			}
			a := l.add(op, b)
			l.claim(a, true)
			must(t, checkActions(l.s))
			l.claim(a, false)
			if _, e := l.queue.Cancel(a.Job); e == nil {
				t.Fatal("cancelled after claim")
			}
			if !serverAction(op) && !l.delay("site-verify", l.first) {
				t.Fatal("long action quota missed")
			}
			if op == copyUploads && !l.delay("activate", l.stage) {
				t.Fatal("stage quota missed")
			}
			status, e := l.queue.status()
			must(t, e)
			if len(status.Background) != 1 || status.Background[0].ID != a.Job {
				t.Fatal("missing status")
			}
			if state, code := resultCodes(background); state != "running" || code != "pending" {
				t.Fatal(state, code)
			}
			assertCount(t, l.s.db, 1, "requests r WHERE "+historyPredicate("active"))
			r := l.add("rollback", l.second)
			l.wait(r, nil, "ready")
			l.waitClaim(r.Job, true)
			backup := l.ordinary()
			capture := dataPhase(op) == "capture"
			if op == management.ExportDatabase && !capture {
				t.Fatal("a long export would hold up database work on other sites")
			}
			l.waitClaim(backup, !capture)
			io := l.add("site-verify", l.second)
			l.claim(io, capture)
			l.claim(l.add("host-backup", l.server), false)
			if op == management.ExportDatabase {
				if ok, e := l.s.published(ctx, a.Job); ok || e != nil {
					t.Fatal("an export has no second part", e)
				}
			} else if capture {
				ok, e := l.s.published(ctx, a.Job)
				must(t, e)
				if !ok {
					t.Fatal("publication")
				}
				ok, e = l.s.claimTransfer(ctx, a.Job)
				must(t, e)
				if ok {
					t.Fatal("transfer while busy")
				}
				l.waitClaim(backup, true)
				must(t, l.s.finish(io.Job, Result{Success, "done"}))
				ok, e = l.s.claimTransfer(ctx, a.Job)
				must(t, e)
				if !ok || !l.s.allowSend(ctx, a.Job) {
					t.Fatal("transfer")
				}
				l.claim(l.add("site-push", l.second), false)
			}
			if strings.HasSuffix(op, "-push") && !l.s.allowSend(ctx, a.Job) {
				t.Fatal("send")
			}
			must(t, l.admin.Control(ctx, "api.disable"))
			if l.s.allowSend(ctx, a.Job) {
				t.Fatal("revoked send")
			}
			assertCount(t, l.s.db, 1, "requests WHERE id='"+a.Job+"' AND state='background'")
		})
	}
	t.Run("backup-first", func(t *testing.T) {
		l := newScopes(t)
		id := l.ordinary()
		l.waitClaim(id, true)
		l.claim(l.add("host-backup", l.server), false)
		l.claim(l.add("site-backup-offsite", l.second), false)
		l.claim(l.add("site-verify", l.first), true)
		l.waitClaim(l.add("rollback", l.second).Job, true)
	})
	t.Run("withdraw", func(t *testing.T) {
		l := newScopes(t)
		a := l.add("site-push", l.first)
		must(t, l.admin.Control(ctx, "api.disable"))
		l.claim(a, false)
		assertCount(t, l.s.db, 1, "requests WHERE state='cancelled'")
	})
}

// Guard active-job SQL sets. Exact legacy executor checks and the pinned
// CREATE INDEX are deliberately narrower than an unfinished-state filter.
func TestUnfinishedSQL(t *testing.T) {
	files, e := filepath.Glob("*.go")
	must(t, e)
	if len(files) == 0 {
		t.Fatal("missing agent sources")
	}
	set := regexp.MustCompile("(?i)state\\s+in\\s*\\([^)]*'running'[^)]*\\)")
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		b, e := os.ReadFile(path)
		must(t, e)
		src := string(b)
		if path == "store.go" {
			src = strings.Replace(src, "CREATE UNIQUE INDEX IF NOT EXISTS executor_by_kind ON requests((operation='backup')) WHERE state IN ('waiting','running');", "", 1)
		}
		for _, m := range set.FindAllString(src, -1) {
			if strings.Contains(m, "'background'") {
				continue
			}
			t.Errorf("%s: use shared state sets instead of %s", path, m)
		}
	}
	for _, v := range []string{activeStates, claimedStates, unfinishedStates} {
		if !strings.Contains(v, "'background'") {
			t.Fatal(v)
		}
	}
}

func TestConcurrentClaims(t *testing.T) {
	for _, ops := range [][]string{{"site-verify", "site-push"}, {"host-backup", "site-backup-offsite"}, {"site-backup-offsite", "backup"}} {
		t.Run(strings.Join(ops, "+"), func(t *testing.T) {
			l := newScopes(t)
			gate := make(chan struct{})
			type result struct {
				ok  bool
				err error
			}
			ch := make(chan result, 2)
			ctx := t.Context()
			for _, op := range ops {
				b := l.first
				if serverAction(op) {
					b = l.server
				}
				var id string
				if op == "backup" {
					id = l.ordinary()
				} else {
					id = l.add(op, b).Job
				}
				go func() {
					<-gate
					var r result
					if op == "backup" {
						r.ok, r.err = changed(l.s.db.Exec(claimWaiting, id))
					} else {
						r.ok, r.err = l.s.claimData(ctx, id, op)
					}
					ch <- r
				}()
			}
			close(gate)
			a, b := <-ch, <-ch
			must(t, a.err)
			must(t, b.err)
			if a.ok == b.ok {
				t.Fatal("expected one claim", ops, a, b)
			}
		})
	}
}

func TestDataRecovery(t *testing.T) {
	if root := os.Getenv("KS_LANE_CRASH"); root != "" {
		key, e := os.ReadFile(root + ".key")
		must(t, e)
		s, e := open(root, key)
		must(t, e)
		must(t, checkActions(s))
		phase, id, op := os.Getenv("KS_LANE_PHASE"), os.Getenv("KS_LANE_ID"), os.Getenv("KS_LANE_OP")
		check := func(ok bool, e error) {
			t.Helper()
			must(t, e)
			if !ok {
				t.Fatal("lost transition", phase)
			}
		}
		if phase != "queued" {
			check(s.claimData(t.Context(), id, op))
		}
		if phase == "await-transfer" || phase == "transfer" {
			check(s.published(t.Context(), id))
		}
		if phase == "transfer" {
			check(s.claimTransfer(t.Context(), id))
		}
		if phase == "finished" {
			must(t, s.finish(id, Result{Success, "done"}))
		}
		os.Exit(78)
	}
	for _, phase := range []string{"queued", "capture", "await-transfer", "transfer", "io", "finished"} {
		t.Run(phase, func(t *testing.T) {
			l := newScopes(t)
			op := "site-backup-offsite"
			if phase == "io" || phase == "finished" {
				op = "site-verify"
			}
			a := l.add(op, l.first)
			var source, name string
			var seq int
			must(t, l.s.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &source))
			raw, e := os.ReadFile(source)
			must(t, e)
			path := filepath.Join(t.TempDir(), "queue.db")
			must(t, os.WriteFile(path, raw, 0600))
			must(t, os.WriteFile(path+".key", l.s.key, 0600))
			cmd := exec.Command(os.Args[0], "-test.run=^TestDataRecovery$")
			cmd.Env = append(os.Environ(), "KS_LANE_CRASH="+path, "KS_LANE_PHASE="+phase, "KS_LANE_ID="+a.Job, "KS_LANE_OP="+op)
			out, e := cmd.CombinedOutput()
			if e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 78 {
				t.Fatalf("missed crash %v %s", e, out)
			}
			for range 2 {
				q, e := Open(path, l.s.key, &fake{})
				must(t, e)
				j, e := q.store.lookup(a.Job)
				must(t, e)
				if phase == "queued" {
					if j.State != "queued" || j.Started != "" {
						t.Fatal(j.State)
					}
				} else {
					want := Review
					if phase == "finished" {
						want = Success
					}
					if j.State != want {
						t.Fatal(j.State)
					}
					assertCount(t, q.store.db, 1, "audit WHERE outcome IN ('review','succeeded')")
					assertCount(t, q.store.db, 1, "requests WHERE payload IS NULL AND finished<>''")
				}
				must(t, q.Close())
			}
		})
	}
}

func TestBackgroundCaptureLimits(t *testing.T) {
	for _, op := range []string{"host-backup", "site-backup-offsite"} {
		t.Run(op, func(t *testing.T) {
			l := newScopes(t)
			b := l.first
			if serverAction(op) {
				b = l.server
			}
			a := l.add(op, b)
			check := func(active int) {
				tx, e := l.s.db.Begin()
				must(t, e)
				defer tx.Rollback()
				n, same, last, e := captureCounts(t.Context(), tx, b.Environment)
				must(t, e)
				if n != active || same != active || !last.Valid || last.Int64 != a.Accepted {
					t.Fatal(n, same, last)
				}
				_, other, _, e := captureCounts(t.Context(), tx, l.second.Environment)
				must(t, e)
				if (other != 0) != (serverAction(op) && active == 1) {
					t.Fatal("scope")
				}
			}
			check(1)
			l.claim(a, true)
			check(1)
			ok, e := l.s.published(t.Context(), a.Job)
			must(t, e)
			if !ok {
				t.Fatal("publication")
			}
			check(1)
			ok, e = l.s.claimTransfer(t.Context(), a.Job)
			must(t, e)
			if !ok {
				t.Fatal("transfer")
			}
			check(1)
			must(t, l.s.finish(a.Job, Result{Success, "done"}))
			check(0)
		})
	}
}

// Execute the real admission and dispatcher queries against the same
// signed fixture. No feature endpoint is needed to exercise the ordering.
func TestDataAdmission(t *testing.T) {
	for _, op := range strings.Split(strings.ReplaceAll(longOps, "'", ""), ",") {
		phases := []string{"queued", dataPhase(op)}
		if dataPhase(op) == "capture" && op != management.ExportDatabase {
			phases = append(phases, "await-transfer", "transfer")
		}
		for _, phase := range phases {
			t.Run(op+"/"+phase, func(t *testing.T) {
				l := newScopes(t)
				b := l.first
				if serverAction(op) {
					b = l.server
				}
				if op == copyUploads {
					b = l.stage
				}
				a := l.add(op, b)
				if phase != "queued" {
					l.claim(a, true)
				}
				if phase == "await-transfer" || phase == "transfer" {
					ok, e := l.s.published(t.Context(), a.Job)
					must(t, e)
					if !ok {
						t.Fatal("handoff refused")
					}
					if phase == "transfer" {
						ok, e = l.s.claimTransfer(t.Context(), a.Job)
						must(t, e)
						if !ok {
							t.Fatal("transfer refused")
						}
					}
				}
				if !l.delay("retire", l.first) {
					t.Fatal("lost retirement blocker")
				}
				for _, target := range []Binding{l.first, l.second} {
					same := target.Environment == l.first.Environment
					for _, change := range []string{"launch", "activate", "restart", "register", "stage-promote", "rollback"} {
						dest := target
						if change == "stage-promote" {
							stage := l.stage.Environment
							if !same {
								stage = uuid.NewString()
							}
							dest.Pair = &Pair{Version: 1, Production: target.Environment, Stage: stage, Baseline: uuid.NewString(), ProductionRevision: 3}
						}
						siteChange := change != "rollback" && change != "register"
						// Later work waits for a copy in the queue. It is not refused.
						after := siteChange && same && op == management.ExportDatabase
						conflict := siteChange && same && !after && (management.DatabaseAction(op) || op == "site-schedule" || op == "site-unschedule" || op == copyUploads)
						if l.delay(change, dest) != conflict {
							t.Fatalf("wrong admission for %s same=%v", change, same)
						}
						next := l.add(change, dest)
						want := "ready"
						if conflict || after || phase == "queued" && (op == "host-backup" && change != "rollback" || op == "site-backup-offsite" && same && siteChange) {
							want = a.Job
						}
						l.wait(next, nil, want)
						if phase == "capture" && op != management.ExportDatabase && siteChange && (op == "host-backup" || same) {
							l.wait(next, map[string]string{dest.Environment: "reserved.test"}, "reserved")
							l.wait(next, map[string]string{}, "ready")
						}
						if want == "ready" {
							got, e := l.s.next(blockers{})
							must(t, e)
							if got.ID != next.Job {
								t.Fatal("wrong next job", got.Operation)
							}
						}
						must(t, l.s.finish(next.Job, Result{Cancelled, "fixture"}))
					}
				}
			})
		}
	}
}

func TestIndependentLimits(t *testing.T) {
	for _, first := range []string{"site-push", "host-verify", "host-push"} {
		t.Run(first, func(t *testing.T) {
			l := newScopes(t)
			b := l.first
			if serverAction(first) {
				b = l.server
			}
			a := l.add(first, b)
			l.claim(a, true)
			if l.delay("site-verify", l.second) {
				t.Fatal("second slot missing")
			}
			if !serverAction(first) && !l.delay("site-verify", l.first) {
				t.Fatal("two jobs for one site")
			}
			second := l.add("site-verify", l.second)
			l.wait(second, nil, "executor busy")
			third := l.second
			third.Environment = uuid.NewString()
			if !l.delay("host-push", l.server) || !l.delay("site-verify", third) {
				t.Fatal("third data job accepted")
			}
			for _, dest := range []Binding{third, l.second} {
				if l.delay("restart", dest) {
					t.Fatal("ordinary limit shared with data")
				}
				row := l.add("restart", dest)
				l.wait(row, nil, "ready")
				if !l.delay("launch", dest) {
					t.Fatal("two ordinary changes on one site")
				}
			}
			if !l.delay("activate", l.first) {
				t.Fatal("third ordinary change accepted")
			}
		})
	}
	t.Run("ordinary-first", func(t *testing.T) {
		l := newScopes(t)
		l.add("launch", l.first)
		l.add("activate", l.second)
		if l.delay("site-verify", l.first) || l.delay("host-push", l.server) || !l.delay(copyUploads, l.stage) {
			t.Fatal("asymmetric limits")
		}
	})
}
