// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func processName(s site.Site, p site.Process) string { return "keelstead-" + s.ID + "-" + p.Role }

func processOptions(s site.Site, p site.Process, env site.Environment, bridge string) client.ContainerCreateOptions {
	s.Candidate = s.Active
	opts := commandOptions(s, env, p.Args)
	opts.Name = processName(s, p)
	opts.Config.Labels["dev.keelstead.role"] = p.Role
	opts.Config.Labels["dev.keelstead.generation"] = p.Generation
	opts.Config.StopSignal = "SIGTERM"
	opts.Config.StopTimeout = &p.GraceSeconds
	opts.HostConfig.NetworkMode = container.NetworkMode(bridge)
	opts.HostConfig.RestartPolicy.Name = container.RestartPolicyUnlessStopped
	return opts
}

func processState(s site.Site, p site.Process, c container.InspectResponse) (string, error) {
	s.Candidate = s.Active
	if c.ID == "" || strings.TrimPrefix(c.Name, "/") != processName(s, p) || c.Config == nil || c.State == nil || c.HostConfig == nil ||
		!owned(s, c.Config.Labels) || c.Config.Labels["dev.keelstead.role"] != p.Role || c.Config.Labels["dev.keelstead.generation"] != p.Generation ||
		c.Config.Image != s.Active.Image || c.Image == "" || c.Image != s.Active.ImageID || c.HostConfig.PublishAllPorts || len(c.HostConfig.PortBindings) != 0 ||
		!slices.Equal(c.Config.Entrypoint, p.Args[:1]) || !slices.Equal(c.Config.Cmd, p.Args[1:]) {
		return "", errors.New("production process identity or configuration mismatch")
	}
	switch {
	case c.State.Paused || c.State.Dead:
		return "", errors.New("production process is paused or dead")
	case c.State.Restarting:
		return "restarting", nil
	case c.State.Running:
		return "running", nil
	case c.State.Status == "created" || c.State.Status == "exited":
		return "stopped", nil
	default:
		return "", errors.New("unknown production process state")
	}
}

// Docker serializes creates under the stable name. Check the role label
// too, including stopped containers which could be restarted after a rename.
func schedulerSlot(items []container.Summary, s site.Site, expected string) error {
	found := false
	for _, c := range items {
		if c.Labels["dev.keelstead.site"] != s.ID || c.Labels["dev.keelstead.role"] != "scheduler" {
			continue
		}
		if c.ID == "" || c.ID != expected || found {
			return errors.New("conflicting scheduler container; inspect ownership before retrying")
		}
		found = true
	}
	if expected != "" && !found {
		return errors.New("scheduler ownership changed during inspection")
	}
	return nil
}

func (d *Docker) process(ctx context.Context, s site.Site, p site.Process) (string, string, error) {
	if !s.CanRunProcesses() || p.Validate() != nil || p.Generation == "" {
		return "", "", errors.New("invalid production process")
	}
	r, err := d.api.ContainerInspect(ctx, processName(s, p), client.ContainerInspectOptions{})
	missing := errdefs.IsNotFound(err)
	if err != nil && !missing {
		return "", "", errors.New("cannot inspect production process")
	}
	if p.Role == "scheduler" {
		list, e := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", "dev.keelstead.role=scheduler")})
		if e != nil {
			return "", "", errors.New("cannot verify exclusive scheduler ownership")
		}
		if e = schedulerSlot(list.Items, s, r.Container.ID); e != nil {
			return "", "", e
		}
	}
	if missing {
		return "", "missing", nil
	}
	state, err := processState(s, p, r.Container)
	return r.Container.ID, state, err
}

func (d *Docker) InspectProcess(ctx context.Context, s site.Site, p site.Process) (string, error) {
	_, state, err := d.process(ctx, s, p)
	return state, err
}

// Bound the CLI wait, never ask Docker to force-kill an in-flight job.
// Only remove an inspected immutable ID, with Docker's running check intact.
func (d *Docker) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	id, state, err := d.process(ctx, s, p)
	if err != nil || state == "missing" {
		return err
	}
	if state != "stopped" {
		forever := -1
		if _, err = d.api.ContainerStop(ctx, id, client.ContainerStopOptions{Signal: "SIGTERM", Timeout: &forever}); err != nil && !errdefs.IsNotFound(err) {
			return errors.New("graceful stop incomplete")
		}
	}
	if _, err = d.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return errors.New("could not remove stopped process")
	}
	state, err = d.InspectProcess(ctx, s, p)
	if err != nil || state != "missing" {
		return errors.New("cannot confirm process retirement")
	}
	return nil
}

func (d *Docker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	if s.Stopped || !p.Enabled || p.Draining || s.Allows(s.Active.Image) != nil {
		return errors.New("inactive production process")
	}
	_, state, err := d.process(ctx, s, p)
	if err != nil {
		return err
	}
	if state != "missing" {
		return errors.New("process slot is occupied")
	}
	if err = d.checkMemory(ctx, s); err != nil {
		return err
	}
	s.Candidate = s.Active
	n, err := d.api.NetworkInspect(ctx, name(s), client.NetworkInspectOptions{})
	bridge, e := bridgeName(s)
	if e != nil || err != nil || n.Network.ID == "" || n.Network.Driver != "bridge" || !owned(s, n.Network.Labels) || n.Network.Options["com.docker.network.bridge.name"] != bridge {
		return errors.New("cannot verify production bridge")
	}
	r, err := d.api.ContainerCreate(ctx, processOptions(s, p, env, n.Network.ID))
	if err != nil || r.ID == "" || len(r.Warnings) != 0 {
		return errors.New("cannot create production process")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil || id != r.ID || state != "stopped" {
		return errors.New("cannot verify new process")
	}
	if _, err = d.api.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return errors.New("cannot start production process")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
	}
	id, state, err = d.process(ctx, s, p)
	if err != nil || id != r.ID || state != "running" {
		return errors.New("production process did not stay running")
	}
	return nil
}

// ForceWorker is only reachable on an explicit confirmed request. Reinspect
// the immutable Docker ID after review, never remove by slot name.
func (d *Docker) WorkerID(ctx context.Context, s site.Site, p site.Process) (string, error) {
	if p.Role != "worker" || !p.Draining {
		return "", errors.New("expected a draining worker")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil {
		return "", err
	}
	if state != "running" && state != "restarting" {
		return "", errors.New("worker no longer running; reconcile instead")
	}
	return id, nil
}
func (d *Docker) ForceWorker(ctx context.Context, s site.Site, p site.Process, expected string) error {
	id, err := d.WorkerID(ctx, s, p)
	if err != nil || id == "" || id != expected {
		return errors.New("draining worker identity changed")
	}
	if _, err = d.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil {
		return errors.New("forced worker removal incomplete; inspect status")
	}
	_, state, err := d.process(ctx, s, p)
	if err != nil || state != "missing" {
		return errors.New("cannot confirm forced retirement")
	}
	return nil
}
