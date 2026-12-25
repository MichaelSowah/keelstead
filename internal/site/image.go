// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"

	"github.com/distribution/reference"
)

// ImageReference is what a person types: a repository with a tag, a digest
// or both. A site only ever runs the repository with a digest.
type ImageReference struct{ Repository, Tag, Digest string }

// ParseImage accepts the short names of Docker Hub, as docker pull does.
func ParseImage(value string) (ImageReference, error) {
	invalid := errors.New("include an image tag or SHA-256 digest")
	var out ImageReference
	ref, err := reference.ParseNormalizedNamed(value)
	if err != nil || len(value) > 330 {
		return out, invalid
	}
	if v, ok := ref.(reference.Tagged); ok {
		out.Tag = v.Tag()
	}
	if v, ok := ref.(reference.Digested); ok {
		out.Digest = v.Digest().String()
	}
	out.Repository = ref.Name()
	if out.Tag == "" && out.Digest == "" || Repository(out.Repository) != nil || out.Digest != "" && Image(out.Repository+"@"+out.Digest) != nil {
		return ImageReference{}, invalid
	}
	return out, nil
}
