// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// MessagesHost keeps the services and the alerts, and sends the test messages.
type MessagesHost interface {
	// ManagementMessages has everything but what the queue and the session know.
	ManagementMessages(context.Context) (management.Messages, error)
	// TryMessage sends a test, with new settings or with the saved ones. It returns
	// why the service did not take it.
	TryMessage(ctx context.Context, channel string, in *management.MessageInput, email string) string
	SaveMessageService(ctx context.Context, channel string, in management.MessageInput) error
	RemoveMessageService(ctx context.Context, channel string) error
	// ChangeAlerts saves or removes an alert, or turns an event on or off.
	ChangeAlerts(ctx context.Context, action string, in management.MessageInput) error
	SiteCheck(ctx context.Context, site string) (management.SiteCheck, error)
	SetSiteCheck(ctx context.Context, site string, minutes int) error
}

const (
	// proven is the answer of login to an action that asks for the password.
	proven = "proven"
	// testLife is how long the key of an accepted test waits for Save.
	testLife = 10 * time.Minute
	// A request answers within five seconds, and a mail server can take longer.
	// After this the page asks again.
	testWait   = 2500 * time.Millisecond
	testLimit  = 10
	testPeriod = 10 * time.Minute
)

const (
	testSending  = "sending"
	testAccepted = "accepted"
	testRefused  = "refused"
)

// messageTest is a message that one session sent to try a service. The key stays
// here until Save, so that the page need not send it a second time.
type messageTest struct {
	management.MessageTest
	in    *management.MessageInput
	until time.Time
}

func (a *authenticator) forgetTestLocked(d [32]byte) { delete(a.tested, d) }

// RunTests sends the test messages until ctx ends, one at a time.
func (q *Queue) RunTests(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case send := <-q.testing:
			send(ctx)
		}
	}
}

var messageEvents = map[string]string{
	management.EmailSave: "messages.email_saved", management.EmailRemove: "messages.email_removed",
	management.SlackConnect: "messages.slack_connected", management.SlackRemove: "messages.slack_removed",
	management.AlertSave: "alerts.save", management.AlertRemove: "alerts.remove", management.EventSave: "alerts.events",
	management.SiteCheckSave: "site.check",
}

// messages answers for the page Notifications, the alerts and the check of a site.
func (a *authenticator) messages(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	host, ok := a.queue.host.(MessagesHost)
	if !ok {
		return empty, errors.New("messages are not available")
	}
	sited := r.Action == management.SiteCheckRead || r.Action == management.SiteCheckSave
	if sited != (r.Target != "") || sited && !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || r.Revision != nil || r.View != "" ||
		(len(r.Password) != 0) != management.MessageAsksPassword(r.Action) {
		return a.deny(ctx, "invalid"), nil
	}
	if management.MessageRead(r.Action) {
		if _, _, err := a.authenticated(ctx, digest(r.Session), true); errors.Is(err, sql.ErrNoRows) {
			return a.deny(ctx, "session"), nil
		} else if err != nil {
			return empty, err
		}
		return a.messagePage(ctx, host, r)
	}
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	in, field, ok := management.ParseMessages(r.Action, r.Body)
	if !ok {
		res := a.deny(ctx, "invalid")
		res.Field = field
		return res, nil
	}
	if management.MessageAsksPassword(r.Action) {
		if res, err := a.login(ctx, r, id); err != nil || res.Code != proven {
			return res, err
		}
	} else if management.MessageAsksCode(r.Action) {
		if res, err := a.confirmCode(ctx, r); err != nil || res.Code != proven {
			return res, err
		}
	}
	// The account can have changed while the password was checked.
	actor, _, err := a.authenticated(ctx, digest(r.Session), false)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	refused := func(err error) (management.Response, error) {
		res := a.deny(ctx, planError(err))
		res.Field = site.RefusedField(err)
		return res, nil
	}
	channel := EmailChannel
	switch r.Action {
	case management.EmailTest:
		return a.tryMessage(ctx, host, r, channel, &in)
	case management.SlackTest:
		return a.tryMessage(ctx, host, r, SlackChannel, nil)
	case management.SlackConnect:
		in.Service = SlackChannel
		return a.tryMessage(ctx, host, r, SlackChannel, &in)
	case management.EmailSave:
		found := a.acceptedTest(digest(r.Session), in.Test)
		if found == nil {
			return a.deny(ctx, "message_untested"), nil
		}
		if err = host.SaveMessageService(ctx, channel, *found); err != nil {
			return refused(err)
		}
		a.mu.Lock()
		a.forgetTestLocked(digest(r.Session))
		a.mu.Unlock()
	case management.EmailRemove, management.SlackRemove:
		if r.Action == management.SlackRemove {
			channel = SlackChannel
		}
		if err = host.RemoveMessageService(ctx, channel); err != nil {
			return refused(err)
		}
	case management.SiteCheckSave:
		if err = host.SetSiteCheck(ctx, r.Target, *in.Minutes); err != nil {
			return refused(err)
		}
	default:
		if err = host.ChangeAlerts(ctx, r.Action, in); err != nil {
			return refused(err)
		}
	}
	if err = a.messagesChanged(ctx, actor, r.Action, r.Target); err != nil {
		return empty, err
	}
	return a.messagePage(ctx, host, r)
}

// messagesChanged writes down who did it. A new or removed service also ends the
// notice that the old one did not work.
func (a *authenticator) messagesChanged(ctx context.Context, actor, action, target string) error {
	switch action {
	case management.EmailSave, management.EmailRemove:
		if err := a.s.clearAlertFailures(ctx, EmailChannel); err != nil {
			return err
		}
	case management.SlackConnect, management.SlackRemove:
		if err := a.s.clearAlertFailures(ctx, SlackChannel); err != nil {
			return err
		}
	}
	_, err := a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,'accepted')", actor, messageEvents[action], target)
	return err
}

func (a *authenticator) messagePage(ctx context.Context, host MessagesHost, r management.Request) (management.Response, error) {
	if r.Target != "" {
		check, err := host.SiteCheck(ctx, r.Target)
		if errors.Is(err, site.ErrMissing) {
			return a.deny(ctx, "not_found"), nil
		}
		return management.Response{Code: management.SiteCheckRead, SiteCheck: &check}, err
	}
	page, err := host.ManagementMessages(ctx)
	if err != nil {
		return management.Response{}, err
	}
	failure, told, err := a.s.alertState(ctx)
	if err != nil {
		return management.Response{}, err
	}
	for i, rule := range page.Alerts {
		if at := told[rule.ID]; !at.IsZero() {
			page.Alerts[i].Last = at.UTC().Format(time.RFC3339)
		}
	}
	if failure != nil {
		page.Failure = &management.MessageFailure{Channel: failure.Channel, Problem: failure.Problem, Time: failure.At.UTC().Format(time.RFC3339), Service: SlackChannel}
		if failure.Channel == EmailChannel && page.Email != nil {
			page.Failure.Service = page.Email.Service
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if t := a.tested[digest(r.Session)]; t != nil && a.now().Before(t.until) {
		state := t.MessageTest
		page.Test = &state
	}
	return management.Response{Code: management.MessagesRead, Messages: &page}, nil
}

// acceptedTest returns the settings that a service took a message with.
func (a *authenticator) acceptedTest(d [32]byte, id string) *management.MessageInput {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.tested[d]
	if t == nil || t.ID != id || t.Channel != EmailChannel || t.State != testAccepted || !a.now().Before(t.until) {
		return nil
	}
	return t.in
}

// testsLeft counts one test message, or says how long the next one has to wait.
func (a *authenticator) testsLeftLocked(now time.Time) time.Duration {
	a.tests = slices.DeleteFunc(a.tests, func(t time.Time) bool { return now.Sub(t) >= testPeriod })
	if len(a.tests) >= testLimit {
		return testPeriod - now.Sub(a.tests[0])
	}
	a.tests = append(a.tests, now)
	return 0
}

// tryMessage sends a test. With settings for Slack it saves them as soon as Slack
// took the message, because the password was checked before.
func (a *authenticator) tryMessage(ctx context.Context, host MessagesHost, r management.Request, channel string, in *management.MessageInput) (management.Response, error) {
	d := digest(r.Session)
	who, ok := visiting(ctx)
	if !ok {
		return management.Response{}, errors.New("no account")
	}
	var email string
	if err := a.s.db.QueryRowContext(ctx, "SELECT email FROM accounts WHERE id=?", who.id).Scan(&email); err != nil {
		return management.Response{}, err
	}
	if in != nil {
		// The one account from before there were more has no email yet.
		email = cmp.Or(email, in.From)
	}
	a.mu.Lock()
	now := a.now()
	if wait := a.testsLeftLocked(now); wait > 0 {
		a.mu.Unlock()
		res := a.deny(ctx, "action_limit")
		res.Retry = int(wait/time.Second) + 1
		return res, nil
	}
	t := &messageTest{management.MessageTest{ID: uuid.NewString(), Channel: channel, State: testSending}, in, now.Add(testLife)}
	if a.tested == nil {
		a.tested = map[[32]byte]*messageTest{}
	}
	a.tested[d] = t
	a.mu.Unlock()
	time.AfterFunc(testLife, func() { a.endTest(d, t) })

	done := make(chan struct{})
	send := func(ctx context.Context) {
		defer close(done)
		problem := host.TryMessage(ctx, channel, in, email)
		if problem == "" && r.Action == management.SlackConnect {
			problem = a.connectSlack(context.WithValue(ctx, visitorKey{}, who), host, d, t)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		t.State, t.Problem = testAccepted, problem
		if problem != "" {
			t.State, t.in = testRefused, nil
		}
	}
	select {
	case a.queue.testing <- send:
	default:
		a.endTest(d, t)
		res := a.deny(ctx, "busy")
		res.Retry = 5
		return res, nil
	}
	select {
	case <-done:
	case <-time.After(testWait):
	}
	return a.messagePage(ctx, host, r)
}

func (a *authenticator) endTest(d [32]byte, t *messageTest) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tested[d] == t {
		a.forgetTestLocked(d)
	}
}

// connectSlack saves the webhook, unless the person signed out or lost the right
// while Slack answered.
func (a *authenticator) connectSlack(ctx context.Context, host MessagesHost, d [32]byte, t *messageTest) string {
	a.mu.Lock()
	current := a.tested[d] == t
	a.mu.Unlock()
	actor, _, err := a.authenticated(ctx, d, false)
	if err == nil && !current {
		err = sql.ErrNoRows
	}
	if err == nil {
		err = host.SaveMessageService(ctx, SlackChannel, *t.in)
	}
	if err == nil {
		err = a.messagesChanged(ctx, actor, management.SlackConnect, "")
	}
	if err != nil {
		return "not_saved"
	}
	return ""
}

// confirmCode asks for the code where two-factor login is on. Such an action
// needs no password, so a wrong code can be named.
func (a *authenticator) confirmCode(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	actor, _, err := a.authenticated(ctx, digest(r.Session), false)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	f, err := a.s.factor(ctx, a.s.db, actor)
	if err != nil {
		return empty, err
	}
	if !f.on {
		return management.Response{Code: proven}, nil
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
	// The write comes first, so that a second request sees this code as used.
	if _, err = tx.ExecContext(ctx, "UPDATE access SET enabled=enabled"); err != nil {
		return empty, err
	}
	if f, err = a.s.factor(ctx, tx, actor); err != nil {
		return empty, err
	}
	if !f.on {
		return empty, errors.New("second factor changed")
	}
	now := a.now()
	verdict, blocked, err := a.checkCode(ctx, tx, f, actor, r, true, now)
	if err != nil {
		return empty, err
	}
	switch verdict {
	case codeFresh:
		return management.Response{Code: proven}, tx.Commit()
	case codeSpent, codeAhead:
		return a.spentCode(ctx, verdict, f.step, now), nil
	}
	if err = denialAt(ctx, tx, "code_wrong", now); err != nil {
		return empty, err
	}
	return management.Response{Code: "code_wrong", Retry: int(blocked / 1000)}, tx.Commit()
}
