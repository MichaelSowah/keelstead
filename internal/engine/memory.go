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

func (d *Docker) checkMemory(ctx context.Context, s site.Site) error {
	if err := s.ValidateMemory(s.MemoryLimit()); err != nil {
		return err
	}
	b, err := os.ReadFile("/proc/meminfo")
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

// MemAvailable already accounts for the live application's resident pages.
// Also require room in physical RAM for both limits and host overhead.
func capacity(info string, active, next int64) error {
	var total, avail int64
	for line := range strings.Lines(info) {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d kB", &total)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			fmt.Sscanf(line, "MemAvailable: %d kB", &avail)
		}
	}
	const reserve = 256
	if total/1024 < active+next+reserve || avail/1024 < next+reserve {
		return errors.New("insufficient host memory for overlapping containers and 256 MiB reserve")
	}
	return nil
}
