// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

func TestDeploymentHeldApproval(t *testing.T) {
	for _, withdraw := range []string{"logout", "reset", "revoke"} {
		t.Run(withdraw, func(t *testing.T) {
			l, h, r := actionLab(t)
			calls := 0
			q := l.queue
			back := submit(t, q, request("backup"))
			r.Action = "approve-repository"
			r.Body = []byte(fmt.Sprintf(`{"repository":"ghcr.io/team/demo","typedRepository":"ghcr.io/team/demo","typedDomain":"one.test","planDigest":"%s","expectedRevision":3}`, testDigest))
			p := r
			p.Action += "_preview"
			p.Key = ""
			p.Body = []byte(`{"repository":"ghcr.io/team/demo"}`)
			l.check(p, "deployment_preview")
			v := r
			v.Action = "reauth"
			v.Target = ""
			v.Body = nil
			v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
			v.Password = []byte(testPassword)
			l.check(v, "verified")
			id := l.check(r, "accepted").Submission.JobID
			first, e := l.s.next(nil)
			must(t, e)
			if first.ID != back.ID {
				t.Fatal("backup did not precede approval")
			}
			h.execute = func(_ context.Context, j Job, _ Request, begin func() bool) Result {
				if !begin() {
					t.Fatal("no start")
				}
				switch j.Operation {
				case "backup":
					l.at = l.at.Add(5 * time.Minute)
					state(t, q, id, "queued")
					switch withdraw {
					case "logout":
						x := req("logout")
						x.Session = r.Session
						x.Proof = r.Proof
						l.check(x, "logout_ok")
					case "reset":
						must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
					case "revoke":
						must(t, l.admin.Control(t.Context(), "operator.revoke"))
					}
					return Result{Success, "ok"}
				case "approve-repository":
					calls++
					return Result{Success, "complete"}
				default:
					t.Fatal("unknown")
				}
				return Result{}
			}
			run(t, q)
			state(t, q, back.ID, Success)
			var path string
			must(t, l.s.db.QueryRow("select file from pragma_database_list where name='main'").Scan(&path))
			key := append([]byte{}, l.s.key...)
			must(t, l.s.db.Close())
			fresh, e := Open(path, key, h)
			must(t, e)
			defer fresh.Close()
			if withdraw == "logout" {
				run(t, fresh)
				state(t, fresh, id, Success)
				if calls != 1 {
					t.Fatal(calls)
				}
			} else {
				state(t, fresh, id, Cancelled)
				if calls != 0 {
					t.Fatal(calls)
				}
			}
			did, e := fresh.runOne()
			must(t, e)
			if did {
				t.Fatal("repeated")
			}
		})
	}
}
