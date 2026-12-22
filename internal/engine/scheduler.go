// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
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

// Only schedulers created without the init are eligible for recovery.
// Matching the labels or a reusable name alone is never sufficient.
func (d *Docker) LegacySchedulerID(ctx context.Context, s site.Site, p site.Process) (string, error) {
	if !p.LaravelScheduler() {
		return "", errors.New("expected a legacy Laravel scheduler")
	}
	id, state, err := d.process(ctx, s, p)
	if err != nil {
		return "", err
	}
	if state != "running" {
		return "", errors.New("no running scheduler to replace")
	}
	if _, err = d.schedulerInit(ctx, id); !errors.Is(err, ErrLegacyScheduler) {
		if err != nil {
			return "", err
		}
		return "", errors.New("scheduler already has an init; wait for a graceful drain")
	}
	return id, nil
}

func (d *Docker) ForceScheduler(ctx context.Context, s site.Site, p site.Process, expected string) error {
	id, err := d.LegacySchedulerID(ctx, s, p)
	if err != nil || id == "" || id != expected {
		return errors.New("legacy scheduler identity changed")
	}
	if _, err = d.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil {
		return errors.New("forced scheduler removal incomplete; inspect status")
	}
	if _, state, e := d.process(ctx, s, p); e != nil || state != "missing" {
		return errors.New("cannot confirm forced scheduler removal")
	}
	return nil
}
