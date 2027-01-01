// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

// toolHost is the server behind the firewall page and the restarts.
type toolHost struct {
	*readHost
	mu       sync.Mutex
	changes  []string
	restarts []string
	refuse   error
	work     func() error
	restart  func() error
	undone   time.Time
	reads    int
}

func (h *toolHost) ManagementFirewall(context.Context) (management.FirewallState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	return management.FirewallState{Enabled: true, SSH: []int{22}}, nil
}
func (h *toolHost) ManagementFirewallCheck(context.Context, management.FirewallInput) error {
	return h.refuse
}
func (h *toolHost) did(what string) error {
	h.mu.Lock()
	h.changes = append(h.changes, what)
	work := h.work
	h.mu.Unlock()
	if work != nil {
		return work()
	}
	return nil
}
func (h *toolHost) ManagementFirewallChange(_ context.Context, in management.FirewallInput) error {
	return h.did(in.Action)
}
func (h *toolHost) ManagementFirewallSettle(_ context.Context, keep bool) error {
	return h.did(map[bool]string{true: "keep", false: "undo"}[keep])
}
func (h *toolHost) ManagementFirewallUndone() (time.Time, bool) {
	at := h.undone
	h.undone = time.Time{}
	return at, !at.IsZero()
}
func (h *toolHost) ManagementRestartCheck(context.Context, string) error { return h.refuse }
func (h *toolHost) ManagementRestart(_ context.Context, service string) error {
	h.mu.Lock()
	h.restarts = append(h.restarts, service)
	restart := h.restart
	h.mu.Unlock()
	if restart != nil {
		return restart()
	}
	return nil
}
func (h *toolHost) list() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(append(append([]string{}, h.changes...), h.restarts...), " ")
}

type toolLab struct {
	*factorLab
	host *toolHost
}

func newToolLab(t *testing.T) *toolLab {
	l := &toolLab{factorLab: newFactorLab(t), host: &toolHost{readHost: &readHost{fake: &fake{}}}}
	l.queue.host = l.host
	l.tools.delay, l.tools.wait = time.Millisecond, 200*time.Millisecond
	return l
}
func (l *toolLab) ask(token, action, body string) management.Request {
	r := l.inSession(action, token)
	r.Body = []byte(body)
	return r
}
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}
func (l *toolLab) idle() {
	l.t.Helper()
	eventually(l.t, "still busy", func() bool { doing, _, _ := l.tools.state(); return doing == "" })
}

const addRule = `{"action":"add","rule":{"name":"x","port":"81","protocol":"TCP","family":"Both","source":"","action":"Allow"}}`

func TestFirewallNeedsPasswordAndCode(t *testing.T) {
	l := newToolLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	for _, body := range []string{addRule, `{"action":"on","allowed":[]}`, `{"action":"off"}`, `{"action":"remove","id":"a"}`} {
		r := l.ask(token, management.FirewallChange, body)
		l.check(r, "invalid")
		r.Proof, r.Password = "x", []byte(testPassword)
		l.check(r, "csrf")
	}
	r := l.ask(token, management.FirewallChange, addRule)
	r.Password = []byte("wrong password")
	l.check(r, "reauth_denied")
	r.Password = []byte(testPassword)
	l.check(r, "throttled")
	l.at = l.at.Add(time.Minute)
	if res := l.check(r, management.FirewallRead); !res.Firewall.Enabled || res.Firewall.Busy || l.host.list() != "add" {
		t.Fatal(res.Firewall, l.host.list())
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='firewall.add' AND outcome='success'")
	// A refusal comes before the password is looked at, and uses nothing up.
	l.host.refuse = Refusal("firewall_exists")
	l.check(r, "firewall_exists")
	l.host.refuse = nil

	l.enroll(token)
	l.confirm(token, l.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
	r.Password = []byte(testPassword)
	l.check(r, "code_required")
	r.Code = l.code(20)
	l.check(r, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	r.Code = l.code(0)
	l.check(r, management.FirewallRead)
	l.check(r, "code_used")
	if l.host.list() != "add add" {
		t.Fatal(l.host.list())
	}
	// Keep and Undo ask for nothing more than the session.
	l.check(l.ask(token, management.FirewallSettle, `{"keep":true}`), management.FirewallRead)
	l.check(l.ask(token, management.FirewallSettle, `{"keep":false}`), management.FirewallRead)
	l.check(l.ask(token, management.FirewallSettle, `{}`), "invalid")
	l.check(l.ask("", management.FirewallSettle, `{"keep":true}`), "session")
	if l.host.list() != "add add keep undo" {
		t.Fatal(l.host.list())
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='firewall.keep'")
}

// UFW needs longer than a request has: the answer says so, a second change is
// refused, and the page sees how it ended.
func TestFirewallSlowChange(t *testing.T) {
	l := newToolLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	hold := make(chan error)
	l.host.work = func() error { return <-hold }
	r := l.ask(token, management.FirewallChange, addRule)
	r.Password = []byte(testPassword)
	ctx, cancel := context.WithTimeout(t.Context(), 1600*time.Millisecond)
	res := l.handle(ctx, r)
	cancel() // The browser is gone.
	if res.Code != management.FirewallRead || !res.Firewall.Busy || l.host.reads > 0 {
		t.Fatalf("%+v", res)
	}
	l.check(r, "tool_busy")
	l.check(l.ask(token, management.ServiceRestart, `{"service":"agent"}`), "tool_busy")
	hold <- Refusal("firewall_failed")
	l.idle()
	read := l.inSession(management.FirewallRead, token)
	read.Origin = ""
	if res = l.check(read, management.FirewallRead); res.Firewall.Busy || res.Firewall.Failed != "firewall_failed" {
		t.Fatalf("%+v", res.Firewall)
	}
	assertCount(t, l.s.db, 0, "audit WHERE event='firewall.add'")
	// What the server took back by itself is in the audit trail once.
	l.host.undone = time.Unix(l.at.Unix()-60, 0)
	l.check(read, management.FirewallRead)
	l.check(read, management.FirewallRead)
	assertCount(t, l.s.db, 1, "audit WHERE event='firewall.undo' AND actor=? AND at=?", OwnActor, l.at.Unix()-60)
}

func TestRestartService(t *testing.T) {
	l := newToolLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	for _, body := range []string{`{"service":"caddy"}`, `{"service":"docker"}`, `{}`, `{"service":"agent","stop":true}`} {
		l.check(l.ask(token, management.ServiceRestart, body), "invalid")
	}
	l.check(l.ask("", management.ServiceRestart, `{"service":"api"}`), "session")
	l.host.refuse = Refusal("service_missing")
	l.check(l.ask(token, management.ServiceRestart, `{"service":"sftp"}`), "service_missing")
	l.host.refuse = nil
	l.check(l.ask(token, management.ServiceRestart, `{"service":"api"}`), management.ServiceRestart)
	l.idle()
	services := l.inSession("services", token)
	services.Origin = ""
	l.host.restart = func() error { return Refusal("restart_failed") }
	l.check(l.ask(token, management.ServiceRestart, `{"service":"sftp"}`), management.ServiceRestart)
	l.idle()
	if s := l.check(services, "services").Services; s.Restarting != "" || s.RestartFailed != "restart_failed" {
		t.Fatalf("%+v", s)
	}
	if l.host.list() != "api sftp" {
		t.Fatal(l.host.list())
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='service.api'")

	// With two-factor login, the one confirmation is a code.
	l.host.restart = nil
	l.enroll(token)
	l.confirm(token, l.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
	r := l.ask(token, management.ServiceRestart, `{"service":"api"}`)
	l.check(r, "code_required")
	r.Code = l.code(20)
	l.check(r, "reauth_denied")
	r.Code = l.code(0)
	l.check(r, management.ServiceRestart)
	l.idle()
	l.check(r, "code_used")
	for range freeCodes + 1 {
		r.Code = l.code(20)
		l.check(r, "reauth_denied")
	}
	l.check(r, "code_throttled")
	if l.host.list() != "api sftp api" {
		t.Fatal(l.host.list())
	}
}

// A restart of the agent waits for the job that runs, lets no other one start,
// and keeps those that wait.
func TestRestartWaitsForJobs(t *testing.T) {
	l := newToolLab(t)
	token := l.check(l.credentials(), "login_ok").Token
	running, finish := make(chan string, 9), make(chan struct{})
	l.host.execute = func(_ context.Context, j Job, _ Request, begin func() bool) Result {
		if !begin() {
			return Result{Cancelled, "not started"}
		}
		running <- j.ID
		<-finish
		return Result{Success, "done"}
	}
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- l.queue.run(ctx) }()
	defer func() { stop(); <-ended }()
	started := func() string {
		t.Helper()
		select {
		case id := <-running:
			return id
		case <-time.After(20 * time.Second):
			t.Fatal("no job starts")
			return ""
		}
	}
	defer close(finish)
	first := submit(t, l.queue, request("backup"))
	if started() != first.ID {
		t.Fatal("another job")
	}
	services := l.inSession("services", token)
	services.Origin = ""
	l.tools.wait = 30 * time.Second
	restarted := make(chan struct{})
	l.host.restart = func() error { close(restarted); return Refusal("restart_failed") }
	l.check(l.ask(token, management.ServiceRestart, `{"service":"agent"}`), management.ServiceRestart)
	eventually(t, "does not rest", func() bool { l.queue.mu.Lock(); defer l.queue.mu.Unlock(); return l.queue.resting })
	if s := l.check(services, "services").Services; s.Restarting != "agent" || len(s.Running) != 1 || s.Running[0].Operation != "backup" || s.Running[0].Domain == "" {
		t.Fatalf("%+v", s)
	}
	next := request("backup")
	next.ID = uuid.NewString()
	second := submit(t, l.queue, next)
	time.Sleep(50 * time.Millisecond)
	if j, err := l.queue.store.lookup(second.ID); err != nil || j.State != "queued" || l.host.list() != "" {
		t.Fatal(j, err, l.host.list())
	}
	finish <- struct{}{}
	select {
	case <-restarted:
	case <-time.After(20 * time.Second):
		t.Fatal("no restart")
	}
	if j, err := l.queue.store.lookup(first.ID); err != nil || j.State != Success {
		t.Fatal(j, err)
	}
	// It did not happen after all, so the queue goes on.
	if started() != second.ID {
		t.Fatal("the second job is lost")
	}
	l.idle()
	// It also gives up, and then the job still runs.
	l.tools.wait = 30 * time.Millisecond
	l.check(l.ask(token, management.ServiceRestart, `{"service":"agent"}`), management.ServiceRestart)
	l.idle()
	if s := l.check(services, "services").Services; s.RestartFailed != "restart_waited" || len(s.Running) != 1 {
		t.Fatalf("%+v", s)
	}
	finish <- struct{}{}
	var paused bool
	must(t, l.s.db.QueryRow("SELECT paused FROM control").Scan(&paused))
	if paused {
		t.Fatal("the pause is saved")
	}
}

// A rollback is urgent, so it does not wait for a restart.
func TestRestLetsRollbackThrough(t *testing.T) {
	l := newToolLab(t)
	if idle, err := l.queue.rest(); err != nil || !idle || !l.queue.halted() {
		t.Fatal(idle, err)
	}
	r := request("rollback")
	submit(t, l.queue, r)
	if idle, err := l.queue.rest(); err != nil || idle || l.queue.halted() {
		t.Fatal(idle, err)
	}
}
