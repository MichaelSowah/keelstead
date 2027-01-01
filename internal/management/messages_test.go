// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMessageRequests(t *testing.T) {
	id := uuid.NewString()
	var got Request
	h := sessionHTTP(func(r *Request) Response {
		got = *r
		got.Body, got.Password, got.Code = []byte(string(r.Body)), []byte(string(r.Password)), []byte(string(r.Code))
		switch r.Action {
		case "invalid_post":
			return Response{Code: "invalid"}
		case SiteCheckRead, SiteCheckSave:
			return Response{Code: SiteCheckRead, SiteCheck: &SiteCheck{Minutes: 5}}
		}
		return Response{Code: MessagesRead, Messages: &Messages{Muted: []string{}, Alerts: []MetricAlert{}, Now: map[string]float64{}}}
	})
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", "https://panel.test")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	site := "environments/" + id + "/check"
	if w := send("GET", "server/messages", ""); w.Code != 200 || got.Action != MessagesRead || strings.TrimSpace(w.Body.String()) != `{"email":null,"slack":false,"muted":[],"alerts":[],"now":{}}` {
		t.Fatal(w.Code, got.Action, w.Body)
	}
	if w := send("GET", site, ""); w.Code != 200 || got.Action != SiteCheckRead || got.Target != id || strings.TrimSpace(w.Body.String()) != `{"minutes":5}` {
		t.Fatal(w.Code, got.Action, w.Body)
	}
	const sure = `"password":"the password","code":"123456"`
	smtp := `{"service":"smtp","from":"ops@example.com","secret":"k","server":"10.0.0.5","port":587,"user":"ops"}`
	for _, x := range []struct{ path, action, body, rest string }{
		{"server/messages/email/test", EmailTest, `{"service":"brevo","from":"ops@example.com","secret":"k"}`, ""},
		{"server/messages/email/test", EmailTest, smtp, ""},
		{"server/messages/email/save", EmailSave, `{"test":"` + id + `",` + sure + `}`, `{"test":"` + id + `"}`},
		{"server/messages/email/remove", EmailRemove, `{` + sure + `}`, `{}`},
		{"server/messages/slack/connect", SlackConnect, `{"secret":"https://hooks.slack.com/services/a",` + sure + `}`, `{"secret":"https://hooks.slack.com/services/a"}`},
		{"server/messages/slack/remove", SlackRemove, `{` + sure + `}`, `{}`},
		{"server/messages/slack/test", SlackTest, `{}`, `{}`},
		{"server/alerts/save", AlertSave, `{"metric":"load","threshold":101.5,"email":true,"slack":false,"enabled":true,"code":"123456"}`, `{"email":true,"enabled":true,"metric":"load","slack":false,"threshold":101.5}`},
		{"server/alerts/remove", AlertRemove, `{"id":"` + id + `"}`, `{"id":"` + id + `"}`},
		{"server/alerts/event", EventSave, `{"event":"site","on":false}`, `{"event":"site","on":false}`},
		{site, SiteCheckSave, `{"minutes":0}`, `{"minutes":0}`},
	} {
		if w := send("POST", x.path, x.body); w.Code != 200 || got.Action != x.action || x.rest != "" && string(got.Body) != x.rest {
			t.Error(x.path, w.Code, got.Action, string(got.Body))
		}
		if strings.Contains(x.body, sure) && (string(got.Password) != "the password" || string(got.Code) != "123456") || strings.Contains(string(got.Body), "password") {
			t.Error(x.path, "password or code in the wrong place")
		}
		if _, _, ok := ParseMessages(got.Action, got.Body); !ok {
			t.Error(x.path, "the agent cannot read it")
		}
		if send("POST", x.path, `{"more":1}`); got.Action != "invalid_post" {
			t.Error(x.path, "accepted another field")
		}
	}
	for _, x := range []struct{ path, body, field string }{
		{"server/messages/email/test", strings.Replace(smtp, "10.0.0.5", "mail example", 1), "server"},
		{"server/messages/email/test", strings.Replace(smtp, "587", "25", 1), "port"},
		{"server/messages/email/test", strings.Replace(smtp, `"ops"`, `"ops\r\nRCPT"`, 1), "user"},
		{"server/messages/email/test", strings.Replace(smtp, "ops@example.com", `ops@example.com\r\nBcc: a@example.com`, 1), "from"},
		{"server/messages/email/test", `{"service":"other","from":"ops@example.com","secret":"k"}`, "service"},
		{"server/messages/slack/connect", `{"secret":"https://hooks.slack.com.example.com/a",` + sure + `}`, "secret"},
		{"server/messages/slack/connect", `{"secret":"http://hooks.slack.com/a",` + sure + `}`, "secret"},
		{"server/messages/slack/connect", `{"secret":"https://hooks.slack.com/a"}`, ""}, // no password
		{"server/messages/email/remove", `{"password":"the password","code":"12345"}`, ""},
		{"server/messages/email/test", `{"service":"brevo","from":"ops@example.com","secret":"k",` + sure + `}`, ""},
		// Not tried with a real account yet.
		{"server/messages/email/test", `{"service":"resend","from":"ops@example.com","secret":"k"}`, "service"},
		{"server/messages/email/test", `{"service":"postmark","from":"ops@example.com","secret":"k"}`, "service"},
		{"server/alerts/save", `{"metric":"cpu","threshold":101,"email":true,"slack":false,"enabled":true}`, "threshold"},
		{"server/alerts/save", `{"metric":"cpu","threshold":90,"email":false,"slack":false,"enabled":true}`, "email"},
		{"server/alerts/event", `{"event":"everything","on":false}`, "event"},
		{site, `{"minutes":2}`, "minutes"},
		{"environments/other/check", `{"minutes":5}`, ""},
	} {
		w := send("POST", x.path, x.body)
		if w.Code != 400 || got.Action != "invalid_post" || len(got.Body)+len(got.Password)+len(got.Code) != 0 || x.field != "" && !strings.Contains(w.Body.String(), `"field":"`+x.field+`"`) {
			t.Error(x.path, x.body, w.Code, got.Action, w.Body)
		}
	}
}
