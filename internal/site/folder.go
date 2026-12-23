// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"strings"
)

var folderPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}(/[A-Za-z0-9_][A-Za-z0-9._-]{0,63}){0,7}$`)

// ValidFolder checks a folder inside a release. A dot selects its top level.
// Never trim or correct the value: the operator must see what is saved.
func ValidFolder(value string) error {
	if value == "." || len(value) <= 200 && folderPath.MatchString(value) {
		return nil
	}
	if strings.HasPrefix(value, "/") {
		return errors.New("write the folder without a leading slash, such as public")
	}
	return errors.New("expected a folder inside the release such as public or dist/en, with up to 8 levels of letters, digits, dots, dashes and underscores")
}

// SameRelease compares everything a visitor can receive. The deployment
// identity, settings and container may differ.
func (c Candidate) SameRelease(o Candidate) bool {
	return c.Image == o.Image && c.Digest == o.Digest && c.Folder == o.Folder && c.Files == o.Files
}

// CommandFolder is where workers, schedulers and one-off commands start.
// PHP commands stay in the application directory. Its folder is only the
// document root. Direct sites have no commands.
func (s Spec) CommandFolder(c Candidate) string {
	switch s.Type {
	case "go", "node", "docker":
		return c.Folder
	}
	return ""
}

// FolderName describes the saved choice for operators.
func (s Spec) FolderName(folder string) string {
	switch {
	case folder != "":
		return folder
	case s.Direct():
		return "the whole bundle"
	}
	return "the image default"
}
