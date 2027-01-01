// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/messages"
)

// The page Notifications with the alerts, and how often a site is asked.
const (
	MessagesRead  = "messages"
	EmailTest     = "email_test"
	EmailSave     = "email_save"
	EmailRemove   = "email_remove"
	SlackConnect  = "slack_connect"
	SlackRemove   = "slack_remove"
	SlackTest     = "slack_test"
	AlertSave     = "alert_save"
	AlertRemove   = "alert_remove"
	EventSave     = "alert_event"
	SiteCheckRead = "site_check"
	SiteCheckSave = "site_check_save"
)

var messagePaths = map[string]string{
	"messages/email/test": EmailTest, "messages/email/save": EmailSave, "messages/email/remove": EmailRemove,
	"messages/slack/connect": SlackConnect, "messages/slack/remove": SlackRemove, "messages/slack/test": SlackTest,
	"alerts/save": AlertSave, "alerts/remove": AlertRemove, "alerts/event": EventSave,
}

// MessageRead reports a read of these pages.
func MessageRead(action string) bool { return action == MessagesRead || action == SiteCheckRead }

// MessageAction reports a change, which the agent makes at once.
func MessageAction(action string) bool { return messageFields[action] != nil }

// MessageAsksPassword says what needs the password, and the code where two-factor
// login is on. It decides where the alerts go.
func MessageAsksPassword(action string) bool {
	return slices.Contains([]string{EmailSave, EmailRemove, SlackConnect, SlackRemove}, action)
}

// MessageAsksCode says what needs only the code, where two-factor login is on.
func MessageAsksCode(action string) bool { return action == AlertSave || action == AlertRemove }

// ReportedEvents are the kinds that the page can turn off.
var ReportedEvents = []string{"backup", "copy", "site", "deployment", "certificate", "service", "disk", "account", "passwords"}

// CheckMinutes are the choices for a site. 0 is Off.
var CheckMinutes = []int{1, 5, 15, 0}

// MessageInput has the fields of every change. Each takes only its own. Secret is
// an API key, a password or a webhook, and never comes back.
type MessageInput struct {
	Service string `json:"service,omitempty"`
	From    string `json:"from,omitempty"`
	Server  string `json:"server,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	Secret  string `json:"secret,omitempty"`
	// Test names the settings that a service accepted a message with.
	Test      string  `json:"test,omitempty"`
	ID        string  `json:"id,omitempty"`
	Metric    string  `json:"metric,omitempty"`
	Threshold float64 `json:"threshold,omitempty"`
	Email     *bool   `json:"email,omitempty"`
	Slack     *bool   `json:"slack,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
	Event     string  `json:"event,omitempty"`
	On        *bool   `json:"on,omitempty"`
	Minutes   *int    `json:"minutes,omitempty"`
}

var messageFields = map[string][]string{
	EmailTest: {"service", "from", "secret"}, EmailSave: {"test"}, EmailRemove: {},
	SlackConnect: {"secret"}, SlackRemove: {}, SlackTest: {},
	AlertSave: {"metric", "threshold", "email", "slack", "enabled"}, AlertRemove: {"id"},
	EventSave: {"event", "on"}, SiteCheckSave: {"minutes"},
}

var mailServer = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// short keeps a line break out of a header and of the talk with a mail server.
func short(s string, limit int) bool { return s != "" && len(s) <= limit && oneLine(s) }

// ParseMessages reads the body of a change, without password and code. field
// names the value that is wrong.
func ParseMessages(action string, raw []byte) (in MessageInput, field string, ok bool) {
	got := exactObject(raw, &in)
	want := messageFields[action]
	if in.Service == messages.SMTP {
		want = append(slices.Clone(want), "server", "port", "user")
	}
	if action == AlertSave && got["id"] {
		want = append(slices.Clone(want), "id")
	}
	if got == nil || want == nil || len(got) != len(want) || slices.ContainsFunc(want, func(name string) bool { return !got[name] }) {
		return in, "", false
	}
	for name, good := range map[string]bool{
		// Resend and Postmark follow once each was tried with a real account.
		"service":   in.Service == messages.Brevo || in.Service == messages.SMTP,
		"from":      address(in.From),
		"server":    mailServer.MatchString(in.Server),
		"port":      slices.Contains([]int{465, 587, 2525}, in.Port),
		"user":      short(in.User, 254),
		"secret":    short(in.Secret, 1024) && (action != SlackConnect || strings.HasPrefix(in.Secret, messages.SlackHooks) && !strings.ContainsAny(in.Secret, " ?#")),
		"test":      backup.ValidID(in.Test),
		"id":        backup.ValidID(in.ID),
		"metric":    slices.Contains([]string{"cpu", "memory", "disk", "load"}, in.Metric),
		"threshold": in.Threshold > 0 && in.Threshold <= 10000 && (in.Metric == "load" || in.Threshold <= 100),
		"email":     in.Email != nil && (*in.Email || in.Slack != nil && *in.Slack),
		"event":     slices.Contains(ReportedEvents, in.Event),
		"minutes":   in.Minutes != nil && slices.Contains(CheckMinutes, *in.Minutes),
	} {
		if got[name] && !good {
			return in, name, false
		}
	}
	return in, "", true
}

func address(s string) bool {
	parsed, err := mail.ParseAddress(s)
	return err == nil && parsed.Address == s && parsed.Name == "" && short(s, 254) && !strings.ContainsAny(s, " \"<>")
}

// parseMessages reads a request to these pages. Password and code leave the body
// here, so that only the check of the password gets them.
func parseMessages(r *http.Request, q *Request) (mine bool, refused SetupError) {
	var action, target string
	if tail, ok := strings.CutPrefix(r.URL.Path, "/api/v1/server/"); ok {
		action = messagePaths[tail]
	} else if tail, ok = strings.CutPrefix(r.URL.Path, "/api/v1/environments/"); ok {
		if target, ok = strings.CutSuffix(tail, "/check"); ok && backup.ValidID(target) {
			action = SiteCheckSave
		}
	}
	if action == "" {
		return
	}
	mine = true
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Idempotency-Key")) != 0 {
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 4097))
	defer clear(data)
	if err != nil || len(data) > 4096 {
		return
	}
	var all struct {
		MessageInput
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	got := exactObject(data, &all)
	if got == nil || got["password"] != MessageAsksPassword(action) || got["password"] && (all.Password == "" || len(all.Password) > 1024) ||
		got["code"] && (!MessageAsksPassword(action) && !MessageAsksCode(action) || !SixDigits.MatchString(all.Code)) {
		return
	}
	rest := map[string]json.RawMessage{}
	if json.Unmarshal(data, &rest) != nil {
		return
	}
	delete(rest, "password")
	delete(rest, "code")
	body, err := json.Marshal(rest)
	if err != nil {
		return
	}
	if _, field, ok := ParseMessages(action, body); !ok {
		clear(body)
		if field != "" {
			refused = SetupError{Code: "invalid", Field: field}
		}
		return
	}
	q.Action, q.Target, q.Body = action, target, body
	if got["password"] {
		q.Password = []byte(all.Password)
	}
	if got["code"] {
		q.Code = []byte(all.Code)
	}
	return
}

// MessageRefusal reports a refusal of these pages, besides invalid, busy and the
// ones of the password.
func MessageRefusal(code string) bool {
	return slices.Contains([]string{"message_untested", "no_message_service", "alert_limit"}, code)
}

// Messages is the page Notifications with the alerts, without any secret.
type Messages struct {
	Email *EmailService `json:"email"`
	Slack bool          `json:"slack"`
	// Muted are the events that somebody turned off.
	Muted  []string      `json:"muted"`
	Alerts []MetricAlert `json:"alerts"`
	// Now has the values of the last minutes. One that is not known is missing.
	Now     map[string]float64 `json:"now"`
	Failure *MessageFailure    `json:"failure,omitempty"`
	Test    *MessageTest       `json:"test,omitempty"`
	// UpgradeCommand is there while the inventory is too old.
	UpgradeCommand string `json:"upgradeCommand,omitempty"`
}

type EmailService struct {
	Service string `json:"service"`
	From    string `json:"from"`
	Server  string `json:"server,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
}

// MetricAlert is one row. Email and Slack say where it arrives now.
type MetricAlert struct {
	ID        string  `json:"id"`
	Metric    string  `json:"metric"`
	Threshold float64 `json:"threshold"`
	Email     bool    `json:"email"`
	Slack     bool    `json:"slack"`
	Enabled   bool    `json:"enabled"`
	Last      string  `json:"last,omitempty"`
}

// MessageFailure says that alerts have not arrived for an hour. Service is the
// name of the one that refused them.
type MessageFailure struct {
	Channel string `json:"channel"`
	Service string `json:"service"`
	Problem string `json:"problem"`
	Time    string `json:"time"`
}

// MessageTest is the last test message of this session. State is sending,
// accepted or refused, and Problem says why.
type MessageTest struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	State   string `json:"state"`
	Problem string `json:"problem,omitempty"`
}

// SiteCheck is how often a site is asked. 0 is Off.
type SiteCheck struct {
	Minutes int `json:"minutes"`
}
