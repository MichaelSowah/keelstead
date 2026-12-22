// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
)

// Model the frozen swap check, stricter than the inspection used by
// individual commands. The caller must hold the host and agent locks.
func (l *scopeLab) swap(ctx context.Context, busy map[string]string) error {
	if len(busy) != 0 {
		return errors.New("reservations")
	}
	tx, e := l.s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r := inspect.Queries(tx)
	if e = checkedLayout(ctx, r, currentHash); e != nil {
		return e
	}
	var v, n int
	var holds []string
	if e = tx.QueryRow("PRAGMA user_version").Scan(&v); e != nil {
		return e
	}
	if e = retirementQueue(ctx, r, v, "", &n, &holds); e != nil {
		return e
	}
	var ready bool
	if e = tx.QueryRow("SELECT paused AND NOT EXISTS(SELECT 1 FROM operator WHERE enabled) AND " + settledHistory + " FROM control").Scan(&ready); e != nil {
		return e
	}
	if !ready || len(holds) != 0 {
		return errors.New("unsettled")
	}
	rows, e := tx.Query(actionJobs)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		a, e := verifiedRow(rows, l.s)
		if e != nil || a.Server != l.server.Server || a.Inventory != l.server.Inventory {
			return errAction
		}
		if _, ok := expiryDays[a.Operation]; ok && a.State == Success && !l.s.provenExpiry(a) {
			return errAction
		}
	}
	return rows.Err()
}

func TestDataSwap(t *testing.T) {
	ctx := t.Context()
	for _, scenario := range []string{"ready", "held", "switched", "ack", "missing peer", "signature", "scope", "dispatch", "enabled", "resumed", "reserved", "payload", "incomplete", "queued", "waiting", "running", "incompatible", "background", "transfer pending", "proof"} {
		t.Run(scenario, func(t *testing.T) {
			l := newScopes(t)
			exec := func(sql string, args ...any) { t.Helper(); _, e := l.s.db.Exec(sql, args...); must(t, e) }
			b := l.server
			if scenario == "scope" {
				b.Inventory = l.second.Environment
			}
			a := l.add("host-backup", b)
			switch scenario {
			case "background", "transfer pending":
				l.claim(a, true)
				if scenario == "transfer pending" {
					ok, e := l.s.published(ctx, a.Job)
					must(t, e)
					if !ok {
						t.Fatal("publish")
					}
				}
			case "held", "ack":
				must(t, l.s.finish(a.Job, Result{Review, "interrupted"}))
				if scenario == "ack" {
					_, e := l.queue.acknowledge(a.Job, false)
					must(t, e)
				}
			case "switched":
				must(t, l.s.finish(a.Job, Result{Switched, "partial"}))
			default:
				must(t, l.s.finish(a.Job, Result{Success, "done"}))
			}
			if scenario == "proof" {
				p := l.policy(l.facts(), "stage-expire-7", Success)
				exec("UPDATE requests SET result='policy recorded' WHERE id=?", p.Job)
				exec("UPDATE api_actions SET outcome='policy recorded' WHERE job=?", p.Job)
			}
			if scenario != "enabled" {
				must(t, l.admin.Control(ctx, "api.disable"))
			}
			if scenario != "resumed" {
				exec("UPDATE control SET paused=1")
			}
			var busy map[string]string
			switch scenario {
			case "reserved":
				busy = map[string]string{l.first.Environment: "one.test"}
			case "missing peer":
				exec("DELETE FROM api_actions")
			case "incomplete":
				exec("UPDATE requests SET finished=''")
			case "payload":
				exec("UPDATE requests SET payload=randomblob(32)")
			case "signature":
				exec("UPDATE requests SET binding=json_set(binding,'$.Inventory',?)", l.first.Environment)
			case "dispatch":
				exec("INSERT INTO dispatch_block VALUES(1,?,'blocked')", a.Job)
			case "queued", "waiting", "running", "incompatible":
				id := l.ordinary()
				if scenario != "queued" {
					exec("UPDATE requests SET state=? WHERE id=?", scenario, id)
				}
			}
			e := l.swap(ctx, busy)
			if (e == nil) != (scenario == "ready" || scenario == "ack") {
				t.Fatal("swap decision", e)
			}
		})
	}
}
