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

// Built, tested and published by .github/workflows/php-images.yml from
// packaging/php (docs/CONTRIBUTING.md). Put a newer image in front of the older
// ones of its PHP version. Never remove one: old versions and backups still need
// it.
var phpImages = []PHPImage{
	{PHP: "8.4", Image: "ghcr.io/keelstead/php@sha256:10f650069702e85455fda106da8e1b74f16a21673a4ea0ee2e4bc67e7f30f145", Version: "8.4.29", Built: "2026-12-28", Support: "2028-12-31"},
	{PHP: "8.5", Image: "ghcr.io/keelstead/php@sha256:96b106098ef4a04aaaa0e7597e395b8f8d92b97f6b2e67709c2fd2a4c6fe8787", Version: "8.5.14", Built: "2026-12-28", Support: "2029-12-31"},
	{PHP: "8.6", Image: "ghcr.io/keelstead/php@sha256:ed7a4e519995c7b0e2478aca1e912e16d6a05d0b9bbb3092e64cc7470a6b2b7c", Version: "8.6.1", Built: "2026-12-28", Support: "2030-12-31"},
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
