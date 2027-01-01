// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/firewall"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sftp"
)

// UndoFirewall is the work of keelstead-firewall-undo.service. It needs neither
// the agent nor the inventory.
func UndoFirewall(ctx context.Context) error {
	if err := Supported(); err != nil {
		return err
	}
	return firewall.Service{}.Undo(ctx)
}

func (m SiteManager) firewall() firewall.Service {
	s := firewall.Service{}
	if m.tools.firewall != nil {
		s = m.tools.firewall()
	}
	s.SSH = m.ssh().Ports
	s.Transfer = func(ctx context.Context) int {
		if m.transferUsed(ctx) {
			return sftp.Port
		}
		return 0
	}
	return s
}

// transferUsed says whether an account for file transfer is on. Where the list
// cannot be read, the service itself answers.
func (m SiteManager) transferUsed(ctx context.Context) (on bool) {
	if !m.sftp().Exists() {
		return false
	}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.SFTPAccounts("")
		on = slices.ContainsFunc(list, func(a inventory.SFTPAccount) bool { return a.On })
		return err
	})
	return on || err != nil && m.sftp().Active(ctx)
}

// firewallRefusal turns a refusal of the package into one for the page.
func firewallRefusal(err error) error {
	var code firewall.Refusal
	if errors.As(err, &code) {
		return errors.Join(agent.Refusal(code), err)
	}
	return err
}

func (m SiteManager) ManagementFirewall(ctx context.Context) (out management.FirewallState, err error) {
	out.SSH, out.Listeners, out.Rules = []int{}, []management.FirewallListener{}, []management.FirewallRule{}
	v, err := m.firewall().Look(ctx)
	for _, problem := range []firewall.Refusal{firewall.Missing, firewall.Other, firewall.Broken} {
		if errors.Is(err, problem) && ctx.Err() == nil {
			out.Problem = string(problem)
			return out, nil
		}
	}
	if err != nil {
		return out, err
	}
	out.Enabled, out.Transfer = v.On, v.Transfer
	out.SSH = append(out.SSH, v.SSH...)
	for _, l := range v.Listeners {
		out.Listeners = append(out.Listeners, management.FirewallListener{Name: l.Name, Port: l.Port})
	}
	for _, r := range v.Rules {
		out.Rules = append(out.Rules, management.FirewallRule{ID: r.ID, Name: r.Name, Port: r.Port, Protocol: r.Protocol, Family: r.Family,
			Source: r.Source, Action: r.Action, Terminal: r.Terminal, ReadOnly: r.ReadOnly})
	}
	if v.Waiting {
		out.Pending = &management.FirewallWait{Seconds: int((v.Left + time.Second - 1) / time.Second)}
	}
	return out, nil
}

func firewallEdit(in management.FirewallInput) firewall.Edit {
	e := firewall.Edit{Action: in.Action, ID: in.ID, Allowed: in.Allowed}
	if r := in.Rule; r != nil {
		e.Rule = firewall.Rule{Name: r.Name, Port: r.Port, Protocol: r.Protocol, Family: r.Family, Source: r.Source, Action: r.Action}
	}
	return e
}

func (m SiteManager) ManagementFirewallCheck(ctx context.Context, in management.FirewallInput) error {
	return firewallRefusal(m.firewall().Check(ctx, firewallEdit(in)))
}

func (m SiteManager) ManagementFirewallChange(ctx context.Context, in management.FirewallInput) error {
	_, err := m.firewall().Change(ctx, firewallEdit(in))
	return firewallRefusal(err)
}

func (m SiteManager) ManagementFirewallSettle(ctx context.Context, keep bool) error {
	return firewallRefusal(m.firewall().Settle(ctx, keep))
}

func (m SiteManager) ManagementFirewallUndone() (time.Time, bool) { return m.firewall().Undone() }

// ErrFirewallWarning is a server that could not take a change back. Nothing is
// closed yet, so it is only a warning.
var ErrFirewallWarning = errors.New("firewall changes that could close SSH are refused")

// firewallHealth looks for the unit that takes a change back.
func firewallHealth(installed error) Check {
	c := Check{Name: "Firewall changes that undo themselves"}
	if installed != nil {
		c.Err = errors.Join(ErrFirewallWarning, errors.New("install keelstead-firewall-undo.service and keelstead-firewall-undo.timer"))
	}
	return c
}

var restartUnits = map[string]string{"agent": "keelstead-agent.service", "api": "keelstead-api.service", "sftp": sftp.Unit}

// serviceControl runs systemctl. Tests replace it.
var serviceControl = func(ctx context.Context, args ...string) error {
	return helper.Command(ctx, "/usr/bin/systemctl", args...).Run()
}

func (m SiteManager) ManagementRestartCheck(ctx context.Context, service string) error {
	if restartUnits[service] == "" {
		return agent.Refusal("invalid")
	}
	if service == "sftp" && !m.transferUsed(ctx) {
		return agent.Refusal("service_missing")
	}
	return nil
}

// ManagementRestart restarts one of Keelstead's own services. The agent cannot
// wait for its own end, so systemd does that alone.
func (m SiteManager) ManagementRestart(ctx context.Context, service string) error {
	unit := restartUnits[service]
	if unit == "" {
		return agent.Refusal("invalid")
	}
	if service == "agent" {
		if err := serviceControl(ctx, "--no-block", "restart", unit); err != nil {
			return errors.Join(agent.Refusal("restart_failed"), err)
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	err := serviceControl(ctx, "restart", unit)
	if err == nil {
		err = serviceControl(ctx, "is-active", "--quiet", unit)
	}
	if err != nil {
		return errors.Join(agent.Refusal("restart_failed"), err)
	}
	return nil
}
