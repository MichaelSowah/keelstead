// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	unverified         = "image_unverified"
	absent             = "missing"
	defaultProcessPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

// Inspect only the approved running release. The next process can get an
// uploads mount even if its web container predates uploads-enable.
func (d *Docker) CheckDefinition(ctx context.Context, s site.Site, args []string) string {
	r, e := d.api.ContainerInspect(ctx, s.Active.ContainerID, client.ContainerInspectOptions{})
	if e != nil || len(args) == 0 {
		return unverified
	}
	c := r.Container
	live, e := runtimeState(s, c)
	if e != nil || live.State != "running" || !c.HostConfig.ReadonlyRootfs || c.Config.User != "65532:65532" {
		return unverified
	}
	check := func(file string, perm os.FileMode, missing string) string {
		result := d.imageFile(ctx, c, file, perm)
		if result == absent {
			return missing
		}
		return result
	}
	if args[0] != "php" {
		return check(args[0], 1, "definition_missing")
	}
	search := defaultProcessPath
	for _, env := range c.Config.Env {
		if v, ok := strings.CutPrefix(env, "PATH="); ok {
			search = v
		}
	}
	if len(search) > 4096 || strings.Count(search, ":") > 32 {
		return unverified
	}
	for _, dir := range strings.Split(search, ":") {
		if !path.IsAbs(dir) {
			return unverified
		}
		switch d.imageFile(ctx, c, dir+"/php", 1) {
		case absent:
			continue
		case "":
			return check(c.Config.WorkingDir+"/artisan", 4, "artisan_missing")
		default:
			return unverified
		}
	}
	return "php_missing"
}

func imageMount(c container.InspectResponse, file string) bool {
	switch file {
	case "/proc", "/sys", "/dev", "/tmp", "/uploads", site.Socket, site.MySQLSocket, "/etc/hosts", "/etc/hostname", "/etc/resolv.conf":
		return true
	}
	if _, ok := c.HostConfig.Tmpfs[file]; ok {
		return true
	}
	for _, m := range c.Mounts {
		if path.Clean(m.Destination) == file {
			return true
		}
	}
	return false
}

// Resolve one component at a time in the container namespace. Never
// clean away a symlink or a mount just because a later component is "..".
func (d *Docker) imageFile(ctx context.Context, c container.InspectResponse, file string, perm os.FileMode) string {
	if !path.IsAbs(file) || len(file) > 1024 {
		return unverified
	}
	todo := strings.Split(file, "/")
	dir := "/"
	links := 0
	for step := 0; step < 64 && len(todo) > 0; step++ {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			dir = path.Dir(dir)
			continue
		}
		name := path.Join(dir, part)
		if len(name) > 1024 || imageMount(c, name) {
			return unverified
		}
		st, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: name})
		if err != nil {
			if errdefs.IsNotFound(err) && ctx.Err() == nil && links == 0 {
				return absent
			}
			return unverified
		}
		mode := st.Stat.Mode
		if link := st.Stat.LinkTarget; link != "" {
			links++
			if links > 12 || len(link) > 1024 {
				return unverified
			}
			if path.IsAbs(link) {
				dir = "/"
			}
			todo = append(strings.Split(link, "/"), todo...)
			continue
		}
		if len(todo) == 0 {
			if mode.IsRegular() && d.imagePermission(ctx, c.ID, name, mode, perm) {
				return ""
			}
			return unverified
		}
		if !mode.IsDir() || !d.imagePermission(ctx, c.ID, name, mode, 1) {
			return unverified
		}
		dir = name
	}
	return unverified
}

// HEAD has no UID/GID. If permissions depend on ownership, read only
// the first archive header and apply the process credential's class.
func (d *Docker) imagePermission(ctx context.Context, id, file string, mode, perm os.FileMode) bool {
	mask := perm * 0111
	if mode&mask == mask {
		return true
	}
	if mode&mask == 0 {
		return false
	}
	src, err := d.api.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: file})
	if err != nil {
		return false
	}
	defer src.Content.Close()
	h, err := tar.NewReader(io.LimitReader(src.Content, 64<<10)).Next()
	if err != nil || h.FileInfo().Mode().Type() != mode.Type() || h.FileInfo().Mode().Perm() != mode.Perm() {
		return false
	}
	if h.Uid == 65532 {
		perm <<= 6
	} else if h.Gid == 65532 {
		perm <<= 3
	}
	return mode&perm != 0
}
