// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// The packages of Composer are Step C of v0.4.5. It replaces this file.

// packageRequest asks for the packages of one project. Project is a private
// folder of root with the unpacked project.
type packageRequest struct {
	Site    site.Site
	Origin  string // As in FileSource.
	Project string
	Image   engine.PHPImage
	Job     string
	Hosts   func(ctx context.Context, host string) (access packageAccess, ok bool, err error)
}

// packageAccess is for one package host.
type packageAccess struct {
	User   string
	Secret []byte // Empty for a host that is only allowed.
}

type packageReport struct {
	Count            int
	Plugins, Scripts []string
}

// errCIPackages means that a check let files of CI through that need Composer.
var errCIPackages = errors.New("Composer never runs for files that CI sent")

// installPackages adds the checked vendor folder to the draft.
func (m SiteManager) installPackages(ctx context.Context, d *tree.Draft, in packageRequest, step func(string)) (packageReport, error) {
	if in.Origin == "ci" {
		return packageReport{}, errCIPackages
	}
	if m.tools.packages != nil {
		return m.tools.packages(ctx, d, in, step)
	}
	return packageReport{}, agent.Refusal("packages_unavailable")
}
