// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/vault"
)

// outlived has a command that goes on when the agent stops.
type outlived struct {
	fake
	job   string
	ends  chan struct{}
	waits chan struct{}
}

func (o *outlived) StillRuns(j Job) bool { return j.ID == o.job }
func (o *outlived) WaitLate(ctx context.Context, j Job) (Result, bool) {
	o.waits <- struct{}{}
	select {
	case <-ctx.Done():
		return Result{}, false
	case <-o.ends:
		return Result{Failed, "command_failed"}, true
	}
}

// A new agent serves at once and keeps the job in its place until the command
// has ended. If it stops first, the next one waits again.
func TestCommandOutlivesAgent(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "queue.db"), vault.Generate()
	host := &outlived{ends: make(chan struct{}), waits: make(chan struct{}, 1), fake: fake{recovered: Result{Review, "other"}}}
	q, err := Open(path, key, host)
	must(t, err)
	late, other := submit(t, q, request("migrate")).ID, submit(t, q, request("backup")).ID
	_, err = q.store.db.Exec("UPDATE requests SET state='running',step='migrate',started='x' WHERE id=?", late)
	must(t, err)
	_, err = q.store.db.Exec("UPDATE requests SET state='running',step='backup',started='x' WHERE id=?", other)
	must(t, err)
	must(t, q.Close())
	host.job = late
	for _, ends := range []bool{false, true} {
		q, err = Open(path, key, host)
		must(t, err)
		state(t, q, late, "running")
		state(t, q, other, Review)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- q.run(ctx) }()
		<-host.waits
		if ends {
			host.ends <- struct{}{}
			for limit := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if j, e := q.lookup(late); e == nil && j.Finished != "" {
					break
				}
				if time.Now().After(limit) {
					t.Fatal("not finished")
				}
			}
			state(t, q, late, Failed)
		}
		cancel()
		must(t, <-done)
		if !ends {
			state(t, q, late, "running")
		}
		must(t, q.Close())
	}
}

func (l *authLab) confirm(r management.Request, target, op, plan string) management.Request {
	l.t.Helper()
	v := r
	v.Action, v.Target, v.Body = "reauth", "", nil
	v.Verification = &management.Verification{Environment: target, Operation: op, Plan: plan}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	return r
}

// The largest set passes the queue. The password counts for this set only, and
// the audit list names no command.
func TestSaveCommandsAdmission(t *testing.T) {
	l, _, r := actionLab(t)
	text := "php " + strings.Repeat("a", 4000)
	lines := make([]map[string]any, 10)
	for i := range lines {
		lines[i] = map[string]any{"text": text, "limit": 30}
	}
	body := func(first string, more map[string]any) []byte {
		lines[0]["text"] = first
		out := map[string]any{"commandSet": map[string]any{"migration": map[string]any{"text": text, "limit": 60}, "commands": lines}}
		for k, v := range more {
			out[k] = v
		}
		raw, _ := json.Marshal(out)
		return raw
	}
	preview := r
	preview.Action, preview.Key, preview.Body = "commands-save_preview", "", body("php first", nil)
	l.check(preview, "deployment_preview")
	r.Action, r.Body = "commands-save", body("php first", map[string]any{"expectedRevision": 3, "planDigest": testDigest})
	l.check(r, "reauth_required")
	l.confirm(r, r.Target, "commands-save", testDigest)
	job := l.check(r, "accepted").Submission.JobID
	j, e := l.queue.store.lookup(job)
	must(t, e)
	sealed, e := l.queue.store.decodeRequest(&j)
	must(t, e)
	if len(sealed.Selection.CommandSet.Commands) != 10 || sealed.Selection.CommandSet.Commands[0].Text != "php first" {
		t.Fatal("another set")
	}
	// The same key cannot bring another command.
	other := r
	other.Body = body("php other", map[string]any{"expectedRevision": 3, "planDigest": testDigest})
	l.check(other, "conflict")
	events, e := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 25)
	must(t, e)
	raw, _ := json.Marshal(events)
	if !bytes.Contains(raw, []byte("commands-save.accepted")) || bytes.Contains(raw, []byte("php")) {
		t.Fatal(string(raw))
	}
}

func TestSetupWithCommandsAdmission(t *testing.T) {
	l, _, r := actionLab(t)
	form := setupReview(r, "shop.test")
	form.Body = bytes.Replace(form.Body, []byte(`"migrate":true`), []byte(`"migrate":false,"commandSet":{"migration":null,"commands":[{"text":"php glueful cache:clear","limit":5}]}`), 1)
	p := l.check(form, "deployment_preview").Deployment
	submit := setupSubmit(r, p)
	l.check(submit, "reauth_required")
	l.confirm(submit, p.Environment, "setup", p.Plan)
	job := l.check(submit, "accepted").Submission.JobID
	j, e := l.queue.store.lookup(job)
	must(t, e)
	sealed, e := l.queue.store.decodeRequest(&j)
	must(t, e)
	if set := sealed.Selection.Setup.Commands; set == nil || set.Commands[0].Text != "php glueful cache:clear" || uuid.Validate(p.Environment) != nil {
		t.Fatal(set)
	}
}
