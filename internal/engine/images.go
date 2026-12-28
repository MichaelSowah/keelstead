// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"slices"
	"strings"
)

// PHPImage is one of Keelstead's own images, which run the code of versions
// from files.
type PHPImage struct {
	PHP     string // Such as 8.5.
	Image   string // Repository and digest.
	Version string // The exact one, such as 8.5.10.
	Built   string // A date, such as 2026-12-20.
	Support string // The day until which PHP gets security fixes.
}

// PLACEHOLDERS: no image is published yet. An entry without a digest is no
// image, so no version from files can start with this list. The images are built
// and tested by .github/workflows/php-images.yml from packaging/php. Their
// digests exist, and go here, when the owner has agreed to publish them
// (docs/CONTRIBUTING.md). Never remove a published one: old versions and backups
// still need it.
var phpImages = []PHPImage{
	{PHP: "8.4", Support: "2028-12-31"},
	{PHP: "8.5", Support: "2029-12-31"},
	{PHP: "8.6", Support: "2030-12-31"},
}

// PHPImages lists the published images of this release. The first one of a PHP
// version is the newest. The later ones are only for what runs already.
func PHPImages() []PHPImage {
	return slices.DeleteFunc(slices.Clone(phpImages), func(p PHPImage) bool { return !strings.Contains(p.Image, "@sha256:") })
}

// ownPHP reports one of these exact images. Their server file has a rule that
// the official one lacks: it runs no file that a visitor uploaded.
func ownPHP(image string) bool {
	return image != "" && slices.ContainsFunc(PHPImages(), func(p PHPImage) bool { return p.Image == image })
}
