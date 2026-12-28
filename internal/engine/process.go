// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func processName(s site.Site, p site.Process) string {
	return p.ContainerName(s)
}

func processOptions(s site.Site, p site.Process, env site.Environment, bridge string) client.ContainerCreateOptions {
	s.Candidate = s.Active
	opts := commandOptions(s, env, p.Args)
	opts.Name = processName(s, p)
	opts.Config.Labels["dev.keelstead.role"] = p.Role
	opts.Config.Labels["dev.keelstead.generation"] = p.Generation
	if p.GroupID != "" && !p.Legacy {
		opts.Config.Labels["dev.keelstead.group"] = p.GroupID
		opts.Config.Labels["dev.keelstead.slot"] = strconv.Itoa(p.Slot)
	}
	if p.LaravelScheduler() {
		opts.HostConfig.Init = new(true)
	}
	opts.Config.StopSignal = "SIGTERM"
	opts.Config.StopTimeout = &p.GraceSeconds
	opts.HostConfig.NetworkMode = container.NetworkMode(bridge)
	opts.HostConfig.RestartPolicy.Name = container.RestartPolicyUnlessStopped
	return opts
}

var errPausedProcess = errors.New("production process is paused")

func processState(s site.Site, p site.Process, c container.InspectResponse) (string, error) {
	s.Candidate = s.Active
	if c.ID == "" || strings.TrimPrefix(c.Name, "/") != processName(s, p) || c.Config == nil || c.State == nil || c.HostConfig == nil ||
		!owned(s, c.Config.Labels) || c.Config.Labels["dev.keelstead.role"] != p.Role || c.Config.Labels["dev.keelstead.generation"] != p.Generation ||
		c.Config.Image != s.Active.Image || c.Image == "" || c.Image != s.Active.ImageID || c.HostConfig.PublishAllPorts || len(c.HostConfig.PortBindings) != 0 ||
		!slices.Equal(c.Config.Entrypoint, p.Args[:1]) || !slices.Equal(c.Config.Cmd, p.Args[1:]) {
		return "", errors.New("production process identity or configuration mismatch")
	}
	if err := verifyContents(s, c); err != nil {
		return "", err
	}
	if p.ContainerID != "" && (c.ID != p.ContainerID || p.DeploymentID != s.Active.ID) {
		return "", errors.New("worker container binding changed")
	}
	group, slot := c.Config.Labels["dev.keelstead.group"], c.Config.Labels["dev.keelstead.slot"]
	if p.GroupID != "" && !p.Legacy {
		if group != p.GroupID || slot != strconv.Itoa(p.Slot) {
			return "", errors.New("worker group or slot mismatch")
		}
	} else if group != "" || slot != "" {
		return "", errors.New("unexpected grouped process")
	}

	switch {
	case c.State.Paused && !c.State.Dead:
		return "", errPausedProcess
	case c.State.Dead:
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
func processSlot(items []container.Summary, s site.Site, p site.Process, expected string) error {
	role := p.Role
	found := false
	for _, c := range items {
		if c.Labels["dev.keelstead.site"] != s.ID || c.Labels["dev.keelstead.role"] != role {
			continue
		}
		if c.ID != "" && c.ID != expected && role == "worker" && len(c.Names) == 1 {
			name := strings.TrimPrefix(c.Names[0], "/")
			peer, ok := p.Peers[name]
			// A legacy name can remain in the snapshot while this slot
			// moves to its new name. It must never count as a sibling.
			if ok && (peer.GroupID != p.GroupID || peer.Slot != p.Slot) && matchesPeer(c, s, peer) {
				continue
			}
		}
		if c.ID == "" || c.ID != expected || found {
			return fmt.Errorf("conflicting %s container %q; inspect ownership before retrying", role, c.ID)
		}
		found = true
	}
	if expected != "" && !found {
		return fmt.Errorf("%s ownership changed during inspection", role)
	}
	return nil
}

func matchesPeer(c container.Summary, s site.Site, peer site.WorkerIdentity) bool {
	s.Candidate = s.Active
	if !owned(s, c.Labels) || peer.ContainerID != "" && c.ID != peer.ContainerID || c.Labels["dev.keelstead.generation"] != peer.Generation {
		return false
	}
	group, slot := c.Labels["dev.keelstead.group"], c.Labels["dev.keelstead.slot"]
	if peer.Legacy {
		return group == "" && slot == ""
	}
	return group == peer.GroupID && slot == strconv.Itoa(peer.Slot)
}

func (d *Docker) checkProcessSlot(ctx context.Context, s site.Site, p site.Process, id string) error {
	role := p.Role
	filters := make(client.Filters).Add("label", "dev.keelstead.role="+role).Add("label", "dev.keelstead.site="+s.ID)
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return fmt.Errorf("cannot verify %s ownership", role)
	}
	return processSlot(list.Items, s, p, id)
}

func (d *Docker) CheckNoWorker(ctx context.Context, s site.Site) error {
	return d.checkProcessSlot(ctx, s, site.Process{Role: "worker"}, "")
}

func (d *Docker) RunningWorker(ctx context.Context, s site.Site, p site.Process) (string, error) {
	id, state, err := d.process(ctx, s, p)
	if err != nil {
		return "", err
	}
	if state != "running" {
		return "", errors.New("worker no longer running")
	}
	return id, nil
}

func (d *Docker) process(ctx context.Context, s site.Site, p site.Process) (string, string, error) {
	return d.inspectProcess(ctx, s, p, false)
}

// InspectProcessHealth adds restart history only for doctor. A warning must
// never cause reconciliation to stop or replace a running process.
func (d *Docker) InspectProcessHealth(ctx context.Context, s site.Site, p site.Process) (string, error) {
	_, state, err := d.inspectProcess(ctx, s, p, true)
	if errors.Is(err, errPausedProcess) {
		return "paused", nil
	}
	return state, err
}

func (d *Docker) inspectProcess(ctx context.Context, s site.Site, p site.Process, health bool) (string, string, error) {
	if !s.CanRunProcesses() || p.Validate() != nil || p.Generation == "" {
		return "", "", errors.New("invalid production process")
	}
	r, err := d.api.ContainerInspect(ctx, processName(s, p), client.ContainerInspectOptions{})
	missing := errdefs.IsNotFound(err)
	if err != nil && !missing {
		return "", "", errors.New("cannot inspect production process")
	}
	if err = d.checkProcessSlot(ctx, s, p, r.Container.ID); err != nil {
		return "", "", err
	}
	if missing {
		return "", "missing", nil
	}
	state, err := processState(s, p, r.Container)
	if health && err == nil && state == "running" && r.Container.RestartCount >= 2 {
		state, err = d.restartHealth(ctx, r.Container, time.Now().UTC())
	}
	return r.Container.ID, state, err
}

const restartWindow = 2 * time.Minute

func (d *Docker) restartHealth(ctx context.Context, c container.InspectResponse, now time.Time) (string, error) {
	since := now.Add(-restartWindow)
	started, err := time.Parse(time.RFC3339Nano, c.State.StartedAt)
	if err != nil || started.IsZero() || started.After(now) {
		return "", errors.New("invalid process start time")
	}
	if !started.After(since) {
		return "running", nil
	}

	// RestartCount is cumulative. For older containers confirm two exits in
	// the window so one isolated restart after months of uptime stays healthy.
	const warning = "repeated restarts within two minutes"
	if created, err := time.Parse(time.RFC3339Nano, c.Created); err == nil && created.After(since) && !created.After(started) {
		return warning, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := d.api.Events(ctx, client.EventsListOptions{
		Since: since.Format(time.RFC3339Nano), Until: now.Format(time.RFC3339Nano),
		Filters: make(client.Filters).Add("type", "container").Add("container", c.ID).Add("event", "die"),
	})
	var first int64
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case err := <-stream.Err:
			if !errors.Is(err, io.EOF) || first == 0 {
				return "recent restart history unavailable", nil
			}
			return "running", nil
		case event := <-stream.Messages:
			if event.Actor.ID != c.ID || event.Action != events.ActionDie || event.Type != events.ContainerEventType || event.TimeNano <= since.UnixNano() || event.TimeNano > now.UnixNano() {
				continue
			}
			if first != 0 && event.TimeNano != first {
				return warning, nil
			}
			first = event.TimeNano
		}
	}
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
	if p.LaravelScheduler() && state != "stopped" {
		if err = d.drainLaravel(ctx, id); err != nil {
			return err
		}
	} else if state != "stopped" {
		forever := -1
		if _, err = d.api.ContainerStop(ctx, id, client.ContainerStopOptions{Signal: "SIGTERM", Timeout: &forever}); err != nil && !errdefs.IsNotFound(err) {
			return errors.New("graceful stop incomplete")
		}
	}
	return d.removeStoppedProcess(ctx, s, p, id)
}

// Force preview may finish a graceful drain, but must never signal a
// restarted worker. Docker refuses a non-forced removal if it is running.
func (d *Docker) RemoveExitedWorker(ctx context.Context, s site.Site, p site.Process) error {
	if p.Role != "worker" || !p.Draining {
		return errors.New("expected a draining worker")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil || state == "missing" {
		return err
	}
	if state != "stopped" {
		return errors.New("worker state changed; repeat --check")
	}
	return d.removeStoppedProcess(ctx, s, p, id)
}

func (d *Docker) removeStoppedProcess(ctx context.Context, s site.Site, p site.Process, id string) error {
	if _, err := d.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return errors.New("could not remove stopped process")
	}
	state, err := d.InspectProcess(ctx, s, p)
	if err != nil || state != "missing" {
		return errors.New("cannot confirm process retirement")
	}
	return nil
}

// WorkerStarts belongs to one writer pass. Creates are serial so peer
// identities remain authoritative. Overlap only the observation windows,
// reserving each unobserved start's full limit until its window elapses.
type WorkerStarts struct {
	until   time.Time
	pending int64
}

func (b *WorkerStarts) Record(limitMiB int64) {
	b.pending += limitMiB
	b.until = time.Now().Add(time.Second)
}

func (b *WorkerStarts) Wait(ctx context.Context) error {
	if wait := time.Until(b.until); wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	b.pending = 0
	return nil
}

func (b *WorkerStarts) admit(ctx context.Context, s site.Site) error {
	if b == nil || b.pending == 0 {
		return checkAvailable(s)
	}
	if time.Now().Before(b.until) {
		err := checkAvailableWithPending(s, b.pending)
		if !errors.Is(err, ErrInsufficientMemory) {
			return err
		}
	}
	// Tight hosts can still start one at a time.
	if err := b.Wait(ctx); err != nil {
		return err
	}
	return checkAvailable(s)
}

func (d *Docker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	return d.startProcess(ctx, s, p, env, nil)
}

// The caller binds each running worker immediately, then waits once
// and re-inspects every bound ID before resuming the scheduler.
func (d *Docker) StartWorker(ctx context.Context, s site.Site, p site.Process, env site.Environment, b *WorkerStarts) error {
	if p.Role != "worker" || p.GroupID == "" || b == nil {
		return errors.New("expected a grouped worker")
	}
	return d.startProcess(ctx, s, p, env, b)
}

func (d *Docker) startProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment, b *WorkerStarts) error {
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
	n, err := d.productionBridge(ctx, s)
	if err != nil {
		return err
	}
	opts, dir, err := d.workerOptions(ctx, s, p, env, n.ID)
	if err != nil {
		return err
	}
	r, err := d.api.ContainerCreate(ctx, opts)
	if err != nil || r.ID == "" || len(r.Warnings) != 0 {
		return containerError(err, "cannot create production process")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil || id != r.ID || state != "stopped" {
		if errors.Is(err, ErrContents) {
			return err
		}
		return errors.New("cannot verify new process")
	}
	if err = d.verifyCommandFolder(ctx, id, dir); err != nil {
		return err
	}
	if err := b.admit(ctx, s); err != nil {
		return err
	}

	if _, err = d.api.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return containerError(err, "cannot start production process")
	}
	if b != nil {
		b.Record(s.MemoryLimit())
	} else {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	id, state, err = d.process(ctx, s, p)
	if err != nil || id != r.ID || state != "running" {
		return errors.New("production process did not stay running")
	}
	if p.LaravelScheduler() {
		_, err = d.schedulerInit(ctx, id)
		return err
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
		return "", errors.New("worker state changed; repeat --check")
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
