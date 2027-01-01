// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

const (
	// answerTime is how long a request waits for the end of its own work. After
	// that the page asks again, because the answer has to fit into Deadline.
	answerTime = 2 * time.Second
	// restartWait is how long a restart waits for running jobs.
	restartWait = 10 * time.Minute
	// The answer reaches the browser before the service it came through goes.
	restartDelay = time.Second
	// A restart of the agent ends this program. Still here after that time, it
	// did not happen.
	restartLimit = time.Minute
)

type restartHost interface {
	// ManagementRestart returns once the service runs again. For the agent it
	// returns as soon as systemd has taken the order.
	ManagementRestart(ctx context.Context, service string) error
	ManagementRestartCheck(ctx context.Context, service string) error
}

// toolState is the one change of the firewall or restart that runs now, and how
// the last ones failed.
type toolState struct {
	mu                            sync.Mutex
	doing                         string
	firewallFailed, restartFailed string
	// delay and wait replace the times above in a test.
	delay, wait time.Duration
}

func (t *toolState) begin(what string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.doing != "" {
		return false
	}
	t.doing = what
	if what == management.FirewallRead {
		t.firewallFailed = ""
	} else {
		t.restartFailed = ""
	}
	return true
}

func (t *toolState) end(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	code := ""
	if err != nil {
		code = planError(err)
	}
	if t.doing == management.FirewallRead {
		t.firewallFailed = code
	} else {
		t.restartFailed = code
	}
	t.doing = ""
}

func (t *toolState) state() (doing, firewall, restart string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.doing, t.firewallFailed, t.restartFailed
}

// halted says that no job may start. Resting is the time before a restart of the
// agent: unlike a pause it is not saved, and new jobs are still accepted.
func (q *Queue) halted() bool { return q.stopping || q.paused || q.resting }

// runningJobs are the jobs that a stop of the agent would have to wait for.
func (q *Queue) runningJobs() ([]Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.runningLocked()
}

func (q *Queue) runningLocked() (out []Job, err error) {
	for _, j := range []*Job{q.active, q.capture} {
		if j != nil {
			out = append(out, *j)
		}
	}
	ids, err := q.store.backgroundIDs()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		j, err := q.store.lookup(id)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

// rest lets nothing start and reports whether nothing runs. What has only
// waited so far goes back into the queue. A rollback is urgent: while one
// waits, work goes on.
func (q *Queue) rest() (idle bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var urgent bool
	if err = q.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE state='queued' AND operation='rollback')").Scan(&urgent); err != nil {
		return false, err
	}
	was := q.resting
	q.resting = !urgent
	if !q.resting {
		if was {
			q.notify()
		}
		return false, nil
	}
	if q.capture != nil && q.capture.State == "waiting" {
		q.cancelCapture()
	}
	if q.active != nil && q.active.State == "waiting" {
		q.cancel()
	}
	q.releaseParked()
	running, err := q.runningLocked()
	return err == nil && len(running) == 0 && len(q.transfers) == 0, err
}

func (q *Queue) resume() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.resting = false
	q.notify()
}

// restartService checks the code where one is needed, answers, and only then
// restarts.
func (a *authenticator) restartService(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	service, ok := management.ParseRestart(r.Body)
	if !ok || !bareTool(r) || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(restartHost)
	if !ok {
		return empty, errors.New("restarts unavailable")
	}
	if doing, _, _ := a.tools.state(); doing != "" {
		return a.deny(ctx, "tool_busy"), nil
	}
	if err := host.ManagementRestartCheck(ctx, service); err != nil {
		return a.deny(ctx, planError(err)), nil
	}
	if res, err := a.checkOnlyCode(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !a.tools.begin(service) {
		return a.deny(ctx, "tool_busy"), nil
	}
	if err = record(context.WithoutCancel(ctx), a.s.db, actor, "service."+service, id); err != nil {
		a.tools.end(nil)
		return empty, err
	}
	go a.restart(host, service)
	return management.Response{Code: management.ServiceRestart}, nil
}

func (a *authenticator) restart(host restartHost, service string) {
	delay, wait := a.tools.delay, a.tools.wait
	if wait == 0 {
		delay, wait = restartDelay, restartWait
	}
	time.Sleep(delay)
	ctx, cancel := context.WithTimeout(context.Background(), wait+restartLimit)
	defer cancel()
	if service != "agent" {
		a.tools.end(host.ManagementRestart(ctx, service))
		return
	}
	defer a.queue.resume()
	for until := time.Now().Add(wait); ; time.Sleep(min(delay, 200*time.Millisecond)) {
		idle, err := a.queue.rest()
		if err == nil && idle {
			break
		}
		if err != nil || time.Now().After(until) {
			if err == nil {
				err = Refusal("restart_waited")
			}
			a.tools.end(err)
			return
		}
	}
	err := host.ManagementRestart(ctx, service)
	if err == nil {
		// systemd stops this program now.
		time.Sleep(min(wait, restartLimit))
		err = Refusal("restart_failed")
	}
	a.tools.end(err)
}

// restarting adds what the page of the services needs beside their states.
func (a *authenticator) restarting(list *management.ServiceList) error {
	doing, _, failed := a.tools.state()
	if doing != management.FirewallRead {
		list.Restarting = doing
	}
	list.RestartFailed = failed
	jobs, err := a.queue.runningJobs()
	for _, j := range jobs {
		list.Running = append(list.Running, management.RunningJob{Operation: j.Operation, Domain: j.Domain})
	}
	return err
}

// bareTool refuses fields that belong to other requests.
func bareTool(r management.Request) bool {
	return r.Target == "" && r.Key == "" && r.Cursor == "" && r.View == "" && r.Revision == nil && r.Verification == nil
}

// checkOnlyCode asks for a code while two-factor login is on, and for nothing
// otherwise. An empty answer means that the request may go on.
func (a *authenticator) checkOnlyCode(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d, now := digest(r.Session), a.now()
	actor, _, err := a.authenticated(ctx, d, false)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	f, err := a.s.factor(ctx, a.s.db, actor)
	if err != nil || !f.on {
		return empty, err
	}
	if len(r.Code) == 0 {
		return a.deny(ctx, "code_required"), nil
	}
	if !validCode(r.Code) {
		return a.deny(ctx, "invalid"), nil
	}
	if wait, err := a.factorWait(ctx, actor, f); err != nil {
		return empty, err
	} else if wait > 0 {
		res := a.deny(ctx, "code_throttled")
		res.Retry = wait
		return res, nil
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// The write takes the lock, so that one code counts once.
	if _, err = tx.ExecContext(ctx, "UPDATE second_factor SET retry=retry WHERE account=?", actor); err != nil {
		return empty, err
	}
	if f, err = a.s.factor(ctx, tx, actor); err != nil {
		return empty, err
	}
	if !f.on {
		return empty, errors.New("second factor changed")
	}
	if _, err = liveSession(ctx, tx, d, now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return empty, err
	}
	verdict, blocked, err := a.checkCode(ctx, tx, f, actor, r, true, now)
	if err != nil {
		return empty, err
	}
	switch verdict {
	case codeFresh:
		return empty, tx.Commit()
	case codeSpent, codeAhead:
		return a.spentCode(ctx, verdict, f.step, now), nil
	}
	if err = denialAt(ctx, tx, "two_factor_denied", now); err != nil {
		return empty, err
	}
	return management.Response{Code: "reauth_denied", Retry: int(blocked / 1000)}, tx.Commit()
}
