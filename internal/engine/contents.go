// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// The folders of a container from files decide which code runs in it. They come
// from the list saved with its version, in every kind of container, and every
// place that starts, adopts or checks a container compares them again. What
// only stops a container, or reads how it ended, checks its owner alone. A
// finished image has no such list, and nothing here applies to it.

// ErrContents is a container that does not match its version.
var ErrContents = errors.New("the container does not have exactly the folders that were saved with its version; deploy the version again")

func binds(list site.Contents) []mount.Mount {
	var out []mount.Mount
	for _, m := range list.Mounts {
		out = append(out, mount.Mount{Type: mount.TypeBind, Source: m.Source, Target: m.Target, ReadOnly: !m.Writable})
	}
	return out
}

// applyContents replaces the folders of the environment. The list has those of
// the databases and uploads too, as they were when the version started.
func applyContents(s site.Site, opts *client.ContainerCreateOptions) error {
	if !s.Candidate.FromFiles() {
		return nil
	}
	list, err := s.Candidate.SavedContents()
	if err != nil {
		return err
	}
	for _, v := range opts.Config.Env {
		if name, _, _ := strings.Cut(v, "="); name != site.FolderVariable && s.Candidate.Reserves(name) {
			return fmt.Errorf("%w: %s", site.FolderSetting, name)
		}
	}
	opts.HostConfig.Mounts = binds(list)
	opts.Config.Env = append(slices.Clone(opts.Config.Env), list.Values...)
	opts.Config.WorkingDir = site.ProjectFolder
	return nil
}

// verifyContents compares both what Docker was asked for and what it mounted.
func verifyContents(s site.Site, c container.InspectResponse) error {
	if !s.Candidate.FromFiles() {
		return nil
	}
	list, err := s.Candidate.SavedContents()
	if err != nil {
		return err
	}
	if c.Config == nil || c.HostConfig == nil || c.Config.WorkingDir != site.ProjectFolder {
		return ErrContents
	}
	h, want := c.HostConfig, binds(list)
	byTarget := func(a, b mount.Mount) int { return strings.Compare(a.Target, b.Target) }
	asked := slices.Clone(h.Mounts)
	slices.SortFunc(asked, byTarget)
	slices.SortFunc(want, byTarget)
	if !reflect.DeepEqual(asked, want) || len(h.Binds) != 0 || len(h.VolumesFrom) != 0 || len(h.Devices) != 0 || h.Privileged || !h.ReadonlyRootfs || !maps.Equal(h.Tmpfs, temporary()) {
		return ErrContents
	}
	if len(c.Mounts) != len(want) {
		return ErrContents
	}
	for _, m := range c.Mounts {
		if !slices.ContainsFunc(want, func(w mount.Mount) bool {
			return m.Type == w.Type && m.Source == w.Source && m.Destination == w.Target && m.RW == !w.ReadOnly
		}) {
			return ErrContents
		}
	}
	// A value set twice is what the last one says.
	for _, v := range list.Values {
		name, _, _ := strings.Cut(v, "=")
		same := slices.DeleteFunc(slices.Clone(c.Config.Env), func(e string) bool { return !strings.HasPrefix(e, name+"=") })
		if !slices.Equal(same, []string{v}) {
			return ErrContents
		}
	}
	return nil
}

// checkContents inspects a container of a version from files before it starts.
func (d *Docker) checkContents(ctx context.Context, s site.Site, id string) error {
	if !s.Candidate.FromFiles() {
		return nil
	}
	r, err := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return errors.New("cannot inspect the folders of the container")
	}
	if r.Container.ID != id {
		return ErrContents
	}
	return verifyContents(s, r.Container)
}

// projectFile finds a file of the read-only project on this server. Docker's
// own answer about a path behind a folder from outside means nothing.
func projectFile(c container.InspectResponse, name string) (os.FileInfo, string, bool) {
	rel, ok := strings.CutPrefix(name+"/", site.ProjectFolder+"/")
	if !ok || c.HostConfig == nil {
		return nil, "", false
	}
	source := ""
	for _, m := range c.Mounts {
		if m.Destination == site.ProjectFolder && !m.RW && m.Type == mount.TypeBind {
			source = m.Source
		} else if at := path.Clean(m.Destination); at == name || strings.HasPrefix(name, at+"/") && at != site.ProjectFolder {
			return nil, "", false // In a writable folder.
		}
	}
	if source == "" {
		return nil, "", false
	}
	file := filepath.Join(source, filepath.FromSlash(rel))
	i, err := os.Lstat(file)
	if err != nil || i.Mode()&os.ModeSymlink == 0 {
		return i, "", err == nil || errors.Is(err, os.ErrNotExist)
	}
	link, err := os.Readlink(file)
	return i, link, err == nil
}
