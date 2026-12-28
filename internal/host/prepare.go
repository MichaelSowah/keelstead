// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"regexp"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
)

// maxArchive is the largest ZIP or archive that a site can receive.
const maxArchive = 100 << 20

// FileSource describes files on their way to a site.
type FileSource struct {
	// Origin is zip, github or ci.
	Origin string
	// Revision is the commit, 40 or 64 lowercase hexadecimal characters. A ZIP
	// can have none.
	Revision string
	// Size and SHA256 are those of the archive exactly as it is sent. Reading
	// stops at the first byte too many, and nothing is unpacked before both are
	// right.
	Size   int64
	SHA256 string
}

// PreparedFiles are files that wait for a deployment. ID is their record in
// prepared_files. Files is the digest of the unpacked tree, which a release
// names in site.Tree.
type PreparedFiles struct {
	ID, Files string
}

var (
	sourceSum    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	sourceCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

func (f FileSource) validate() error {
	switch {
	case f.Origin != "zip" && f.Origin != "github" && f.Origin != "ci",
		f.Revision == "" && f.Origin != "zip", f.Revision != "" && !sourceCommit.MatchString(f.Revision),
		!sourceSum.MatchString(f.SHA256), f.Size <= 0:
		return errors.Join(agent.Refusal("invalid"), errors.New("expected an origin, a commit, a size and a SHA-256"))
	case f.Size > maxArchive:
		return errors.Join(agent.Refusal("invalid"), errors.New("the files are larger than 100 MiB"))
	}
	return nil
}

// PrepareFiles is the one way in for files: a stream of this size and SHA-256
// for this site. A ZIP from the dashboard and a commit from GitHub use it, and
// v0.4.6 calls it for files that CI sends.
//
// It reads body to its end or to the first error, and never more than Size
// bytes. It does not hold the lock of the server while it reads, so other sites
// can be changed meanwhile. It changes nothing that is online: the caller
// deploys the result as a version of its own. Cancelling ctx stops it and
// removes what it wrote. The same commit with the same PHP image is not
// prepared twice.
//
// Reading archives is Step B of v0.4.5. Until then it refuses, after checking
// its arguments and before reading anything.
func (m SiteManager) PrepareFiles(ctx context.Context, domain string, from FileSource, body io.Reader) (PreparedFiles, error) {
	if _, err := site.Domain(domain); err != nil {
		return PreparedFiles{}, err
	}
	if err := from.validate(); err != nil {
		return PreparedFiles{}, err
	}
	if err := ctx.Err(); err != nil {
		return PreparedFiles{}, err
	}
	return PreparedFiles{}, folderRefusal(site.FilesBuild)
}
