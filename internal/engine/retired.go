// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

// UsedFolder is a folder of the server that a container has, running or not.
type UsedFolder struct {
	Path    string
	Created time.Time // Of the container.
}

// UsedFolders lists those of all containers, whoever made them.
func (d *Docker) UsedFolders(ctx context.Context) (used []UsedFolder, err error) {
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	for _, c := range list.Items {
		for _, m := range c.Mounts {
			used = append(used, UsedFolder{m.Source, time.Unix(c.Created, 0)})
		}
	}
	return used, nil
}

// UploadsIdle accepts only the known stopped web container. Any additional
// matching process, unknown mount owner or ambiguous runtime state vetoes a copy.
func UploadsIdle(ctx context.Context, production, stage, web, source, destination string) error {
	d, err := Local()
	if err != nil {
		return err
	}
	defer d.Close()
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return err
	}
	found := false
	for _, c := range list.Items {
		id := c.Labels["dev.keelstead.site"]
		known := c.ID == web && web != "" && id == production && string(c.State) == "exited"
		if !known && (id == production || id == stage || c.ID == web) {
			return fmt.Errorf("site process not drained")
		}
		for _, mount := range c.Mounts {
			if overlapsTarget(mount.Source, []string{source, destination}) {
				if !known || mount.Source != source {
					return fmt.Errorf("unexpected upload mount")
				}
				found = true
			}
		}
	}
	if !found {
		return fmt.Errorf("stopped web container missing")
	}
	return nil
}

// Mounted reports whether any container, also a stopped one, has a folder of the
// server or a part of it. One that sees the whole disk does not need the folder.
func (d *Docker) Mounted(ctx context.Context, folder string) (bool, error) {
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return false, err
	}
	for _, c := range list.Items {
		for _, m := range c.Mounts {
			if strings.HasPrefix(filepath.Clean(m.Source)+"/", folder+"/") {
				return true, nil
			}
		}
	}
	return false, nil
}
