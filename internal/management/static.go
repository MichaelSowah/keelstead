// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"

	"github.com/keelstead/keelstead/internal/site"
)

// StaticAnswers are the choices of one version of a static site: its index
// file, whether that one also answers at an unknown address, and its page for
// such an address. An empty NotFound means none.
type StaticAnswers struct {
	Index    string `json:"indexFile"`
	SPA      bool   `json:"spa"`
	NotFound string `json:"notFound"`
}

// StaticModel is what the runtime settings of a static site offer. HTML are the
// files that can be its index file.
type StaticModel struct {
	HTML []string `json:"htmlFiles"`
	StaticAnswers
}

// selectedStatic reads all three choices. One that is left out would silently be
// reset. The host knows whether the files have such pages.
func selectedStatic(raw []byte, in *Selection) bool {
	var wire struct {
		Static json.RawMessage `json:"static"`
	}
	var v StaticAnswers
	if json.Unmarshal(raw, &wire) != nil {
		return false
	}
	f := exactFields(wire.Static, len(raw), &v)
	in.Static = &v
	return len(f) == 3 && f["indexFile"] && f["spa"] && f["notFound"] && v.Index != "" && len(v.Index) <= 200 && (v.NotFound == "" || v.NotFound == site.MissingPage)
}

// RemovedVersion is an earlier version of a static site in a review. Files is
// the digest of what it published. Several revisions can have the same.
type RemovedVersion struct {
	Revision    int64  `json:"revision"`
	PublishedAt string `json:"publishedAt"`
	Label       string `json:"label,omitempty"`
	Files       string `json:"files"`
}
