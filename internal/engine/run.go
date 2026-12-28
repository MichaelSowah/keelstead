// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// A one-off never shares the live container, network or published ports.
func commandOptions(s site.Site, env site.Environment, args []string) client.ContainerCreateOptions {
	opts := createOptions(s, "none", "")
	opts.Config.ExposedPorts = nil
	opts.HostConfig.PortBindings = nil
	opts.HostConfig.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyDisabled}
	opts.Config.Entrypoint = []string{args[0]}
	opts.Config.Cmd = append([]string{}, args[1:]...)
	applyEnvironment(&opts, env)
	return opts
}

func verifyCommand(s site.Site, c container.InspectResponse) error { return verifyRun(s, c, "none") }

// A command joins no network, or only the bridge of its version. Verify this
// instead of applying the web container's bridge check.
func verifyRun(s site.Site, c container.InspectResponse, bridge string) error {
	if c.Config == nil || !owned(s, c.Config.Labels) || c.Image != s.Candidate.ImageID || c.ID == "" || c.ID != s.Candidate.ContainerID ||
		c.HostConfig == nil || string(c.HostConfig.NetworkMode) != bridge || c.HostConfig.PublishAllPorts || len(c.HostConfig.PortBindings) != 0 {
		return errors.New("unexpected one-off identity or network")
	}
	resolvers := c.HostConfig.DNS
	if s.Isolated() && bridge != "none" {
		if len(resolvers) != 1 || resolvers[0] != loopback {
			return errors.New("unexpected staging resolver")
		}
	} else if len(resolvers) != 0 {
		return errors.New("unexpected one-off resolver")
	}
	if err := s.VerifyIntegrations(c.Config.Env); err != nil {
		return err
	}
	if err := verifyContents(s, c); err != nil {
		return err
	}
	if c.NetworkSettings != nil {
		if len(c.NetworkSettings.Networks) > 1 {
			return errors.New("unexpected one-off network attachment")
		}
		for name, ep := range c.NetworkSettings.Networks {
			if bridge == "none" && name != "none" || bridge != "none" && ep != nil && ep.NetworkID != "" && ep.NetworkID != bridge {
				return errors.New("unexpected one-off network attachment")
			}
		}
	}
	return nil
}

// Command runs one command without a network and waits for its end, at most 15
// minutes. The open record of the caller has the ID of the candidate. It
// returns -1 if the caller must ask CommandExit.
func (d *Docker) Command(ctx context.Context, s site.Site, env site.Environment, args []string, out io.Writer) (int, error) {
	run := CommandRun{ID: s.Candidate.ID, Use: "run", Args: args, Limit: runLimit}
	if err := d.StartCommand(ctx, s, env, run); err != nil {
		if errors.Is(err, ErrProgramMissing) {
			return notFound, err
		}
		return -1, err
	}
	r, err := d.WaitCommand(ctx, s, run)
	if err != nil {
		return -1, err
	}
	if r.State != CommandDone {
		return -1, errors.New("could not determine exit status")
	}
	// The output matters most after a command that was too slow.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	err = d.commandLogs(ctx, name(run.own(s)), strconv.Itoa(site.MaxTail), out, env.Mask)
	if r.TimedOut {
		err = errors.Join(ErrCommandLimit, err)
	}
	return r.Status(), err
}

// CommandExit returns a terminal status, or -1 if no execution result exists.
// It stops a command whose limit is over. Errors (including a still-running
// process) prohibit cleanup.
func (d *Docker) CommandExit(ctx context.Context, s site.Site) (int, error) {
	run := CommandRun{ID: s.Candidate.ID}
	c, r, err := d.command(ctx, s, run)
	if err != nil {
		return -1, err
	}
	if r.State == CommandMissing {
		return -1, nil
	}
	if limit := commandLimit(c); r.State == CommandRunning && limit > 0 && !r.Started.IsZero() && time.Since(r.Started) >= limit {
		if _, err = d.StopCommand(ctx, s, run); err != nil {
			return -1, err
		}
		if c, _, err = d.command(ctx, s, run); err != nil {
			return -1, err
		}
	}
	return commandExit(s, c)
}

func commandExit(s site.Site, c container.InspectResponse) (int, error) {
	if c.ID == "" || strings.TrimPrefix(c.Name, "/") != name(s) || c.Config == nil || !owned(s, c.Config.Labels) || c.HostConfig == nil || c.HostConfig.NetworkMode != "none" || c.State == nil {
		return -1, errCommandOwner
	}
	r, err := commandResult(c)
	if err != nil {
		return -1, err
	}
	if r.State == CommandRunning {
		return -1, errors.New("one-off command still running; reconcile after it exits")
	}
	return r.Status(), nil
}
