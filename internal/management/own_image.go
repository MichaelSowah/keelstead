// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import "github.com/keelstead/keelstead/internal/site"

// SaveOverlap changes whether the version online of a Docker site may run until
// the next one is online, although both have the same kept folders.
const SaveOverlap = "overlap-save"

// ImageModel are the runtime settings that only a Docker site has.
type ImageModel struct {
	// Start is the site's own start command. Without one the image decides.
	Start string `json:"startCommand"`
	// Overlap allows two versions at once. StopsFirst is what happens then: the
	// version online stops before the next one starts.
	Overlap    bool `json:"overlap"`
	StopsFirst bool `json:"stopsFirst"`
	// Reason says why neither can be changed yet.
	Reason string `json:"reason,omitempty"`
}

// ImageResult reports what can go wrong only with a finished image or with kept
// folders. NamesFolder is for those that say which folder.
func ImageResult(code string) bool {
	switch code {
	case "stops_first", "previous_not_ready", "container_stopped", "needs_administrator":
		return true
	}
	return NamesFolder(code)
}

func NamesFolder(code string) bool {
	return code == "read_only_folder" || code == "volume_missing" || code == "volume_inside"
}

// StartOf reads a start command from a form as a version saves it. Empty means
// the command of the image.
func StartOf(line string) (string, error) {
	if line == "" {
		return "", nil
	}
	words, err := site.ParseStart(line)
	if err != nil {
		return "", err
	}
	return site.EncodeStart(words), nil
}

// NewImageStart compares the start commands of two versions of a Docker site,
// where an empty one is that of the image.
func NewImageStart(current, next string) *StartChange {
	if current == next {
		return nil
	}
	return &StartChange{current, next}
}

// Takes returns the folders of a form, checked by the rule of its site type.
func Takes(kind string, rows []WritableFolder, root string) ([]site.Folder, error) {
	if kind != "docker" {
		return WritableFolders(rows, root, site.Spec{Type: kind}.OwnStart())
	}
	list, err := folderList(rows)
	if err != nil {
		return nil, err
	}
	return list, site.ValidKept(list)
}
