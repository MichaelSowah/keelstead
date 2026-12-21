// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Exercise the real admission, authentication, queue and inventory boundaries.
// The return lab substitutes a packaged-reader round trip at the stopped boundary.
func TestDashboardStageQueue(t *testing.T) {
	requireBackupLab(t)
	stagedQueue(t, func(_ SiteManager, _ string, _ []string) {})
}

func stagedQueue(t *testing.T, offline func(SiteManager, string, []string)) {
	m, prod, st := stagedStatic(t)
	ctx := t.Context()
	actionLabHelper(t)
	queue := filepath.Join(m.host.data, "queue.db")
	admin, e := agent.OpenAdmin(queue)
	must(t, e)
	password := uuid.NewString()
	must(t, admin.Password(ctx, false, []byte(password)))
	must(t, admin.Control(ctx, "api.enable"))
	must(t, admin.Close())
	const host = "dashboard.localhost:9443"
	authority := func() string { return host }
	open := func() *agent.Queue { q, e := agent.Open(queue, read(t, m.host.key()), m); must(t, e); return q }
	q := open()
	call := q.Management(authority)
	challenge := call(ctx, management.Request{Host: host, Action: "session"})
	login := call(ctx, management.Request{Host: host, Origin: "https://" + host, Action: "login", Challenge: challenge.Challenge, Proof: challenge.Proof, Password: []byte(password)})
	if login.Code != "login_ok" {
		t.Fatal(login.Code)
	}
	a := agentLab{t, filepath.Join(m.host.run, "stage.sock")}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- q.Serve(run, a.path) }()
	for range 200 {
		if _, e := os.Stat(a.path); e == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var ids []string
	var submissions []management.Request
	perform := func(op string, s site.Site, in management.Selection) {
		t.Helper()
		r := management.Request{Host: host, Origin: "https://" + host, Action: op + "_preview", Session: login.Token, Proof: login.Proof, Target: s.ID}
		r.Body, e = json.Marshal(in)
		must(t, e)
		preview := call(ctx, r)
		if preview.Deployment == nil {
			t.Fatal(op, "preview", preview.Code)
		}
		p := preview.Deployment
		r.Action = op
		r.Key = uuid.NewString()
		c := management.Confirmation{Selection: in, Plan: p.Plan, Expected: s.Revision, Domain: s.Domain, Consent: op == "stage-retire"}
		r.Body, e = json.Marshal(c)
		must(t, e)
		if p.Protected {
			v := r
			v.Action = "reauth"
			v.Target = ""
			v.Body = nil
			v.Verification = &management.Verification{Environment: s.ID, Operation: op, Plan: p.Plan}
			v.Password = []byte(password)
			if out := call(ctx, v); out.Code != "verified" {
				t.Fatal(out.Code)
			}
		}
		out := call(ctx, r)
		if out.Code != "accepted" {
			t.Fatal(op, out.Code)
		}
		id := out.Submission.JobID
		a.wait(id, agent.Success)
		ids = append(ids, id)
		submissions = append(submissions, r)
		job := call(ctx, management.Request{Host: host, Action: "job", Session: login.Token, Target: id})
		if job.Job == nil || job.Job.Operation != op || op == "stage-promote" && (job.Job.SafetyBackup == "" || job.Job.CommittedRevision != 2) {
			t.Fatal(op, job.Code, job.Job)
		}
	}
	perform("stage-promote", prod, management.Selection{})
	old := retirementUnit
	retirementUnit = func(context.Context, string, bool) error { return nil }
	t.Cleanup(func() { retirementUnit = old })
	perform("stage-retire", st, management.Selection{})
	a.call("pause", "", nil)
	cancel()
	must(t, <-done)
	must(t, q.Close())
	offline(m, login.Token, ids)
	q = open()
	defer q.Close()
	call = q.Management(authority)
	for i, r := range submissions {
		out := call(ctx, r)
		if out.Code != "replayed" || out.Submission.JobID != ids[i] {
			t.Fatal(r.Action, out.Code)
		}
	}
}
