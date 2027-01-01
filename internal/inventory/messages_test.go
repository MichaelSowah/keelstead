// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func TestMessageServices(t *testing.T) {
	ctx := t.Context()
	s, _, _ := serverFixture(t)
	key := hostKey(t, s)
	brevo := MessageService{Kind: "email", Service: "brevo", MessageSettings: MessageSettings{From: "ops@example.com"}}
	// An older inventory has nothing, and says which command it needs.
	if list, err := s.MessageServices(ctx); err != nil || list != nil {
		t.Fatal(list, err)
	}
	if rules, err := s.MetricAlerts(ctx); err != nil || rules != nil {
		t.Fatal(rules, err)
	}
	if err := s.SaveMessageService(ctx, key, brevo, []byte("first key")); !errors.Is(err, AlertsUpgrade) {
		t.Fatal(err)
	}
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))

	saved := func(secret string, want ...MessageService) {
		t.Helper()
		list, err := s.MessageServices(ctx)
		workerCheck(t, err)
		if !slices.Equal(list, want) {
			t.Fatal(list)
		}
		got, err := s.Secret(key, MessageScope("email"))
		if secret == "" && err == nil || secret != "" && string(got) != secret {
			t.Fatal(string(got), err)
		}
	}
	workerCheck(t, s.SaveMessageService(ctx, key, brevo, []byte("first key")))
	saved("first key", brevo)
	smtp := MessageService{Kind: "email", Service: "smtp", MessageSettings: MessageSettings{"ops@example.com", "mail.example.com", 465, "ops"}}
	workerCheck(t, s.SaveMessageService(ctx, key, smtp, []byte("second key")))
	slack := MessageService{Kind: "slack", Service: "slack"}
	workerCheck(t, s.SaveMessageService(ctx, key, slack, []byte("https://hooks.slack.com/one")))
	saved("second key", smtp, slack)
	if s.SaveMessageService(ctx, key, smtp, nil) == nil {
		t.Fatal("saved a service without a key")
	}
	// The secret is sealed, and nowhere else.
	all := fmt.Appendf(nil, "%s", inventoryRows(t, s.db).tables)
	for _, secret := range []string{"first key", "second key", "hooks.slack.com"} {
		if bytes.Contains(all, []byte(secret)) {
			t.Fatal("not sealed:", secret)
		}
	}
	workerCheck(t, s.RemoveMessageService(ctx, "email"))
	workerCheck(t, s.RemoveMessageService(ctx, "email"))
	saved("", slack)
}

func TestMutedEventsAndMetricAlerts(t *testing.T) {
	ctx := t.Context()
	s, _, _ := serverFixture(t)
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	for range 2 {
		workerCheck(t, s.MuteEvent(ctx, "site", true))
	}
	workerCheck(t, s.MuteEvent(ctx, "copy", true))
	workerCheck(t, s.MuteEvent(ctx, "site", false))
	if list, err := s.MutedEvents(ctx); err != nil || !slices.Equal(list, []string{"copy"}) {
		t.Fatal(list, err)
	}

	load := MetricAlert{Metric: "load", Threshold: 7.5, Email: true, Enabled: true}
	workerCheck(t, s.SaveMetricAlert(ctx, load))
	list, err := s.MetricAlerts(ctx)
	workerCheck(t, err)
	if len(list) != 2 || list[0].Metric != "disk" || list[0].Threshold != 80 || uuid.Validate(list[1].ID) != nil {
		t.Fatal(list)
	}
	load = MetricAlert{list[1].ID, "cpu", 90, false, true, false}
	workerCheck(t, s.SaveMetricAlert(ctx, load))
	if list, err = s.MetricAlerts(ctx); err != nil || list[1] != load {
		t.Fatal(list, err)
	}
	workerCheck(t, s.RemoveMetricAlert(ctx, list[0].ID))
	if err = s.RemoveMetricAlert(ctx, list[0].ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if err = s.SaveMetricAlert(ctx, list[0]); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	load.ID = ""
	for range metricAlertLimit - 1 {
		workerCheck(t, s.SaveMetricAlert(ctx, load))
	}
	if err = s.SaveMetricAlert(ctx, load); !errors.Is(err, ErrTooManyAlerts) {
		t.Fatal(err)
	}
	if s.SaveMetricAlert(ctx, MetricAlert{ID: load.ID, Metric: "cpu", Threshold: 101}) == nil {
		t.Fatal("a processor cannot be busier than 100 percent")
	}
}

func TestSiteChecks(t *testing.T) {
	ctx := t.Context()
	s, _, retired := serverFixture(t)
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	shop, err := s.Site("python.test")
	workerCheck(t, err)
	workerCheck(t, s.SetSiteCheck(ctx, shop.ID, 15))
	workerCheck(t, s.SetSiteCheck(ctx, shop.ID, 0))
	if list, err := s.SiteChecks(ctx); err != nil || len(list) != 1 || list[shop.ID] != 0 {
		t.Fatal(list, err)
	}
	for _, id := range []string{uuid.NewString(), retired.ID} {
		if err := s.SetSiteCheck(ctx, id, 5); !errors.Is(err, site.ErrMissing) {
			t.Fatal(err)
		}
	}
	if s.SetSiteCheck(ctx, shop.ID, 2) == nil {
		t.Fatal("took two minutes")
	}
}

func TestWhereAlertsGo(t *testing.T) {
	both, email, slack := MetricAlert{Email: true, Slack: true}, MetricAlert{Email: true}, MetricAlert{Slack: true}
	for _, c := range []struct {
		MetricAlert
		email, slack, toEmail, toSlack bool
	}{{both, true, true, true, true}, {both, false, true, false, true}, {email, true, true, true, false}, {email, false, true, false, true},
		{slack, true, false, true, false}, {slack, true, true, false, true}, {both, false, false, false, false}} {
		if toEmail, toSlack := c.Goes(c.email, c.slack); toEmail != c.toEmail || toSlack != c.toSlack {
			t.Error(c, toEmail, toSlack)
		}
	}
}

func TestShownName(t *testing.T) {
	ctx := t.Context()
	s, _, _ := serverFixture(t)
	if name, err := s.ShownName(ctx); err != nil || name != "" {
		t.Fatal(name, err)
	}
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	_, err := s.db.Exec("INSERT INTO server_details VALUES(1,'Shop server','','')")
	workerCheck(t, err)
	if name, err := s.ShownName(ctx); err != nil || name != "Shop server" {
		t.Fatal(name, err)
	}
}
