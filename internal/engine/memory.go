// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/client"
)

// A variable, so that tests also run where Linux does not.
var meminfo = "/proc/meminfo"

func (d *Docker) checkMemory(ctx context.Context, s site.Site) error {
	if err := s.ValidateMemory(s.MemoryLimit()); err != nil {
		return err
	}
	b, err := os.ReadFile(meminfo)
	if err != nil {
		return err
	}
	var active int64
	if s.Active.ContainerID != "" && !s.Stopped {
		r, err := d.api.ContainerInspect(ctx, s.Active.ContainerID, client.ContainerInspectOptions{})
		// A deleted active container consumes no RAM. It must not prevent
		// a replacement that repairs the missing backend.
		if errdefs.IsNotFound(err) {
			return capacity(string(b), 0, s.MemoryLimit())
		}
		if err != nil || r.Container.HostConfig == nil {
			return errors.New("cannot determine existing memory budget")
		}
		active = r.Container.HostConfig.Memory >> 20
	}
	return capacity(string(b), active, s.MemoryLimit())
}

var ErrInsufficientMemory = errors.New("insufficient host memory")

// MemoryError says how much memory had to be free on this server, and how
// much was. Both include nothing of what already runs.
type MemoryError struct{ Needed, Free int64 }

func (e *MemoryError) Error() string {
	return fmt.Sprintf("%v: %d MiB needed with 256 MiB reserve, %d MiB free", ErrInsufficientMemory, e.Needed, e.Free)
}
func (e *MemoryError) Unwrap() error { return ErrInsufficientMemory }

// MemAvailable already accounts for the live application's resident pages.
// Also require room in physical RAM for both limits and host overhead.
func capacity(info string, active, next int64) error {
	total, avail := memoryMiB(info)
	if total < active+next+reserve || avail < next+reserve {
		// Never call memory free that the limit of the running container covers.
		return &MemoryError{next + reserve, max(0, min(avail, total-active))}
	}
	return nil
}

// MemoryReserve stays free for the server itself, in MiB.
const MemoryReserve = reserve

const reserve int64 = 256

func memoryMiB(info string) (int64, int64) {
	var total, avail int64
	for line := range strings.Lines(info) {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d kB", &total)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			fmt.Sscanf(line, "MemAvailable: %d kB", &avail)
		}
	}
	return total / 1024, avail / 1024
}

// Recheck available RAM immediately before start, including retries of
// containers created earlier. Also reserve starts still in their probe window.
func checkAvailable(s site.Site) error { return checkAvailableWithPending(s, 0) }

func checkAvailableWithPending(s site.Site, pending int64) error {
	data, err := os.ReadFile(meminfo)
	if err != nil {
		return err
	}
	_, available := memoryMiB(string(data))
	return availableForStart(available, s.MemoryLimit(), pending)
}

func availableForStart(available, limit, pending int64) error {
	if available < limit+pending+reserve {
		return &MemoryError{limit + pending + reserve, available}
	}
	return nil
}

// CheckCapacity is for increases in desired background capacity. Existing
// deployments and repairs continue using the per-start checks above.
func (d *Docker) CheckCapacity(ctx context.Context, server string, desired map[string]int64, extra int64) error {
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).Add("label", "dev.keelstead.server="+server)})
	if err != nil {
		return errors.New("cannot list managed memory limits")
	}
	actual := make(map[string]int64, len(list.Items))
	for _, c := range list.Items {
		r, e := d.api.ContainerInspect(ctx, c.ID, client.ContainerInspectOptions{})
		if errdefs.IsNotFound(e) {
			continue
		}
		if e != nil || r.Container.HostConfig == nil || r.Container.Name == "" || r.Container.HostConfig.Memory <= 0 {
			return errors.New("cannot verify managed memory limits")
		}
		actual[strings.TrimPrefix(r.Container.Name, "/")] = (r.Container.HostConfig.Memory-1)/(1<<20) + 1
	}
	b, err := os.ReadFile(meminfo)
	if err != nil {
		return err
	}
	return checkCapacity(string(b), desired, actual, extra)
}

var ErrOvercommit = errors.New("managed container limits exceed host memory")

func checkCapacity(info string, desired, actual map[string]int64, extra int64) error {
	total, avail := memoryMiB(info)
	required := reserve + extra
	for name, limit := range desired {
		required += max(limit, actual[name])
	}
	for name, limit := range actual {
		if _, ok := desired[name]; !ok {
			required += limit
		}
	}
	if required > total {
		return fmt.Errorf("%w: need %d MiB including reserve, have %d MiB", ErrOvercommit, required, total)
	}
	if avail < extra+reserve {
		return errors.New("insufficient available memory for additional processes and 256 MiB reserve")
	}
	return nil
}
