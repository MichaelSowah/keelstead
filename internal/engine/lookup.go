// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"

	"github.com/containerd/errdefs"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/client"
)

// A registry often answers the same for a private image and for one that
// does not exist, so the first two mean "does not exist or is private".
var (
	ErrImageMissing  = errors.New("the image does not exist or is private")
	ErrImagePrivate  = errors.New("the registry refused access to this image")
	ErrImagePlatform = errors.New("the image has no version for this server's processor")
	ErrRegistry      = errors.New("the registry did not answer")
)

// Lookup returns the digest a tag means now and the platform it would run
// on. It downloads nothing and never repeats what the registry said. Docker
// names no platform for a single OCI image, so that one stays empty until the
// deploy checks it.
func (d *Docker) Lookup(ctx context.Context, image string) (digest, platform string, err error) {
	ref, err := site.ParseImage(image)
	if err != nil {
		return "", "", err
	}
	name := ref.Repository + ":" + ref.Tag
	if ref.Digest != "" {
		name = ref.Repository + "@" + ref.Digest
	}
	r, err := d.api.DistributionInspect(ctx, name, client.DistributionInspectOptions{})
	switch {
	case errdefs.IsNotFound(err):
		return "", "", ErrImageMissing
	case errdefs.IsUnauthorized(err), errdefs.IsPermissionDenied(err):
		return "", "", ErrImagePrivate
	case err != nil:
		return "", "", ErrRegistry
	}
	digest = r.Descriptor.Digest.String()
	if site.Image(ref.Repository+"@"+digest) != nil || ref.Digest != "" && digest != ref.Digest {
		return "", "", ErrRegistry
	}
	if len(r.Platforms) == 0 {
		return digest, "", nil
	}
	for _, p := range r.Platforms {
		if p.OS == target.OS && p.Architecture == target.Architecture {
			return digest, target.OS + "/" + target.Architecture, nil
		}
	}
	return "", "", ErrImagePlatform
}
