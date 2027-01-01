// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/messages"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func TestMessageSettings(t *testing.T) {
	ctx := t.Context()
	w := newWatched(t)
	form := management.MessageInput{Service: messages.Resend, From: w.post.From, Secret: w.post.Key}
	try := func(change func(*management.MessageInput), want string) {
		t.Helper()
		in := form
		change(&in)
		if got := w.TryMessage(ctx, agent.EmailChannel, &in, alertEmail); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	try(func(in *management.MessageInput) { in.Secret = "another" }, "key_refused")
	try(func(in *management.MessageInput) { in.From = "other@example.com" }, "sender_refused")
	plain := w.post.Mail(t, false)
	try(func(in *management.MessageInput) {
		in.Service, in.Server, in.Port, in.User = messages.SMTP, "127.0.0.1", plain, "ops"
	}, "")
	w.post.Set(messages.SMTP, testutil.PostPlain)
	try(func(in *management.MessageInput) {
		in.Service, in.Server, in.Port, in.User = messages.SMTP, "127.0.0.1", plain, "ops"
	}, "no_encryption")
	if w.TryMessage(ctx, agent.SlackChannel, nil, alertEmail) != "no_message_service" {
		t.Error("sent without a service")
	}
	w.post.Forget()
	try(func(*management.MessageInput) {}, "")
	if sent := w.post.Letters(messages.Resend); len(sent) != 1 || sent[0].To != alertEmail || !strings.Contains(sent[0].Subject, "test message") {
		t.Fatal(sent)
	}
	page := func() management.Messages {
		t.Helper()
		out, err := w.ManagementMessages(ctx)
		must(t, err)
		return out
	}
	// A test saves nothing.
	if got := page(); got.Email != nil || got.Slack || len(got.Alerts) != 1 || got.Alerts[0].Email || len(got.Now) != 0 {
		t.Fatal(got)
	}
	must(t, w.SaveMessageService(ctx, agent.EmailChannel, form))
	must(t, w.SaveMessageService(ctx, agent.SlackChannel, management.MessageInput{Service: messages.Slack, Secret: w.post.Hook()}))
	if w.TryMessage(ctx, agent.SlackChannel, nil, "") != "" {
		t.Error("the saved webhook does not work")
	}
	yes, no := true, false
	must(t, w.ChangeAlerts(ctx, management.AlertSave, management.MessageInput{Metric: "load", Threshold: 4, Email: &no, Slack: &yes, Enabled: &yes}))
	must(t, w.ChangeAlerts(ctx, management.EventSave, management.MessageInput{Event: "copy", On: &no}))
	w.sample(metricSample{CPU: 1234, Memory: 5000, Disk: 6000, Load: 70})
	clock := historyNow
	historyNow = w.watch.now
	defer func() { historyNow = clock }()
	got := page()
	if *got.Email != (management.EmailService{Service: "resend", From: w.post.From}) || !got.Slack || got.Muted[0] != "copy" || len(got.Alerts) != 2 || got.Now["cpu"] != 12.34 || got.Now["load"] != 0.7 {
		t.Fatal(got)
	}
	if text, _ := json.Marshal(got); strings.Contains(string(text), w.post.Key) {
		t.Fatal(string(text))
	}
	// An alert for a service that is gone goes to the other one.
	must(t, w.RemoveMessageService(ctx, agent.SlackChannel))
	for _, a := range page().Alerts {
		if !a.Email || a.Slack {
			t.Error(a)
		}
		must(t, w.ChangeAlerts(ctx, management.AlertRemove, management.MessageInput{ID: a.ID}))
	}
	if err := w.ChangeAlerts(ctx, management.AlertRemove, management.MessageInput{ID: uuid.NewString()}); !errors.Is(err, site.ErrMissing) {
		t.Error(err)
	}

	s := liveSite(t, w.SiteManager, "shop.test")
	check := func(want int) {
		t.Helper()
		if got, err := w.SiteCheck(ctx, s.ID); err != nil || got.Minutes != want {
			t.Error(got, err)
		}
	}
	check(5)
	must(t, w.SetSiteCheck(ctx, s.ID, 0))
	check(0)
	if err := w.SetSiteCheck(ctx, uuid.NewString(), 1); !errors.Is(err, site.ErrMissing) {
		t.Error(err)
	}
}

func TestMessagesNeedTheNewInventory(t *testing.T) {
	m, _ := upgradeTo(t, 39)
	got, err := m.ManagementMessages(t.Context())
	if err != nil || got.UpgradeCommand != "keelstead inventory upgrade --to=40" {
		t.Fatal(got, err)
	}
	no := false
	if err = m.ChangeAlerts(t.Context(), management.EventSave, management.MessageInput{Event: "copy", On: &no}); !errors.Is(err, agent.Refusal(management.CIUpgradeNeeded)) {
		t.Fatal(err)
	}
	// The watcher has nobody to tell and asks nothing.
	if f, err := m.alertFacts(t.Context()); err != nil || len(f.services) != 0 {
		t.Fatal(f, err)
	}
}
