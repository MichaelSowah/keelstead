// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"github.com/containerd/errdefs"
	"io"
	"strconv"
	"strings"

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

func (d *Docker) Command(ctx context.Context, s site.Site, env site.Environment, args []string, out io.Writer) (int, error) {
	if len(args) == 0 || args[0] == "" || s.Allows(s.Candidate.Image) != nil {
		return -1, errors.New("invalid application command")
	}
	if err := d.checkMemory(ctx, s); err != nil {
		return -1, err
	}
	result, err := d.api.ContainerCreate(ctx, commandOptions(s, env, args))
	if err != nil || result.ID == "" || len(result.Warnings) != 0 {
		return -1, errors.New("cannot create one-off container")
	}
	s.Candidate.ContainerID = result.ID
	inspected, err := d.api.ContainerInspect(ctx, result.ID, client.ContainerInspectOptions{})
	c := inspected.Container
	if err != nil || c.Config == nil || !owned(s, c.Config.Labels) || c.Image != s.Candidate.ImageID || c.ID != result.ID {
		return -1, errors.New("unexpected one-off identity")
	}
	if err = d.Start(ctx, s); err != nil {
		return -1, errors.New("cannot start one-off command")
	}
	wait := d.api.ContainerWait(ctx, result.ID, client.ContainerWaitOptions{})
	select {
	case <-ctx.Done():
		return -1, ctx.Err()
	case <-wait.Error:
		return -1, errors.New("could not determine exit status")
	case result, ok := <-wait.Result:
		if !ok || result.Error != nil || result.StatusCode < 0 || result.StatusCode > 255 {
			return -1, errors.New("invalid application exit status")
		}
		status := int(result.StatusCode)
		stream, err := d.api.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(site.MaxTail)})
		if err != nil {
			return status, errors.New("cannot read application output")
		}
		defer stream.Close()
		return status, copyLogs(stream, out, env.Mask...)
	}
}

// CommandExit returns a terminal status, or -1 if no execution result exists.
// Errors (including a still-running process) prohibit cleanup.
func (d *Docker) CommandExit(ctx context.Context, s site.Site) (int, error) {
	result, err := d.api.ContainerInspect(ctx, name(s), client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return -1, nil
	}
	if err != nil {
		return -1, errors.New("cannot inspect one-off command")
	}
	return commandExit(s, result.Container)
}

func commandExit(s site.Site, c container.InspectResponse) (int, error) {
	if c.ID == "" || strings.TrimPrefix(c.Name, "/") != name(s) || c.Config == nil || !owned(s, c.Config.Labels) || c.HostConfig == nil || c.HostConfig.NetworkMode != "none" || c.State == nil {
		return -1, errors.New("cannot verify one-off container identity")
	}
	if c.State.Running || c.State.Paused || c.State.Restarting {
		return -1, errors.New("one-off command still running; reconcile after it exits")
	}
	if c.State.Status == "created" {
		return -1, nil
	}
	if c.State.Status != "exited" || c.State.ExitCode < 0 || c.State.ExitCode > 255 {
		return -1, errors.New("unknown one-off container state")
	}
	return c.State.ExitCode, nil
}
