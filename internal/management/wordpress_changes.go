// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// What somebody can do with WordPress itself, a plugin or a theme.
const (
	AddPart        = "add"
	UpdatePart     = "update"
	RemovePart     = "remove"
	ActivatePart   = "activate"
	DeactivatePart = "deactivate"

	maxPartChanges = 50
)

// WordPressChange is one of several that are made together. Kind is core, plugin
// or theme, and ID the name of its folder. A ZIP of the developer has its ID
// inside, so the request names the upload instead. The answer of a check adds
// the title and both versions.
type WordPressChange struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	Action   string `json:"action"`
	Upload   string `json:"uploadId,omitempty"`
	Activate bool   `json:"activate,omitempty"`
	Title    string `json:"title,omitempty"`
	From     string `json:"from,omitempty"`
	Version  string `json:"version,omitempty"`
}

// Brings reports a change that needs files.
func (c WordPressChange) Brings() bool { return c.Action == AddPart || c.Action == UpdatePart }

// WordPressReview is what a check found out about such changes. Mode is only
// there if the site gets another one. Direct says that they are made in the
// folders of the site and not with a new version.
type WordPressReview struct {
	Changes []WordPressChange `json:"changes"`
	Mode    string            `json:"mode,omitempty"`
	Direct  bool              `json:"direct,omitempty"`
}

func (c WordPressChange) valid() bool {
	switch {
	case c.Title+c.From+c.Version != "" || c.Activate && c.Action != AddPart:
		return false
	case c.Kind == wordpress.Core:
		return c.Action == UpdatePart && c.ID+c.Upload == ""
	case c.Kind != wordpress.Plugin && c.Kind != wordpress.Theme:
		return false
	case c.Upload != "":
		return c.Action == AddPart && c.ID == "" && backup.ValidID(c.Upload)
	}
	switch c.Action {
	case AddPart:
		return wordpress.ValidSlug(c.ID)
	case UpdatePart, RemovePart, ActivatePart:
		return wordpress.ValidID(c.ID)
	case DeactivatePart:
		return c.Kind == wordpress.Plugin && wordpress.ValidID(c.ID)
	}
	return false
}

// ValidWordPressChanges refuses changes that contradict each other.
func ValidWordPressChanges(list []WordPressChange) bool {
	if len(list) == 0 || len(list) > maxPartChanges {
		return false
	}
	theme := 0
	for i, c := range list {
		if !c.valid() {
			return false
		}
		if c.Kind == wordpress.Theme && (c.Activate || c.Action == ActivatePart) {
			theme++
		}
		for _, other := range list[:i] {
			if c.Kind != other.Kind || c.ID != other.ID || c.Upload != other.Upload {
				continue
			}
			// Only an update and a switch of the same part go together.
			if c.Action == other.Action || c.Action != UpdatePart && other.Action != UpdatePart || slices.Contains([]string{c.Action, other.Action}, RemovePart) || slices.Contains([]string{c.Action, other.Action}, AddPart) {
				return false
			}
		}
	}
	return theme <= 1
}

func parseWordPressChanges(raw []byte) (list []WordPressChange, ok bool) {
	var wire map[string]json.RawMessage
	var rows []json.RawMessage
	if json.Unmarshal(raw, &wire) != nil || json.Unmarshal(wire["changes"], &rows) != nil || len(rows) > maxPartChanges {
		return nil, false
	}
	for _, item := range rows {
		var c WordPressChange
		f := exactObject(item, &c)
		for _, name := range []string{"kind", "id", "action", "uploadId", "activate"} {
			delete(f, name)
		}
		if f == nil || len(f) > 0 {
			return nil, false
		}
		list = append(list, c)
	}
	return list, ValidWordPressChanges(list)
}
