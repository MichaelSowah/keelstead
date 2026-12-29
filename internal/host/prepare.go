// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"regexp"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
)

// maxArchive is the largest ZIP or archive that a site can receive.
const maxArchive = 100 << 20

// FileSource describes files on their way to a site.
type FileSource struct {
	// Origin is zip or ci. Only what the agent itself downloads is from github:
	// such a commit counts as one of the repository from then on.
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

// ValidCommit reports the full ID of a commit.
func ValidCommit(id string) bool { return sourceCommit.MatchString(id) }

func (f FileSource) validate() error {
	switch {
	case f.Origin != "zip" && f.Origin != "ci",
		f.Revision == "" && f.Origin != "zip", f.Revision != "" && !sourceCommit.MatchString(f.Revision),
		!sourceSum.MatchString(f.SHA256), f.Size <= 0:
		return errors.Join(agent.Refusal("invalid"), errors.New("expected an origin, a commit, a size and a SHA-256"))
	case f.Size > maxArchive:
		return checkRefusal(&archive.Refusal{Code: archive.TooLarge, Reason: archive.SentBytes, Limit: maxArchive, Found: f.Size})
	}
	return nil
}
