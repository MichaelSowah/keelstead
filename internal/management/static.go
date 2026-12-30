// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

// StaticAnswers are the choices of one version of a static site: its index
// file, whether that one also answers at an unknown address, and its page for
// such an address. An empty NotFound means none.
type StaticAnswers struct {
	Index    string `json:"indexFile"`
	SPA      bool   `json:"spa"`
	NotFound string `json:"notFound"`
}

// RemovedVersion is an earlier version of a static site in a review. Files is
// the digest of what it published. Several revisions can have the same.
type RemovedVersion struct {
	Revision    int64  `json:"revision"`
	PublishedAt string `json:"publishedAt"`
	Label       string `json:"label,omitempty"`
	Files       string `json:"files"`
}
