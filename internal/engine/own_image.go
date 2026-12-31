// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"os"
	"path"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

type keepsKey struct{}

// keeps are the folders of a site that an image may declare for data.
type keeps struct {
	folders []site.Folder
	uploads bool
}

// Keeping lets every check of an image know the kept folders of this version.
// Without them an image that declares any folder for data is refused, because
// Docker would make a volume for it that no backup has.
func Keeping(ctx context.Context, s site.Site, c site.Candidate) context.Context {
	if !c.Listed() {
		return ctx
	}
	list, err := c.WritableFolders()
	if err != nil {
		return ctx
	}
	return context.WithValue(ctx, keepsKey{}, &keeps{list, s.Uploads})
}

func keptIn(ctx context.Context) *keeps {
	k, _ := ctx.Value(keepsKey{}).(*keeps)
	return k
}

// Ended reports a container of this version whose program ended, also if Docker
// started it again. Unlike Inspect it needs no port, which such a container may
// never have had.
func (d *Docker) Ended(ctx context.Context, s site.Site) bool {
	res, err := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
	c := res.Container
	if err != nil || c.ID != s.Candidate.ContainerID || c.Config == nil || !owned(s, c.Config.Labels) || c.State == nil {
		return false
	}
	return !c.State.Running || c.State.Restarting || c.RestartCount > 0
}

// keptPlaces refuses a kept folder whose path has a link in the image. Docker
// follows it and mounts the folder there, for example on /etc, while it still
// reports the path that it was asked for. A path that is not in the image is
// fine: Docker makes real folders for it.
func (d *Docker) keptPlaces(ctx context.Context, c container.InspectResponse, version site.Candidate) error {
	list, err := version.WritableFolders()
	if err != nil {
		return err
	}
	for _, f := range list {
		dir := "/"
		for part := range strings.SplitSeq(strings.Trim(f.Path, "/"), "/") {
			dir = path.Join(dir, part)
			st, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: dir})
			if errdefs.IsNotFound(err) && ctx.Err() == nil {
				break
			}
			if err != nil {
				return errFolderCheck
			}
			if mode := st.Stat.Mode; mode&os.ModeSymlink != 0 || st.Stat.LinkTarget != "" || !mode.IsDir() {
				return site.FoldersImage
			}
		}
	}
	return nil
}
