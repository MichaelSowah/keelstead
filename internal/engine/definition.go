// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"context"
	"errors"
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

// CheckDefinition checks the command of a worker or scheduler. For php it finds
// the program, and only a Laravel command also needs its artisan file.
func (d *Docker) CheckDefinition(ctx context.Context, s site.Site, args []string) string {
	s.Candidate = s.Active
	c, ok := d.runningRelease(ctx, s)
	if !ok || len(args) == 0 {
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
	code := d.program(ctx, c, "php")
	if code == absent {
		return "php_missing"
	}
	if code == "" && len(args) > 1 && args[1] == "artisan" {
		return check(c.Config.WorkingDir+"/artisan", 4, "artisan_missing")
	}
	return code
}

// Inspect only the approved running release. The next process can get an
// uploads mount even if its web container predates uploads-enable.
func (d *Docker) runningRelease(ctx context.Context, s site.Site) (container.InspectResponse, bool) {
	r, e := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
	if e != nil {
		return r.Container, false
	}
	c := r.Container
	s.Active = s.Candidate
	live, e := runtimeState(s, c)
	return c, e == nil && live.State == "running" && c.HostConfig.ReadonlyRootfs && c.Config.User == "65532:65532"
}

// program finds a command the way the container does: a name in PATH, any
// other path from the working directory. An empty answer means it can run.
func (d *Docker) program(ctx context.Context, c container.InspectResponse, file string) string {
	if strings.Contains(file, "/") {
		if !path.IsAbs(file) {
			file = strings.TrimSuffix(c.Config.WorkingDir, "/") + "/" + file
		}
		return d.imageFile(ctx, c, file, 1)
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
		// Debian links /bin to /usr/bin. Follow the folder first, so that a
		// file missing from it is missing, and not a link that leads nowhere.
		dir, code := d.imagePath(ctx, c, dir, 1, true)
		if code == "" {
			code = d.imageFile(ctx, c, strings.TrimSuffix(dir, "/")+"/"+file, 1)
		}
		if code != absent {
			return code
		}
	}
	return absent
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
	_, code := d.imagePath(ctx, c, file, perm, false)
	return code
}

// imagePath also returns the path behind the links. It looks for a regular
// file or for a folder.
func (d *Docker) imagePath(ctx context.Context, c container.InspectResponse, file string, perm os.FileMode, folder bool) (string, string) {
	if !path.IsAbs(file) || len(file) > 1024 {
		return "", unverified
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
		if len(name) > 1024 {
			return "", unverified
		}
		mode, link, missing, err := d.imageStat(ctx, c, name)
		if err != nil || missing && links > 0 {
			return "", unverified
		}
		if missing {
			return "", absent
		}
		if link != "" {
			links++
			if links > 12 || len(link) > 1024 {
				return "", unverified
			}
			if path.IsAbs(link) {
				dir = "/"
			}
			todo = append(strings.Split(link, "/"), todo...)
			continue
		}
		if len(todo) == 0 {
			if (folder && mode.IsDir() || !folder && mode.IsRegular()) && d.imagePermission(ctx, c.ID, name, mode, perm) {
				return name, ""
			}
			return "", unverified
		}
		if !mode.IsDir() || !d.imagePermission(ctx, c.ID, name, mode, 1) {
			return "", unverified
		}
		dir = name
	}
	return "", unverified
}

// imageStat looks at one component without following it.
func (d *Docker) imageStat(ctx context.Context, c container.InspectResponse, name string) (mode os.FileMode, link string, missing bool, err error) {
	if info, link, ok := projectFile(c, name); ok {
		if info == nil {
			return 0, "", true, nil
		}
		return info.Mode(), link, false, nil
	}
	if imageMount(c, name) {
		return 0, "", false, errors.New("the folder is not in the image")
	}
	st, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: name})
	if errdefs.IsNotFound(err) && ctx.Err() == nil {
		return 0, "", true, nil
	}
	return st.Stat.Mode, st.Stat.LinkTarget, false, err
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
