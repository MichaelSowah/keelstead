// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/messages"
)

// alertQueue keeps what was told and what still has to leave.
type alertQueue interface {
	Observe(context.Context, agent.Seen) error
	Outgoing(ctx context.Context, channel string, now time.Time) ([]agent.Outgoing, error)
	Delivered(ctx context.Context, o agent.Outgoing, problem string, now time.Time) error
	RunTests(context.Context)
}

// alertWatch looks for everything that somebody wants to hear of. Every check
// waits for an answer without the inventory or the queue.
type alertWatch struct {
	m        SiteManager
	q        alertQueue
	now      func() time.Time
	sites    siteChecks
	services serviceWatch
	// Certificates change slowly, so they are read once an hour.
	certificates   []agent.Finding
	certificatesAt time.Time
	// send wakes the sender of a channel.
	send map[string]chan struct{}
}

func (m SiteManager) newAlertWatch(q alertQueue) *alertWatch {
	return &alertWatch{m: m, q: q, now: time.Now, services: serviceWatch{},
		send: map[string]chan struct{}{agent.EmailChannel: make(chan struct{}, 1), agent.SlackChannel: make(chan struct{}, 1)}}
}

func nudge(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// run returns once everything it started has ended.
func (w *alertWatch) run(ctx context.Context) {
	var wg sync.WaitGroup
	every := func(wake <-chan struct{}, do func(context.Context)) {
		wg.Go(func() {
			tick := time.NewTicker(time.Minute)
			defer tick.Stop()
			for {
				do(ctx)
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				case <-wake:
				}
			}
		})
	}
	every(nil, func(ctx context.Context) { _ = w.look(ctx) })
	// Each way has its own sender, so a slow one holds up only itself.
	for channel, wake := range w.send {
		every(wake, func(ctx context.Context) { _ = w.deliver(ctx, channel) })
	}
	wg.Go(func() { w.q.RunTests(ctx) })
	wg.Wait()
}

// look reads every source and hands it to the queue. A source that cannot be
// read says nothing, and what was known about it stays.
func (w *alertWatch) look(ctx context.Context) error {
	now := w.now()
	f, err := w.m.alertFacts(ctx)
	if err != nil {
		return err
	}
	seen := agent.Seen{At: now, Email: f.has(agent.EmailChannel), Slack: f.has(agent.SlackChannel), Muted: f.muted, Events: map[string]bool{}}
	if len(f.services) == 0 {
		return w.q.Observe(ctx, seen)
	}
	if !f.muted[agent.EventSite] {
		w.sites.round(ctx, w.m, f, now)
	}
	if seen.Owners, err = w.m.ManagementOwners(ctx); err != nil {
		return err
	}
	add := func(list []agent.Finding, err error, events ...string) {
		if err != nil {
			return
		}
		for _, event := range events {
			seen.Events[event] = true
		}
		for _, x := range list {
			if owner := seen.Owners[x.Site]; owner != "" {
				x.Site = owner
			}
			muted := x.Event
			if muted == agent.EventOverdue {
				muted = agent.EventBackup
			}
			x.Muted = x.Muted || f.muted[muted]
			seen.Findings = append(seen.Findings, x)
		}
	}
	add(w.sites.findings(f), nil, agent.EventSite)
	backups, err := w.m.backupFindings(f, now)
	add(backups, err, agent.EventBackup, agent.EventOverdue, agent.EventCopy)
	values, err := w.m.metricFindings(f, now)
	add(values, err, agent.EventMetric)
	services, err := w.services.findings(ctx)
	add(services, err, agent.EventService)
	if now.Sub(w.certificatesAt) >= time.Hour {
		w.certificates, w.certificatesAt = w.m.certificateFindings(ctx, f, now), now
	}
	add(w.certificates, nil, agent.EventCertificate)
	// A check that the end of the agent cut off says nothing about the server.
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = w.q.Observe(ctx, seen); err == nil {
		for _, c := range w.send {
			nudge(c)
		}
	}
	return err
}

// deliver sends what waits for one channel, with one message for each person.
func (w *alertWatch) deliver(ctx context.Context, channel string) error {
	list, err := w.q.Outgoing(ctx, channel, w.now())
	if err != nil || len(list) == 0 {
		return err
	}
	to, err := w.m.messageService(ctx, channel)
	if err != nil {
		return err
	}
	defer clear(to.Secret)
	server := w.m.alertServer(ctx)
	for _, o := range list {
		problem := ""
		if err = w.m.sender().Send(ctx, to, alertMessage(server, o)); err != nil {
			problem = string(messages.ProblemOf(err))
		}
		// The agent ends. This was no answer of the service.
		if problem != "" && ctx.Err() != nil {
			return ctx.Err()
		}
		// What the service took is written down even then.
		short, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = w.q.Delivered(short, o, problem, w.now())
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// sender has the addresses fixed in the code. Only tests set others.
func (m SiteManager) sender() messages.Sender {
	if m.tools.messages != nil {
		return *m.tools.messages
	}
	return messages.Fixed()
}

var errNoService = errors.New("no message service is set up")

// messageService opens the key of a service. The caller clears it.
func (m SiteManager) messageService(ctx context.Context, kind string) (to messages.Service, err error) {
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return to, err
	}
	defer clear(key)
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.MessageServices(ctx)
		if err != nil {
			return err
		}
		for _, s := range list {
			if s.Kind != kind {
				continue
			}
			to = messages.Service{Name: s.Service, From: s.From, Server: s.Server, Port: s.Port, User: s.User}
			to.Secret, err = db.Secret(key, inventory.MessageScope(kind))
			return err
		}
		return errNoService
	})
	return to, err
}
