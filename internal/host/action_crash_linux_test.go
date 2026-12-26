// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"golang.org/x/crypto/argon2"
)

// Interrupt after the writer committed registration, before the queue
// receives its result. Only the child process uses this backend.
type crashAfterRegister struct{ SiteManager }

func (b crashAfterRegister) Execute(ctx context.Context, j agent.Job, r agent.Request, start func() bool) agent.Result {
	out := b.SiteManager.Execute(ctx, j, r, start)
	if j.Operation == "register" && out.State == agent.Success {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}
	return out
}

// The disposable container has no systemd. Serve local fixture calls
// for account setup, sign-in and fresh authorization, refusing to replace any existing helper.
func actionLabHelper(t *testing.T) {
	t.Helper()
	const addr = "/run/keelstead-password.sock"
	l, e := net.Listen("unix", addr)
	must(t, e)
	t.Cleanup(func() { l.Close() })
	must(t, os.Chmod(addr, 0600))
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			data, e := io.ReadAll(io.LimitReader(c, 16+agent.MaxPassword))
			if e == nil && len(data) > 16 {
				_, _ = c.Write(argon2.IDKey(data[16:], data[:16], 3, 64*1024, 4, 32))
			}
			c.Close()
		}
	}()
}

func TestDashboardRegistrationCrashAndPurge(t *testing.T) {
	requireBackupLab(t)
	ctx := t.Context()
	if root := os.Getenv("KS_REGISTER_CHILD"); root != "" {
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		m := SiteManager{host: l, supported: func() error { return nil }, router: &testRoutes{}}
		q, e := agent.Open(filepath.Join(l.data, "queue.db"), read(t, l.key()), crashAfterRegister{m})
		must(t, e)
		defer q.Close()
		run, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		must(t, q.Serve(run, filepath.Join(root, "child.sock")))
		t.Fatal("missed crash point")
	}
	x, key := purgeLab(t)
	m := x.manager
	actionLabHelper(t)
	queue := filepath.Join(m.host.data, "queue.db")
	admin, e := agent.OpenAdmin(queue)
	must(t, e)
	password := []byte(uuid.NewString())
	must(t, admin.Password(ctx, false, password))
	must(t, admin.Control(ctx, "api.enable"))
	must(t, admin.Close())
	const host = "dashboard.localhost:9443"
	authority := func() string { return host }
	q, e := agent.Open(queue, read(t, m.host.key()), m)
	must(t, e)
	call, _ := q.Management(authority)
	challenge := call(ctx, management.Request{Host: host, Action: "session"})
	login := call(ctx, management.Request{Host: host, Origin: "https://" + host, Action: "login", Challenge: challenge.Challenge, Proof: challenge.Proof, Password: password})
	if login.Code != "login_ok" {
		t.Fatal(login.Code)
	}
	r := management.Request{Host: host, Origin: "https://" + host, Action: "register_preview", Session: login.Token, Proof: login.Proof, Body: []byte(`{"domain":"reuse.test","type":"proxy"}`)}
	plan := call(ctx, r)
	if plan.Registration == nil || !plan.Registration.Available {
		t.Fatal(plan.Code)
	}
	r.Action = "register"
	r.Key = uuid.NewString()
	r.Body = []byte(`{"domain":"reuse.test","type":"proxy","planDigest":"` + plan.Registration.Digest + `"}`)
	result := call(ctx, r)
	if result.Code != "accepted" {
		t.Fatal(result.Code)
	}
	id := result.Submission.JobID
	must(t, q.Close())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDashboardRegistrationCrashAndPurge$")
	cmd.Env = append(os.Environ(), "KS_REGISTER_CHILD="+filepath.Dir(m.host.data))
	data, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("%s %v", data, e)
	}
	old, e := m.recorded("reuse.test")
	must(t, e)
	q, e = agent.Open(queue, read(t, m.host.key()), m)
	must(t, e)
	call, _ = q.Management(authority)
	replay := func() {
		v := call(ctx, r)
		if v.Code != "replayed" || v.Submission.JobID != id || v.Submission.State != agent.Success {
			t.Fatal(v.Code, v.Submission)
		}
	}
	replay()
	must(t, m.Delete(ctx, old.Domain, Confirmation(old)))
	rep, e := m.Create(old.Spec)
	must(t, e)
	receipt, _, _ := openBackup(t, m, key, "")
	preview, e := m.host.previewPurge(ctx, old.ID, x.readers)
	must(t, e)
	check, e := x.check(ctx, old.ID, receipt.ID)
	must(t, e)
	if check.Preview.Replacement != rep.ID || !slices.Contains(preview.History, "queue jobs=1") {
		t.Fatal(preview)
	}
	_, e = x.confirm(ctx, old.ID, check.Token, approvePurge)
	must(t, e)
	replay()
	detail := call(ctx, management.Request{Host: host, Session: login.Token, Action: "job", Target: id})
	if detail.Job == nil || detail.Job.SiteActive || detail.Job.Domain != "" || detail.Job.EnvironmentID != "" {
		t.Fatal(detail.Code, detail.Job)
	}
	current, e := m.recorded(rep.Domain)
	must(t, e)
	if current.ID != rep.ID || current.Revision != 0 {
		t.Fatal(current.ID)
	}
	must(t, q.Close())
}
