// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
)

// Hold pg_dump inside a real database operation until a rollback arrives.
// Use the same isolated cluster and simulated application adapters as the
// queued migration drill.
func TestBackupPreemptionLab(t *testing.T) {
	requireBackupLab(t)
	for _, kind := range []string{"manual", "nightly", "retry-cap", "queued", "same-agent", "three-timers", "unrelated", "promotion", "direct-promotion"} {
		t.Run(kind, func(t *testing.T) {
			m, p := queuedMigrationFixture(t)
			a, stop := labAgent(t, m)
			promotion := strings.HasSuffix(kind, "promotion")
			if promotion {
				setupRescue(t, m)
			} else {
				a.success(p)
			}
			stop()
			s, err := m.recorded(stageSource)
			must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-d", s.Database.Physical())
			in, err := cmd.StdinPipe()
			must(t, err)
			out, err := cmd.StdoutPipe()
			must(t, err)
			must(t, cmd.Start())
			release := func() { in.Close(); must(t, cmd.Wait()) }
			defer func() {
				if cmd.ProcessState == nil {
					release()
				}
			}()
			_, err = fmt.Fprintln(in, "CREATE TABLE delayed (n integer); BEGIN; LOCK TABLE delayed IN ACCESS EXCLUSIVE MODE; SELECT 'ready';")
			must(t, err)
			line, e := bufio.NewReader(out).ReadString('\n')
			must(t, e)
			if line != "ready\n" {
				t.Fatal(line)
			}
			previous := ""
			waitForDump := func() {
				t.Helper()
				for {
					rows, e := probeSQL(ctx, s, "SELECT application_name FROM pg_stat_activity WHERE datname=current_database() AND application_name LIKE 'keelstead-dump-%' AND wait_event_type='Lock'")
					must(t, e)
					if rows != "" && rows != previous {
						previous = rows
						return
					}
					if ctx.Err() != nil {
						t.Fatal("no dump blocked")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			if promotion {
				a, stop = labAgent(t, m)
				a.call("submit", "", &p)
				waitForDump()
				if kind == "promotion" {
					a.success(agent.Request{Operation: "rollback", Domain: rescue, ExpectedRevision: 2})
				} else {
					must(t, m.Rollback(ctx, rescue, 2))
				}
				j := a.wait(p.ID, agent.Cancelled)
				ev, e := m.JobJournal(p.ID)
				must(t, e)
				if j.Result != errPromotionCancelled.Error() || ev.State != agent.Cancelled || len(ev.Jobs) != 0 || len(ev.Backups) != 1 || ev.Backups[0].State != "cancelled" {
					t.Fatal(j, ev)
				}
				live, e := m.recorded(stageSource)
				must(t, e)
				if !live.Equal(s) {
					t.Fatal("changed production")
				}
				rows, e := probeSQL(ctx, s, "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND application_name LIKE 'keelstead-dump-%'")
				must(t, e)
				if rows != "0" {
					t.Fatal("leaked dump", rows)
				}
				stop()
				a, _ = labAgent(t, m)
				a.call("submit", "", &p)
				a.wait(p.ID, agent.Cancelled)
				return
			}

			if kind == "three-timers" {
				// Keep the first real dump blocked past the scaled writer
				// budget. The other timers are waiting only for the slot.
				timer := scaledWait(ctx)
				w := budgets(timer)
				w.timerTotal = 15 * time.Second
				timer = context.WithValue(timer, limitsKey{}, w)
				done := make(chan error, 3)
				for i := range 3 {
					go func() {
						_, err := m.ScheduledBackup(timer, s.ServerID, "host", "test")
						done <- err
					}()
					if i == 0 {
						waitForDump()
					}
				}
				ticketsAt(t, m.host.data, 3)
				time.Sleep(w.timerWriter + 60*time.Millisecond)
				release()
				for range 3 {
					must(t, <-done)
				}
				history, err := m.BackupHistory()
				must(t, err)
				seen := make(map[string]bool)
				for _, attempt := range history {
					if attempt.Kind != "scheduled" {
						continue
					}
					if attempt.State != "complete" || attempt.RetryOf != "" {
						t.Fatal(attempt)
					}
					_, err := m.VerifyBackup(attempt.Archive)
					must(t, err)
					seen[attempt.Archive] = true
				}
				if len(seen) != 3 {
					t.Fatal(history)
				}
				return
			}

			if kind == "unrelated" {
				a, _ = labAgent(t, m)
				id := uuid.NewString()
				a.call("submit", "", &agent.Request{ID: id, Operation: "backup"})
				waitForDump()
				must(t, m.Reconcile(ctx))
				journal, e := m.JobJournal(id)
				must(t, e)
				if journal.State != "started" {
					t.Fatal("reconcile closed live backup", journal)
				}
				deferred := uuid.NewString()
				a.call("submit", "", &agent.Request{ID: deferred, Operation: "deploy", Domain: stageSource, ExpectedRevision: 2, Mode: "local", Image: stageRepo + "@sha256:" + strings.Repeat("c", 64)})
				a.success(agent.Request{Operation: "deploy", Domain: stageTarget, ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("e", 64), Mode: "local"})
				began := time.Now()
				a.success(agent.Request{Operation: "rollback", Domain: stageTarget, ExpectedRevision: 2})
				elapsed := time.Since(began)
				t.Logf("rollback with unrelated pg_dump completed in %d ms", elapsed.Milliseconds())
				if elapsed > 5*time.Second {
					t.Fatal("rollback exceeded five seconds")
				}
				if j := a.call("get", id, nil).Job; j.State != "running" {
					t.Fatal("unrelated rollback stopped backup", j)
				}
				release()
				a.wait(id, agent.Success)
				a.wait(deferred, agent.Success)
				return
			}

			done := make(chan error, 1)
			id := uuid.NewString()
			queued := kind == "queued" || kind == "same-agent"
			if queued {
				a, _ = labAgent(t, m)
				a.call("submit", "", &agent.Request{ID: id, Operation: "backup"})
			} else {
				go func() {
					if kind == "manual" {
						_, e := m.Backup(ctx, "", "test")
						done <- e
						return
					}
					_, e := m.ScheduledBackup(ctx, s.ServerID, "host", "test")
					done <- e
				}()
			}
			waitForDump()
			began := time.Now()
			if kind == "nightly" || kind == "same-agent" {
				if kind == "nightly" {
					a, _ = labAgent(t, m)
				}
				a.success(agent.Request{Operation: "rollback", Domain: stageSource, ExpectedRevision: 2})
			} else {
				must(t, m.Rollback(ctx, stageSource, 2))
			}
			elapsed := time.Since(began)
			t.Logf("rollback with overlapping pg_dump completed in %d ms", elapsed.Milliseconds())
			if elapsed > 5*time.Second {
				t.Fatal("rollback exceeded five seconds")
			}
			if queued {
				a.wait(id, agent.Cancelled)
			} else if kind == "manual" {
				if err := <-done; !errors.Is(err, errYield) {
					t.Fatal(err)
				}
			} else {
				waitForDump()
				if kind == "retry-cap" {
					must(t, m.Rollback(ctx, stageSource, 3))
				}
				release()
				err = <-done
				if kind == "retry-cap" && !errors.Is(err, errYield) || kind == "nightly" && err != nil {
					t.Fatal("wrong retry result", err)
				}
			}
			attempts, e := m.BackupHistory()
			must(t, e)
			var copies []Attempt
			for _, attempt := range attempts {
				if attempt.Kind != "promotion" {
					copies = append(copies, attempt)
				}
			}
			t.Logf("standalone attempts: %+v", copies)
			if kind == "nightly" || kind == "retry-cap" {
				if len(copies) != 2 || copies[0].RetryOf != copies[1].ID || copies[1].State != "cancelled" {
					t.Fatal(copies)
				}
				if kind == "nightly" {
					if copies[0].State != "complete" {
						t.Fatal(copies)
					}
					_, e = m.VerifyBackup(copies[0].Archive)
					must(t, e)
				} else if copies[0].State != "cancelled" {
					t.Fatal(copies)
				}
			} else if len(copies) != 1 || copies[0].State != "cancelled" {
				t.Fatal(copies)
			}
			rows, e := probeSQL(ctx, s, "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND application_name LIKE 'keelstead-dump-%'")
			must(t, e)
			if rows != "0" {
				t.Fatal("dump survived rollback", rows)
			}
		})
	}
}
