// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"

	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

var ErrLegacyScheduler = errors.New("Laravel scheduler has no init; review site scheduler DOMAIN --force --check before replacement")
var errSchedulerInspection = errors.New("cannot verify idle Laravel scheduler")

func (d *Docker) schedulerInit(ctx context.Context, id string) (int, error) {
	r, err := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	c := r.Container
	if err != nil || c.ID != id || c.HostConfig == nil || c.State == nil || !c.State.Running || c.State.Pid <= 1 || c.State.Restarting || c.State.Paused {
		return 0, errSchedulerInspection
	}
	if c.HostConfig.Init == nil || !*c.HostConfig.Init {
		return 0, ErrLegacyScheduler
	}
	return c.State.Pid, nil
}

// A background task can be reparented to init. Count the entire container,
// not just schedule:run or the immediate children of schedule:work.
func schedulerChild(top client.ContainerTopResult, init int) (int, error) {
	if !slices.Equal(top.Titles, []string{"PID", "PPID"}) || len(top.Processes) < 2 {
		return 0, errSchedulerInspection
	}
	found, child := false, 0
	for _, row := range top.Processes {
		if len(row) != 2 {
			return 0, errSchedulerInspection
		}
		pid, e := strconv.Atoi(row[0])
		parent, f := strconv.Atoi(row[1])
		if e != nil || f != nil || pid <= 1 || parent < 0 || pid == parent {
			return 0, errSchedulerInspection
		}
		if pid == init {
			found = true
		} else if parent == init {
			child = pid
		}
	}
	if !found {
		return 0, errSchedulerInspection
	}
	if len(top.Processes) > 2 {
		return 0, nil
	}
	if child == 0 {
		return 0, errSchedulerInspection
	}
	return child, nil
}

func (d *Docker) idleScheduler(ctx context.Context, id string, init int) (int, error) {
	top, err := d.api.ContainerTop(ctx, id, client.ContainerTopOptions{Arguments: []string{"-eo", "pid,ppid"}})
	if err != nil {
		return 0, errSchedulerInspection
	}
	return schedulerChild(top, init)
}

type SchedulerProcess struct {
	PID        int
	Executable string
}

type SchedulerReview struct {
	ID               string
	Legacy, Draining bool
	Processes        []SchedulerProcess
}

var errSchedulerGone = errors.New("scheduler no longer running or changed; run keelstead site reconcile and check scheduler status")

// Check ownership and eligibility again immediately before removal. A
// pending drain may belong to a deployment or to a disable request.
func (d *Docker) forceTarget(ctx context.Context, s site.Site, p site.Process) (SchedulerReview, error) {
	if !p.LaravelScheduler() {
		return SchedulerReview{}, errors.New("expected a Laravel scheduler")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil {
		return SchedulerReview{}, err
	}
	if id == "" || state != "running" {
		return SchedulerReview{}, errSchedulerGone
	}
	_, err = d.schedulerInit(ctx, id)
	legacy := errors.Is(err, ErrLegacyScheduler)
	if !legacy {
		if err != nil {
			return SchedulerReview{}, errSchedulerGone
		}
		if !p.Draining {
			return SchedulerReview{}, errors.New("no pending scheduler drain; disable the scheduler or retry the operation first")
		}
	}
	return SchedulerReview{ID: id, Legacy: legacy, Draining: p.Draining}, nil
}

var safeExecutable = regexp.MustCompile(`^[a-zA-Z0-9_.+-]+$`)

func schedulerProcesses(top client.ContainerTopResult) ([]SchedulerProcess, error) {
	if !slices.Equal(top.Titles, []string{"PID", "COMMAND"}) || len(top.Processes) == 0 {
		return nil, errSchedulerInspection
	}
	list := make([]SchedulerProcess, 0, len(top.Processes))
	for _, row := range top.Processes {
		if len(row) != 2 {
			return nil, errSchedulerInspection
		}
		pid, err := strconv.Atoi(row[0])
		if err != nil || pid <= 1 {
			return nil, errSchedulerInspection
		}
		// Even comm is controlled by the process. Never pass terminal escapes through.
		name := row[1]
		if !safeExecutable.MatchString(name) {
			name = "[unavailable]"
		}
		list = append(list, SchedulerProcess{pid, name})
	}
	return list, nil
}

func (d *Docker) ReviewScheduler(ctx context.Context, s site.Site, p site.Process) (SchedulerReview, error) {
	target, err := d.forceTarget(ctx, s, p)
	if err != nil {
		return SchedulerReview{}, err
	}
	// Request only comm, never args. The process snapshot is informational.
	top, err := d.api.ContainerTop(ctx, target.ID, client.ContainerTopOptions{Arguments: []string{"-eo", "pid,comm"}})
	if err != nil {
		return SchedulerReview{}, errors.New("cannot list scheduler processes; check status and run keelstead site reconcile")
	}
	target.Processes, err = schedulerProcesses(top)
	if err != nil {
		return SchedulerReview{}, errors.New("cannot verify scheduler process list")
	}
	return target, nil
}

func (d *Docker) ForceScheduler(ctx context.Context, s site.Site, p site.Process, expected string) error {
	target, err := d.forceTarget(ctx, s, p)
	if err != nil {
		return err
	}
	if target.ID != expected {
		return errSchedulerGone
	}
	if _, err = d.api.ContainerRemove(ctx, target.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
		return errors.New("forced scheduler removal incomplete; inspect status and run keelstead site reconcile")
	}
	if _, state, e := d.process(ctx, s, p); e != nil || state != "missing" {
		return errors.New("cannot confirm forced scheduler removal")
	}
	return nil
}
