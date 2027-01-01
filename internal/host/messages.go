// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/messages"
	"github.com/keelstead/keelstead/internal/site"
)

var _ agent.MessagesHost = SiteManager{}

// ManagementMessages is the page Notifications. It has no secret.
func (m SiteManager) ManagementMessages(ctx context.Context) (management.Messages, error) {
	out := management.Messages{Muted: []string{}, Alerts: []management.MetricAlert{}, Now: map[string]float64{}}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, err := db.ServerReady()
		if err == nil && !ready {
			out.UpgradeCommand, err = db.NextStep()
			return err
		}
		if err != nil {
			return err
		}
		services, err := db.MessageServices(ctx)
		if err != nil {
			return err
		}
		for _, s := range services {
			if s.Kind == agent.SlackChannel {
				out.Slack = true
			} else {
				out.Email = &management.EmailService{Service: s.Service, From: s.From, Server: s.Server, Port: s.Port, User: s.User}
			}
		}
		muted, err := db.MutedEvents(ctx)
		if err != nil {
			return err
		}
		out.Muted = append(out.Muted, muted...)
		rules, err := db.MetricAlerts(ctx)
		for _, r := range rules {
			email, slack := r.Goes(out.Email != nil, out.Slack)
			out.Alerts = append(out.Alerts, management.MetricAlert{ID: r.ID, Metric: r.Metric, Threshold: r.Threshold, Email: email, Slack: slack, Enabled: r.Enabled})
		}
		return err
	})
	if err != nil || out.UpgradeCommand != "" {
		return out, err
	}
	minute := historyNow().Unix() / 60
	// Without the history the page only shows no values.
	samples, _ := readSamples(m.host.historyPath(), minute, 3)
	for i := range int64(3) {
		s, ok := samples[minute-i]
		if !ok {
			continue
		}
		for _, metric := range []string{"cpu", "memory", "disk", "load"} {
			if v, known := s.value(metric); known {
				out.Now[metric] = v
			}
		}
		break
	}
	return out, nil
}

// TryMessage sends the test message. Nothing of the settings is saved.
func (m SiteManager) TryMessage(ctx context.Context, channel string, in *management.MessageInput, email string) string {
	var to messages.Service
	if in == nil {
		var err error
		if to, err = m.messageService(ctx, channel); errors.Is(err, errNoService) {
			return "no_message_service"
		} else if err != nil {
			return "unavailable"
		}
	} else {
		to = messages.Service{Name: in.Service, From: in.From, Server: in.Server, Port: in.Port, User: in.User, Secret: []byte(in.Secret)}
	}
	defer clear(to.Secret)
	server := m.alertServer(ctx)
	err := m.sender().Send(ctx, to, messages.Message{ID: uuid.NewString(), To: email, Subject: server + ": test message",
		Text: "This is a test message from Keelstead on " + server + ".\nAlerts from this server will arrive here.\n"})
	if err != nil {
		return string(messages.ProblemOf(err))
	}
	return ""
}

func messagesRefusal(err error) error {
	switch {
	case errors.Is(err, inventory.AlertsUpgrade):
		return agent.Refusal(management.CIUpgradeNeeded)
	case errors.Is(err, inventory.ErrTooManyAlerts):
		return agent.Refusal("alert_limit")
	}
	return err
}

func (m SiteManager) SaveMessageService(ctx context.Context, channel string, in management.MessageInput) error {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	secret := []byte(in.Secret)
	defer clear(secret)
	s := inventory.MessageService{Kind: channel, Service: in.Service, MessageSettings: inventory.MessageSettings{From: in.From, Server: in.Server, Port: in.Port, User: in.User}}
	return messagesRefusal(m.atOnce(ctx, func(db *inventory.Store) error { return db.SaveMessageService(ctx, key, s, secret) }))
}

func (m SiteManager) RemoveMessageService(ctx context.Context, channel string) error {
	return messagesRefusal(m.atOnce(ctx, func(db *inventory.Store) error { return db.RemoveMessageService(ctx, channel) }))
}

func (m SiteManager) ChangeAlerts(ctx context.Context, action string, in management.MessageInput) error {
	return messagesRefusal(m.atOnce(ctx, func(db *inventory.Store) error {
		switch action {
		case management.AlertSave:
			return db.SaveMetricAlert(ctx, inventory.MetricAlert{ID: in.ID, Metric: in.Metric, Threshold: in.Threshold, Email: *in.Email, Slack: *in.Slack, Enabled: *in.Enabled})
		case management.AlertRemove:
			return db.RemoveMetricAlert(ctx, in.ID)
		case management.EventSave:
			return db.MuteEvent(ctx, in.Event, !*in.On)
		}
		return agent.Refusal("invalid")
	}))
}

// SiteCheck says how often a site is asked. A copy never is.
func (m SiteManager) SiteCheck(ctx context.Context, id string) (out management.SiteCheck, err error) {
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		if s.Isolated() {
			return site.ErrMissing
		}
		out.Minutes = inventory.DefaultCheckMinutes
		list, err := db.SiteChecks(ctx)
		if minutes, ok := list[id]; ok {
			out.Minutes = minutes
		}
		return err
	})
	return out, err
}

func (m SiteManager) SetSiteCheck(ctx context.Context, id string, minutes int) error {
	if _, err := m.SiteCheck(ctx, id); err != nil {
		return err
	}
	return messagesRefusal(m.atOnce(ctx, func(db *inventory.Store) error { return db.SetSiteCheck(ctx, id, minutes) }))
}
