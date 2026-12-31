// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"slices"
	"strings"
)

// OwnImage is one of Keelstead's own images, which run the code of versions
// from files. Each is for one type of site.
type OwnImage struct {
	PHP     string // Such as 8.5.
	Node    string // Such as 26.
	Python  string // Such as 3.14.
	Go      bool   // For finished programs, which bring their own version of Go.
	Image   string // Repository and digest.
	Version string // The exact one, such as 8.5.10. That of Go is Debian's.
	Built   string // A date, such as 2026-12-20.
	Support string // The day until which the language gets security fixes.
	// ABI is process.versions.modules of Node.js, or such as cp314 of Python.
	// Compiled packages can need exactly it.
	ABI string
}

// Release is the version that somebody chooses, such as 8.5 or 26. It is empty
// for Go, where nobody chooses one.
func (i OwnImage) Release() string { return i.PHP + i.Node + i.Python }

// Built, tested and published by .github/workflows/php-images.yml from
// packaging/php (docs/CONTRIBUTING.md). Put a newer image in front of the older
// ones of its PHP version. Never remove one: old versions and backups still need
// it.
var phpImages = []OwnImage{
	{PHP: "8.4", Image: "ghcr.io/keelstead/php@sha256:10f650069702e85455fda106da8e1b74f16a21673a4ea0ee2e4bc67e7f30f145", Version: "8.4.29", Built: "2026-12-28", Support: "2028-12-31"},
	{PHP: "8.5", Image: "ghcr.io/keelstead/php@sha256:96b106098ef4a04aaaa0e7597e395b8f8d92b97f6b2e67709c2fd2a4c6fe8787", Version: "8.5.14", Built: "2026-12-28", Support: "2029-12-31"},
	{PHP: "8.6", Image: "ghcr.io/keelstead/php@sha256:ed7a4e519995c7b0e2478aca1e912e16d6a05d0b9bbb3092e64cc7470a6b2b7c", Version: "8.6.1", Built: "2026-12-28", Support: "2030-12-31"},
}

// Built by .github/workflows/node-images.yml from packaging/node, with the same
// rules. The preferred version comes first.
var nodeImages = []OwnImage{
	{Node: "26", Image: "ghcr.io/keelstead/node@sha256:6d882d1b028f96588507a89913fdb7881a0c9f3bb3f027c137797e70c05435ca", Version: "26.15.1", Built: "2026-12-30", Support: "2029-04-30", ABI: "147"},
	{Node: "24", Image: "ghcr.io/keelstead/node@sha256:3ca3d4ff26c72b40dcd3175bd0ea1f04efe775d8187187c0879ffc88ad7f4b62", Version: "24.24.0", Built: "2026-12-30", Support: "2028-04-30", ABI: "137"},
}

// Built by .github/workflows/python-images.yml from packaging/python, with the
// same rules. The preferred version comes first.
var pythonImages = []OwnImage{
	{Python: "3.14", Image: "ghcr.io/keelstead/python@sha256:c8abfcb03406fede02a3f67b3caa4fe133f6d29edb28d14af5b90e976f4dc8a0", Version: "3.14.11", Built: "2026-12-31", Support: "2030-10-31", ABI: "cp314"},
	{Python: "3.15", Image: "ghcr.io/keelstead/python@sha256:3184a507a5ec5e865ac0db4e92d776c6aa604ed8ea9578f094209ab981b3a9aa", Version: "3.15.3", Built: "2026-12-31", Support: "2031-10-31", ABI: "cp315"},
	{Python: "3.13", Image: "ghcr.io/keelstead/python@sha256:60ab7ed3029b15d23983ca9c6f9e94ba7775b29719e41ad8117ae65323c418ac", Version: "3.13.18", Built: "2026-12-31", Support: "2029-10-31", ABI: "cp313"},
}

// Built by .github/workflows/go-image.yml from packaging/go. It has no Go: only
// the C library, certificates and time zones of Debian.
var goImages = []OwnImage{
	{Go: true, Image: "ghcr.io/keelstead/go@sha256:564b7b9a3db807000daaf2fc9d6726f0c90ae198d137e76007b77099b56b4465", Version: "13.8", Built: "2026-12-31", Support: "2030-06-30"},
}

// Types are those whose versions from files run in an image of Keelstead.
var Types = []string{"php", "node", "python", "go"}

// Images lists the published images for one type of site, as PHPImages does.
func Images(kind string) []OwnImage {
	switch kind {
	case "php":
		return PHPImages()
	case "node":
		return NodeImages()
	case "python":
		return published(pythonImages)
	case "go":
		return published(goImages)
	}
	return nil
}

// PHPImages lists the published images of this release. The first one of a PHP
// version is the newest. The later ones are only for what runs already.
func PHPImages() []OwnImage { return published(phpImages) }

// NodeImages is the same for Node.js.
func NodeImages() []OwnImage { return published(nodeImages) }

func published(all []OwnImage) []OwnImage {
	return slices.DeleteFunc(slices.Clone(all), func(p OwnImage) bool { return !strings.Contains(p.Image, "@sha256:") })
}

// ownPHP reports one of these exact images. Their server file has a rule that
// the official one lacks: it runs no file that a visitor uploaded.
func ownPHP(image string) bool {
	return oneOf(PHPImages(), image)
}

// own is the same for any type. A tag or another digest is another image.
func own(kind, image string) bool { return oneOf(Images(kind), image) }

func oneOf(list []OwnImage, image string) bool {
	return image != "" && slices.ContainsFunc(list, func(p OwnImage) bool { return p.Image == image })
}
