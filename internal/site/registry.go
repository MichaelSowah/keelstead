// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strings"

	"github.com/distribution/reference"
)

// Docker Hub is one registry with several names. Only the first two can stand
// in an image. The others are where people log in with a browser.
const dockerHub = "docker.io"

var (
	hubImages = []string{"index.docker.io", "registry-1.docker.io"}
	hubLogins = append([]string{"hub.docker.com", "registry.hub.docker.com"}, hubImages...)
)

// ParseRegistry returns the one spelling of a registry and of an owner or
// path in it, or the field that is wrong. Images are always in lower case.
func ParseRegistry(registry, path string) (string, string, string) {
	registry, path = strings.ToLower(registry), strings.ToLower(path)
	if slices.Contains(hubLogins, registry) {
		registry = dockerHub
	}
	ref, err := reference.ParseNormalizedNamed(registry + "/owner/image")
	if err != nil || len(registry) > 255 || reference.Domain(ref) != registry || reference.Path(ref) != "owner/image" || Repository(ref.Name()) != nil {
		return "", "", "registry"
	}
	if path != "" {
		if ref, err = reference.ParseNormalizedNamed("docker.io/" + path + "/image"); err != nil || len(path) > 255 || reference.Path(ref) != path+"/image" {
			return "", "", "owner"
		}
	}
	return registry, path, ""
}

// RegistryCovers compares whole names. "ghcr.io/acme" covers no image of
// "ghcr.io/acme-other", of "ghcr.io.example" or of another port.
func RegistryCovers(registry, path, repository string) bool {
	host, rest, ok := strings.Cut(repository, "/")
	if slices.Contains(hubImages, host) {
		host = dockerHub
	}
	return ok && host == registry && (path == "" || rest == path || strings.HasPrefix(rest, path+"/"))
}
