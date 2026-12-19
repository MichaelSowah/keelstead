// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/moby/moby/client"
)

func overlapsTarget(source string, targets []string) bool {
	if !filepath.IsAbs(source) {
		return false
	}
	a := filepath.Clean(source) + "/"
	for _, target := range targets {
		b := filepath.Clean(target) + "/"
		if source == "/" || strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
			return true
		}
	}
	return false
}

// Include stopped containers. A bind of a parent can expose a target even
// when the container has no Keelstead labels.
func InspectRetired(ctx context.Context, id string, candidates, targets []string) ([]string, error) {
	d, err := Local()
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.inspectRetired(ctx, id, candidates, targets)
}

func (d *Docker) inspectRetired(ctx context.Context, id string, candidates, targets []string) ([]string, error) {
	containers, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	networks, err := d.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, err
	}
	matches := func(labels map[string]string) bool {
		return labels["dev.keelstead.site"] == id || slices.Contains(candidates, labels["dev.keelstead.candidate"])
	}
	var blockers []string
	for _, c := range containers.Items {
		found := matches(c.Labels)
		for _, n := range c.Names {
			found = found || strings.HasPrefix(n, "/keelstead-"+id+"-") || slices.Contains(candidates, strings.TrimPrefix(n, "/keelstead-"))
		}
		for _, mount := range c.Mounts {
			found = found || overlapsTarget(mount.Source, targets)
		}
		if found {
			blockers = append(blockers, fmt.Sprintf("Docker container or mount %s", c.ID))
		}
	}
	for _, n := range networks.Items {
		if matches(n.Labels) || slices.Contains(candidates, strings.TrimPrefix(n.Name, "keelstead-")) {
			blockers = append(blockers, "Docker network "+n.ID)
		}
	}
	return blockers, nil
}
