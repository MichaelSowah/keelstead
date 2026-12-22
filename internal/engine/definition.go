// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"path"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/client"
)

// Inspect the read-only root of the approved running release. Refuse to
// count symlinks, mounted files or directories supplied by the application.
func (d *Docker) CheckDefinition(ctx context.Context, s site.Site, args []string) string {
	const unknown = "image_unverified"
	r, e := d.api.ContainerInspect(ctx, s.Active.ContainerID, client.ContainerInspectOptions{})
	if e != nil || len(args) == 0 {
		return unknown
	}
	c := r.Container
	live, e := runtimeState(s, c)
	if e != nil || live.State != "running" || !c.HostConfig.ReadonlyRootfs {
		return unknown
	}
	usable := func(file string, exec bool) bool {
		if !path.IsAbs(file) || len(file) > 1024 {
			return false
		}
		parts := strings.Split(strings.TrimPrefix(path.Clean(file), "/"), "/")
		if len(parts) > 16 {
			return false
		}
		prefix := ""
		for i, part := range parts {
			prefix += "/" + part
			if prefix == "/proc" || prefix == "/sys" || prefix == "/dev" || prefix == "/tmp" {
				return false
			}
			if _, ok := c.HostConfig.Tmpfs[prefix]; ok {
				return false
			}
			for _, m := range c.Mounts {
				if path.Clean(m.Destination) == prefix {
					return false
				}
			}
			st, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: prefix})
			if err != nil || st.Stat.LinkTarget != "" {
				return false
			}
			mode := st.Stat.Mode
			if i == len(parts)-1 {
				return mode.IsRegular() && (!exec || mode.Perm()&0001 != 0)
			}
			if !mode.IsDir() || mode.Perm()&0001 == 0 {
				return false
			}
		}
		return false
	}
	if args[0] != "php" {
		if !usable(args[0], true) {
			return "definition_missing"
		}
		return ""
	}
	var search string
	for _, env := range c.Config.Env {
		if v, ok := strings.CutPrefix(env, "PATH="); ok {
			search = v
		}
	}
	if len(search) > 4096 || strings.Count(search, ":") > 32 {
		return unknown
	}
	for _, dir := range strings.Split(search, ":") {
		if usable(path.Join(dir, "php"), true) {
			if !usable(path.Join("/", c.Config.WorkingDir, "artisan"), false) {
				return "artisan_missing"
			}
			return ""
		}
	}
	if ctx.Err() != nil {
		return unknown
	}
	return "php_missing"
}
