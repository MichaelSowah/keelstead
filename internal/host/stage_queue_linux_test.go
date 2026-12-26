// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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

const stageAuthority = "dashboard.localhost:9443"

func stageSession(t *testing.T, m SiteManager) (*agent.Queue, management.Handler, string, func(string, site.Site, management.Selection) (string, management.Request)) {
	t.Helper()
	ctx := t.Context()
	actionLabHelper(t)
	queue := filepath.Join(m.host.data, "queue.db")
	admin, e := agent.OpenAdmin(queue)
	must(t, e)
	password := uuid.NewString()
	must(t, admin.Password(ctx, false, []byte(password)))
	must(t, admin.Control(ctx, "api.enable"))
	must(t, admin.Close())

	q, e := agent.Open(queue, read(t, m.host.key()), m)
	must(t, e)
	call, _ := q.Management(func() string { return stageAuthority })
	challenge := call(ctx, management.Request{Host: stageAuthority, Action: "session"})
	login := call(ctx, management.Request{Host: stageAuthority, Origin: "https://" + stageAuthority, Action: "login", Challenge: challenge.Challenge, Proof: challenge.Proof, Password: []byte(password)})
	if login.Code != "login_ok" {
		t.Fatal(login.Code)
	}
	submit := func(op string, s site.Site, in management.Selection) (string, management.Request) {
		t.Helper()
		r := management.Request{Host: stageAuthority, Origin: "https://" + stageAuthority, Action: op + "_preview", Session: login.Token, Proof: login.Proof, Target: s.ID}
		r.Body, e = json.Marshal(in)
		must(t, e)
		preview := call(ctx, r)
		if preview.Deployment == nil {
			t.Fatal(op, "preview", preview.Code)
		}
		p := preview.Deployment
		r.Action = op
		r.Key = uuid.NewString()
		if op == "env-set" {
			in.Value = nil
			in.Draft = p.Draft
		}
		c := management.Confirmation{Selection: in, Plan: p.Plan, Expected: s.Revision, Domain: s.Domain, Consent: op == "stage-retire", SchemaUnchanged: op == "stage-promote" && s.Container()}
		r.Body, e = json.Marshal(c)
		must(t, e)
		if slices.Contains(p.Requires, "password") {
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
		return id, r
	}
	return q, call, login.Token, submit
}

func stagedQueue(t *testing.T, offline func(SiteManager, string, []string)) {
	m, prod, st := stagedStatic(t)
	ctx := t.Context()
	q, call, token, submit := stageSession(t, m)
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
		id, r := submit(op, s, in)
		a.wait(id, agent.Success)
		ids = append(ids, id)
		submissions = append(submissions, r)
		job := call(ctx, management.Request{Host: stageAuthority, Action: "job", Session: token, Target: id})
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
	offline(m, token, ids)
	q, e := agent.Open(filepath.Join(m.host.data, "queue.db"), read(t, m.host.key()), m)
	must(t, e)
	defer q.Close()
	call, _ = q.Management(func() string { return stageAuthority })
	for i, r := range submissions {
		out := call(ctx, r)
		if out.Code != "replayed" || out.Submission.JobID != ids[i] {
			t.Fatal(r.Action, out.Code)
		}
	}
}

// Stop the real agent with pg_dump blocked inside the safety copy, before
// site.promote.intent exists. Recovery must agree across both databases.
func TestDashboardPromotionBackupCrash(t *testing.T) {
	requireBackupLab(t)
	if root := os.Getenv("KS_CRASH_ROOT"); root != "" {
		runCrashAgent(t, root)
		return
	}
	m, d := deploymentLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	m.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: &stageDocker{testDocker: d}}, nil }
	s, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	_, err = m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "orders"})
	must(t, err)
	must(t, m.Authorize(s.Domain, stageRepo))
	c, err := m.Launch(ctx, s.Domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	s, err = m.recorded(s.Domain)
	must(t, err)
	in := management.Selection{StageDomain: stageTarget}
	s = applyDeployment(t, m, s, "stage-prepare", in)
	facts, e := m.ManagementStaging(ctx, s.ID)
	must(t, e)
	in.Baseline = facts.BaselineID
	s = applyDeployment(t, m, s, "stage-create", in)
	st, e := m.recorded(stageTarget)
	must(t, e)
	st = applyDeployment(t, m, st, "stage-approve-repository", management.Selection{Repository: stageRepo})
	for _, image := range []string{sourceImage, nextNodeImage} {
		st = applyDeployment(t, m, st, "stage-launch", management.Selection{Digest: strings.TrimPrefix(image, stageRepo+"@")})
		st = applyDeployment(t, m, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	}
	q, _, _, submit := stageSession(t, m)
	id, _ := submit("stage-promote", s, management.Selection{})
	must(t, q.Close())

	lock := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "psql", "-XqAt", "-v", "ON_ERROR_STOP=1", "-d", s.Database.Physical())
	stdin, e := lock.StdinPipe()
	must(t, e)
	out, e := lock.StdoutPipe()
	must(t, e)
	must(t, lock.Start())
	defer func() {
		if lock.ProcessState == nil {
			stdin.Close()
			lock.Wait()
		}
	}()
	_, e = fmt.Fprintln(stdin, "CREATE TABLE delayed(n integer); BEGIN; LOCK TABLE delayed IN ACCESS EXCLUSIVE MODE; SELECT 'ready';")
	must(t, e)
	line, e := bufio.NewReader(out).ReadString('\n')
	must(t, e)
	if line != "ready\n" {
		t.Fatal(line)
	}
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDashboardPromotionBackupCrash$", "-test.v")
	child.Env = append(os.Environ(), "KS_CRASH_ROOT="+filepath.Dir(m.host.data))
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	must(t, child.Start())
	defer child.Process.Kill()
	for {
		if res, err := agent.Call(filepath.Join(m.host.run, "agent.sock"), agent.Message{Version: agent.Version, Action: "get", ID: id}); err == nil && res.Job != nil && res.Job.Finished != "" {
			t.Fatalf("job finished before dump: %s %s", res.Job.State, res.Job.Result)
		}
		rows, e := probeSQL(ctx, s, "SELECT application_name FROM pg_stat_activity WHERE datname=current_database() AND application_name LIKE 'keelstead-dump-%' AND wait_event_type='Lock'")
		must(t, e)
		if rows != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(t, child.Process.Kill())
	if child.Wait() == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal("missed kill")
	}
	must(t, stdin.Close())
	must(t, lock.Wait())
	ev, e := m.JobJournal(id)
	must(t, e)
	if ev.State != "started" || len(ev.Jobs) != 0 {
		t.Fatal(ev)
	}
	a, stop := labAgent(t, m)
	a.wait(id, agent.Review)
	stop()
	for range 2 {
		must(t, m.Reconcile(ctx))
	}
	ev, e = m.JobJournal(id)
	must(t, e)
	live, e := m.recorded(s.Domain)
	must(t, e)
	if ev.State != agent.Review || len(ev.Jobs) != 0 || live.Revision != s.Revision || live.Active.ID != s.Active.ID {
		t.Fatal(ev, live.Revision)
	}
}

// The dashboard checks the extra container's capacity in the child too.
func (*killDocker) CheckCapacity(context.Context, string, map[string]int64, int64) error {
	return nil
}
