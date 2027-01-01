// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

// messageHost remembers what it was told to do. problem is the answer of the
// service, and held keeps it waiting.
type messageHost struct {
	*teamHost
	mu      sync.Mutex
	did     []string
	problem string
	held    chan struct{}
	page    management.Messages
}

func (h *messageHost) note(format string, args ...any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.did = append(h.did, fmt.Sprintf(format, args...))
	return nil
}

func (h *messageHost) ManagementMessages(context.Context) (management.Messages, error) {
	return h.page, nil
}

func (h *messageHost) TryMessage(ctx context.Context, channel string, in *management.MessageInput, email string) string {
	if h.held != nil {
		select {
		case <-h.held:
		case <-ctx.Done():
			return "unreachable"
		}
	}
	h.note("test %s %t %s", channel, in != nil, email)
	return h.problem
}

func (h *messageHost) SaveMessageService(_ context.Context, channel string, in management.MessageInput) error {
	return h.note("save %s %s %s", channel, in.Service, in.Secret)
}

func (h *messageHost) RemoveMessageService(_ context.Context, channel string) error {
	return h.note("remove %s", channel)
}

func (h *messageHost) ChangeAlerts(_ context.Context, action string, in management.MessageInput) error {
	return h.note("%s %s%s", action, in.ID, in.Event)
}

func (h *messageHost) SiteCheck(context.Context, string) (management.SiteCheck, error) {
	return management.SiteCheck{Minutes: 15}, nil
}

func (h *messageHost) SetSiteCheck(_ context.Context, site string, minutes int) error {
	return h.note("check %s %d", site, minutes)
}

type messageLab struct {
	*teamLab
	host    *messageHost
	session string
}

func newMessageLab(t *testing.T) *messageLab {
	l := &messageLab{teamLab: newTeam(t)}
	l.host = &messageHost{teamHost: l.teamLab.host}
	l.queue.host = l.host
	l.session = l.signIn(l.first.id)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); l.queue.RunTests(ctx) }()
	t.Cleanup(func() { stop(); <-done })
	return l
}

func (l *messageLab) send(action, body, password, want string) management.Response {
	l.t.Helper()
	r := l.ask(l.session, action, "")
	r.Body, r.Password = []byte(body), []byte(password)
	// The runner takes the next test once the last one has ended.
	for range 1000 {
		if res := l.handle(l.t.Context(), r); want == "busy" || res.Code != "busy" {
			if res.Code != want {
				l.t.Fatalf("%s: want %s got %s", action, want, res.Code)
			}
			return res
		}
		l.mu.Lock()
		l.tests = nil
		l.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	l.t.Fatal("still busy")
	return management.Response{}
}

func (l *messageLab) did(want ...string) {
	l.t.Helper()
	l.host.mu.Lock()
	defer l.host.mu.Unlock()
	if strings.Join(l.host.did, "|") != strings.Join(want, "|") {
		l.t.Fatalf("did %q, want %q", l.host.did, want)
	}
	l.host.did = nil
}

const (
	brevoForm = `{"service":"brevo","from":"ops@example.com","secret":"the-api-key"}`
	hookForm  = `{"secret":"https://hooks.slack.com/services/the-webhook"}`
)

func saveForm(id string) string { return `{"test":"` + id + `"}` }

func TestEmailIsSavedAfterAMessageArrived(t *testing.T) {
	l := newMessageLab(t)
	_, err := l.s.db.Exec("INSERT INTO alert_failures(channel,account,problem,at) VALUES('email','a','key_refused',1),('slack','','unreachable',2)")
	must(t, err)
	l.send(management.EmailSave, saveForm(uuid.NewString()), testPassword, "message_untested")
	l.host.problem = "sender_refused"
	refused := l.send(management.EmailTest, brevoForm, "", management.MessagesRead).Messages.Test
	if refused.State != testRefused || refused.Problem != "sender_refused" {
		t.Fatal(refused)
	}
	l.did("test email true " + firstEmail)
	l.send(management.EmailSave, saveForm(refused.ID), testPassword, "message_untested")
	l.host.problem = ""
	sent := l.send(management.EmailTest, brevoForm, "", management.MessagesRead)
	if text, _ := json.Marshal(sent); strings.Contains(string(text), "the-api-key") || sent.Messages.Test.State != testAccepted {
		t.Fatal(string(text))
	}
	id := sent.Messages.Test.ID
	l.did("test email true " + firstEmail)
	// Password first, and the other person has no part in this test.
	l.send(management.EmailSave, saveForm(id), "not the password", "reauth_denied")
	l.at = l.at.Add(time.Minute)
	l.send(management.EmailSave, saveForm(refused.ID), testPassword, "message_untested")
	mine := l.session
	l.session = l.signIn(l.join(RoleAdministrator).id)
	l.send(management.EmailSave, saveForm(id), testPassword, "message_untested")
	if l.send(management.MessagesRead, "", "", management.MessagesRead).Messages.Test != nil {
		t.Fatal("shown to another session")
	}
	l.did()
	l.session = mine
	l.send(management.EmailSave, saveForm(id), testPassword, management.MessagesRead)
	l.did("save email brevo the-api-key")
	assertCount(t, l.s.db, 0, "alert_failures WHERE channel='email'")
	assertCount(t, l.s.db, 1, "alert_failures")
	assertCount(t, l.s.db, 1, "audit WHERE event='messages.email_saved'")
	// It is saved once, and the key is gone.
	l.send(management.EmailSave, saveForm(id), testPassword, "message_untested")
	l.send(management.EmailRemove, `{}`, "not the password", "reauth_denied")
	l.at = l.at.Add(time.Minute)
	l.send(management.EmailRemove, `{}`, testPassword, management.MessagesRead)
	l.did("remove email")
}

func TestTestedKeyIsForgotten(t *testing.T) {
	for name, end := range map[string]func(*messageLab){
		"time": func(l *messageLab) { l.at = l.at.Add(testLife) },
		"logout": func(l *messageLab) {
			l.check(l.ask(l.session, "logout", ""), "logout_ok")
			l.session = l.signIn(l.first.id)
		},
		"changed account": func(l *messageLab) {
			_, err := l.s.db.Exec("UPDATE accounts SET generation=generation+1 WHERE id=?", l.first.id)
			must(l.t, err)
		},
	} {
		l := newMessageLab(t)
		id := l.send(management.EmailTest, brevoForm, "", management.MessagesRead).Messages.Test.ID
		l.did("test email true " + firstEmail)
		end(l)
		l.send(management.EmailSave, saveForm(id), testPassword, "message_untested")
		l.did()
		if len(l.tested) != 0 && name != "time" {
			t.Error(name, "the key is still in memory")
		}
	}
}

func TestSlackIsSavedAfterAMessageArrived(t *testing.T) {
	l := newMessageLab(t)
	l.send(management.SlackConnect, hookForm, "not the password", "reauth_denied")
	l.did()
	l.at = l.at.Add(time.Minute)
	l.host.problem = "key_refused"
	if got := l.send(management.SlackConnect, hookForm, testPassword, management.MessagesRead).Messages.Test; got.State != testRefused || got.Problem != "key_refused" {
		t.Fatal(got)
	}
	l.did("test slack true " + firstEmail)
	l.host.problem = ""
	l.send(management.SlackConnect, hookForm, testPassword, management.MessagesRead)
	l.did("test slack true "+firstEmail, "save slack slack https://hooks.slack.com/services/the-webhook")
	l.send(management.SlackTest, `{}`, "", management.MessagesRead)
	l.did("test slack false " + firstEmail)
	l.send(management.SlackRemove, `{}`, testPassword, management.MessagesRead)
	l.did("remove slack")
	var audit string
	must(t, l.s.db.QueryRow("SELECT group_concat(event) FROM audit WHERE event GLOB 'messages.*'").Scan(&audit))
	if audit != "messages.slack_connected,messages.slack_removed" {
		t.Fatal(audit)
	}
}

// The page gets its answer in time and asks again. Nothing else waits meanwhile.
func TestSlowTestMessage(t *testing.T) {
	l := newMessageLab(t)
	l.host.held = make(chan struct{})
	began := time.Now()
	got := l.send(management.SlackConnect, hookForm, testPassword, management.MessagesRead).Messages.Test
	if took := time.Since(began); got.State != testSending || took > management.Deadline-time.Second {
		t.Fatal(got, took)
	}
	l.send(management.EmailTest, brevoForm, "", "busy")
	// Nobody saves settings that no service has accepted yet.
	waiting := &messageTest{management.MessageTest{ID: uuid.NewString(), Channel: EmailChannel, State: testSending}, &management.MessageInput{}, l.at.Add(testLife)}
	l.mu.Lock()
	slack := l.tested[digest(l.session)]
	l.tested[digest(l.session)] = waiting
	l.mu.Unlock()
	l.send(management.EmailSave, saveForm(waiting.ID), testPassword, "message_untested")
	l.mu.Lock()
	l.tested[digest(l.session)] = slack
	l.mu.Unlock()
	l.send(management.MessagesRead, "", "", management.MessagesRead)
	l.check(l.ask(l.session, "logout", ""), "logout_ok")
	close(l.host.held)
	// Whoever signed out meanwhile connects nothing.
	l.session = l.signIn(l.first.id)
	l.send(management.EmailTest, brevoForm, "", management.MessagesRead)
	l.did("test slack true "+firstEmail, "test email true "+firstEmail)
}

func TestTestMessagesAreLimited(t *testing.T) {
	l := newMessageLab(t)
	for range testLimit {
		l.tests = append(l.tests, l.at)
	}
	if res := l.send(management.EmailTest, brevoForm, "", "action_limit"); res.Retry != int(testPeriod/time.Second)+1 {
		t.Fatal(res.Retry)
	}
	l.at = l.at.Add(testPeriod)
	l.send(management.EmailTest, brevoForm, "", management.MessagesRead)
}

// Alerts ask for a code and no password, and only where the code is on.
func TestAlertsAskForTheCode(t *testing.T) {
	l := newMessageLab(t)
	const rule = `{"metric":"cpu","threshold":90,"email":true,"slack":false,"enabled":true}`
	l.send(management.AlertSave, rule, "", management.MessagesRead)
	l.send(management.AlertSave, rule, testPassword, "invalid")
	l.send(management.EventSave, `{"event":"site","on":false}`, "", management.MessagesRead)
	l.did("alert_save ", "alert_event site")

	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	f.enroll(l.session)
	f.confirm(l.session, f.code(0), "two_factor_saved")
	l.at = l.at.Add(2 * codePeriod * time.Second)
	id := uuid.NewString()
	ask := func(action, body, password string, code []byte, want string) {
		t.Helper()
		r := l.ask(l.session, action, "")
		r.Body, r.Code, r.Password = []byte(body), code, []byte(password)
		l.check(r, want)
	}
	remove := `{"id":"` + id + `"}`
	ask(management.AlertRemove, remove, "", nil, "code_required")
	ask(management.EmailRemove, `{}`, testPassword, nil, "code_required")
	code := f.code(0)
	ask(management.AlertRemove, remove, "", code, management.MessagesRead)
	ask(management.AlertRemove, remove, "", code, "code_used")
	l.at = l.at.Add(codePeriod * time.Second)
	wrong := []byte("000000")
	if string(f.code(0)) == "000000" {
		wrong = []byte("000001")
	}
	ask(management.AlertSave, rule, "", wrong, "code_wrong")
	l.at = l.at.Add(codePeriod * time.Second)
	// With a password nobody learns which of the two was wrong.
	ask(management.EmailRemove, `{}`, testPassword, wrong, "reauth_denied")
	l.at = l.at.Add(10 * codePeriod * time.Second)
	ask(management.EmailRemove, `{}`, testPassword, f.code(0), management.MessagesRead)
	// Nothing to confirm here.
	ask(management.EventSave, `{"event":"site","on":true}`, "", nil, management.MessagesRead)
	ask(management.EventSave, `{"event":"site","on":true}`, "", f.code(1), "invalid")
	l.did("alert_remove "+id, "remove email", "alert_event site")
}

func TestWhoChangesAlerts(t *testing.T) {
	l := newMessageLab(t)
	r := l.ask(l.session, management.EventSave, "")
	r.Body, r.Proof = []byte(`{"event":"site","on":false}`), ""
	l.check(r, "csrf")
	l.check(l.ask(l.session, management.MessagesRead, l.own), "invalid")

	manager := l.signIn(l.join(RoleManager, l.own).id)
	l.check(l.ask(manager, management.MessagesRead, ""), "forbidden")
	l.check(l.ask(manager, management.EmailTest, ""), "forbidden")
	l.check(l.ask(manager, management.SiteCheckRead, l.foreign), "not_found")
	check := func(session, site, want string) {
		t.Helper()
		r := l.ask(session, management.SiteCheckSave, site)
		r.Body = []byte(`{"minutes":15}`)
		if res := l.check(r, want); want == management.SiteCheckRead && res.SiteCheck.Minutes != 15 {
			t.Fatal(res)
		}
	}
	check(manager, l.own, management.SiteCheckRead)
	check(manager, l.foreign, "not_found")
	check(l.signIn(l.join(RoleUser, l.own).id), l.own, "forbidden")
	l.did("check " + l.own + " 15")
	assertCount(t, l.s.db, 1, "audit WHERE event='site.check'")
}
