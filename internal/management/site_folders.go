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
func FolderAction(op string) bool {
	return op == SaveFolders || op == DeleteFolder || op == SaveOverlap
}

// The kinds of a writable folder: of the site, or new for each version.
const (
	KeptFolder    = "kept"
	VersionFolder = "version"
)

// WritableFolder is one row of the list, in every form and on every page.
// LeaveOut are subfolders of a kept one that backups and copies leave out.
type WritableFolder struct {
	Path     string   `json:"path"`
	Kind     string   `json:"kind"`
	LeaveOut []string `json:"leaveOut,omitzero"`
}

// WritableFolders checks the rows of a form. Root is the folder that visitors
// see, and empty if nobody knows it yet. Then the deployment checks them again.
// A Node.js site has none, and may write in hidden folders.
func WritableFolders(rows []WritableFolder, root string, node bool) ([]site.Folder, error) {
	list, err := folderList(rows)
	if err != nil {
		return nil, err
	}
	if node {
		return list, site.FoldersFit(list, "")
	}
	return list, site.ValidFolders(list, root)
}

func folderList(rows []WritableFolder) ([]site.Folder, error) {
	list := []site.Folder{}
	for _, w := range rows {
		kept := w.Kind == KeptFolder
		if !kept && w.Kind != VersionFolder || site.ValidLeaveOut(w.LeaveOut) != nil || !kept && len(w.LeaveOut) > 0 {
			return nil, site.FoldersInvalid
		}
		list = append(list, site.Folder{Path: w.Path, Kept: kept})
	}
	return list, nil
}

// FolderRows is the way back, for a version that has no list to leave out.
func FolderRows(list []site.Folder) []WritableFolder {
	rows := []WritableFolder{}
	for _, f := range list {
		rows = append(rows, NewFolder(f, nil))
	}
	return rows
}

func NewFolder(f site.Folder, leaveOut []string) WritableFolder {
	kind := VersionFolder
	if f.Kept {
		kind = KeptFolder
	}
	return WritableFolder{f.Path, kind, append([]string{}, leaveOut...)}
}

// FolderRow is one row as it is on the server. Bytes is null when the time was
// too short to measure it. Used says that the version online has this folder,
// and Public that visitors reach it. No PHP file in it ever runs.
type FolderRow struct {
	WritableFolder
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

// FolderCopy is what a copy of a kept folder to staging would take. Refusal says
// why it cannot start, and Path is the first place that is in the way. Only show
// it, because the site chose its name.
type FolderCopy struct {
	Entries int    `json:"entries"`
	Bytes   int64  `json:"bytes"`
	Refusal string `json:"refusal,omitempty"`
	Path    string `json:"path,omitempty"`
	Limit   int64  `json:"limit,omitempty"`
	Found   int64  `json:"found,omitempty"`
	// Unfinished says that the look ended before it had seen everything, so
	// Entries and Bytes are only what it saw. The copy can start all the same: it
	// looks at everything itself before it copies the first file.
	Unfinished bool `json:"unfinished,omitempty"`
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

// parseFolders reads the rows of a body as strictly as the body itself. What a
// path means is checked by the review or the check, which can name the rule.
func parseFolders(raw []byte, name string) ([]WritableFolder, bool) {
	var wire map[string]json.RawMessage
	var rows []json.RawMessage
	if json.Unmarshal(raw, &wire) != nil || json.Unmarshal(wire[name], &rows) != nil || rows == nil || len(rows) > 2*site.WritableFolders {
		return nil, false
	}
	list := []WritableFolder{}
	for _, item := range rows {
		var f WritableFolder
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
