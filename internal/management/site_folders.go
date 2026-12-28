// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	// SaveFolders changes the list of writable folders for the next version.
	SaveFolders = "folders-save"
	// DeleteFolder deletes the data of a kept folder that left the list.
	DeleteFolder = "folder-delete"
)

// FolderAction reports a change of the writable folders of a site.
func FolderAction(op string) bool { return op == SaveFolders || op == DeleteFolder }

// The kinds of a writable folder: of the site, or new for each version.
const (
	KeptFolder    = "kept"
	VersionFolder = "version"
)

// FolderSetting is one row of the list. LeaveOut are subfolders of a kept one
// that backups and copies leave out.
type FolderSetting struct {
	Path     string   `json:"path"`
	Kind     string   `json:"kind"`
	LeaveOut []string `json:"leaveOut"`
}

// FolderRow is one row as it is on the server. Bytes is null when the time was
// too short to measure it. Used says that the version online has this folder,
// and Public that visitors reach it. No PHP file in it ever runs.
type FolderRow struct {
	FolderSetting
	Bytes  *int64 `json:"bytes"`
	Used   bool   `json:"used"`
	Public bool   `json:"public"`
}

// UnusedFolder is a kept folder that left the list and still has its data. Used
// says that something can still need it, so that it cannot be deleted yet.
type UnusedFolder struct {
	Path  string `json:"path"`
	Bytes *int64 `json:"bytes"`
	Used  bool   `json:"used"`
}

// FolderState are the writable folders of a site. Root is what visitors see.
// Reason says why a site has none, and Upgrade is then the command that has to
// run first.
type FolderState struct {
	Root    string         `json:"root"`
	Folders []FolderRow    `json:"folders"`
	Unused  []UnusedFolder `json:"unused"`
	Reason  string         `json:"reason,omitempty"`
	Upgrade string         `json:"upgrade,omitempty"`
}

// parseFolderSettings reads the rows as strictly as every other body. What a path
// means is checked by the review, which can name the rule.
func parseFolderSettings(raw []byte) ([]FolderSetting, bool) {
	var wire struct {
		Folders []json.RawMessage `json:"folders"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Folders == nil || len(wire.Folders) > 2*site.WritableFolders {
		return nil, false
	}
	list := []FolderSetting{}
	for _, item := range wire.Folders {
		var f FolderSetting
		k := exactFields(item, MaxSetup, &f)
		leave := k["leaveOut"]
		delete(k, "leaveOut")
		if len(k) != 2 || !k["path"] || !k["kind"] || f.Kind != KeptFolder && f.Kind != VersionFolder || leave && f.LeaveOut == nil {
			return nil, false
		}
		if f.LeaveOut == nil {
			f.LeaveOut = []string{}
		}
		list = append(list, f)
	}
	return list, true
}
