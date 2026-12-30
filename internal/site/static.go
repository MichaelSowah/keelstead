// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
)

// The rules that the files of a static version were accepted with. A stored
// version is always checked again with its own, so never change what one of
// these names means. A new rule gets a new name.
const (
	// TerminalRule refuses the whole folder because of one unsafe name.
	TerminalRule = "terminal-1"
	// UploadRule leaves unsafe names out and allows .well-known.
	UploadRule = "upload-1"
)

const (
	StaticIndexFile = "index.html"
	// MissingPage is the site's own page for an address without a file.
	MissingPage = "404.html"
	// NoMissingPage is saved when the operator turned that page off, so that the
	// next version does not turn it on again. Without files for it, Missing is
	// empty.
	NoMissingPage = "none"
)

// Static is what a version of a static site keeps beside its files. All of it
// is empty for a version from before inventory 37, and for other types. Such a
// version keeps the terminal rule, index.html and the site's own SPA. Only text
// and booleans, so that two Candidates can still be compared.
type Static struct {
	Rule  string
	Index string
	// SPA answers an unknown address with the index file, Missing with the page
	// 404.html. Clean lets /about find about.html.
	SPA     bool   `json:",omitzero"`
	Missing string `json:",omitzero"`
	Clean   bool   `json:",omitzero"`
	// Origin, Revision and Name say where the files came from, as in Tree.
	// Folder is the public folder that was taken out of them. The version holds
	// nothing else, so its own folder is empty then.
	Origin   string `json:",omitzero"`
	Revision string `json:",omitzero"`
	Name     string `json:",omitzero"`
	Folder   string `json:",omitzero"`
}

// Chosen reports a version with choices of its own.
func (s Static) Chosen() bool { return s != Static{} }

var indexName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}[.]html?$`)

// ValidIndex checks the name of an index file. It becomes a part of a file
// name that Caddy reads, so it has no spaces, braces or slashes.
func ValidIndex(name string) bool { return indexName.MatchString(name) }

// EditedOrigin is a version whose files were changed on the server, on the page
// Files or with SFTP, and then published.
const EditedOrigin = "edited"

func (s Static) Validate() error {
	uploads := []string{"zip", "github", "ci", EditedOrigin}
	switch {
	case s.Rule == TerminalRule && s.Origin != "terminal", s.Rule == UploadRule && !slices.Contains(uploads, s.Origin),
		s.Rule != TerminalRule && s.Rule != UploadRule,
		s.Missing != "" && s.Missing != MissingPage && s.Missing != NoMissingPage,
		len(s.Revision) > 200 || len(s.Name) > 500, s.Folder != "" && ValidFolder(s.Folder) != nil:
		return errors.New("invalid record of a static version")
	case !ValidIndex(s.Index):
		return StaticIndex
	case s.SPA && s.Missing == MissingPage:
		return StaticPage
	}
	return nil
}

// served is what visitors can notice.
func (s Static) served() Static {
	if s.Missing == NoMissingPage {
		s.Missing = ""
	}
	return Static{Index: s.Index, SPA: s.SPA, Missing: s.Missing, Clean: s.Clean}
}

// Revision is the commit, or the digest of the ZIP, that a version was made of.
func (c Candidate) Revision() string { return cmp.Or(c.Tree.Revision, c.Static.Revision) }

// IndexFile is the file that a folder of this version shows.
func IndexFile(c Candidate) string {
	if c.Static.Index != "" {
		return c.Static.Index
	}
	return StaticIndexFile
}

// SinglePage reports whether a version shows its index file at an unknown
// address. One from before inventory 37 follows what was saved for the site.
func (s Site) SinglePage(c Candidate) bool {
	if c.Static.Chosen() {
		return c.Static.SPA
	}
	return s.SPA
}

// StaticError is a refusal code for the files of a static site.
type StaticError string

const (
	StaticProgram StaticError = "static_program"
	StaticLink    StaticError = "static_link"
	StaticIndex   StaticError = "static_index"
	StaticPage    StaticError = "static_missing_page"
	StaticUpgrade StaticError = "static_upgrade"
	StaticRemoved StaticError = "static_removed"
	StaticFolder  StaticError = "static_folder"
	StaticProject StaticError = "static_project"
)

func (e StaticError) Error() string {
	switch e {
	case StaticProgram:
		return "these files have a program such as a .php file, and visitors could read its text; a static site cannot run it"
	case StaticLink:
		return "these files have a link; replace it with the file itself"
	case StaticIndex:
		return "choose an HTML file at the top of the public folder as the index file, with letters, digits, dots, dashes and underscores in its name"
	case StaticPage:
		return "the public folder has no 404.html, or the site is a single-page application, which shows its start page instead"
	case StaticUpgrade:
		return "this change of a static site needs inventory schema 37"
	case StaticFolder:
		return "Keelstead kept only the public folder of these files; choose another one when you send files again"
	case StaticProject:
		return "this looks like a project, not a finished build; choose the folder with the built files, or build it in CI"
	case StaticRemoved:
		return "the files of this version were removed; deploy them again"
	}
	return string(e)
}
