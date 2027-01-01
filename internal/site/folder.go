// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

var folderPath = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}(/[A-Za-z0-9_][A-Za-z0-9._-]{0,63}){0,7}$`)

// buildPath also takes hidden folders such as .next/cache.
var buildPath = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9._-]{0,63}(/[A-Za-z0-9_.][A-Za-z0-9._-]{0,63}){0,7}$`)

// validBuildFolder checks a folder that a program writes in and nobody serves.
// An SFTP account has a link .home beside these folders.
func validBuildFolder(value string) bool {
	top, _, _ := strings.Cut(strings.ToLower(value), "/")
	return len(value) <= 200 && top != ".home" && top != ".home.new" && buildPath.MatchString(value) && !slices.ContainsFunc(strings.Split(value, "/"), func(part string) bool {
		return part == "." || part == ".." || strings.EqualFold(part, ".git")
	})
}

// FolderDepth is the number of levels ValidFolder accepts. Routes contain
// one lookup pattern per level.
const FolderDepth = 8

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
	return c.Image == o.Image && c.Digest == o.Digest && c.Folder == o.Folder && c.Files == o.Files && c.Tree.same(o.Tree) && c.Static.served() == o.Static.served()
}

// Bundle is the digest of the published files a release of a direct site
// needs. Containers and proxies without files have none.
func (s Spec) Bundle(c Candidate) string {
	switch s.Type {
	case "static":
		return c.Digest
	case "proxy":
		return c.Files
	}
	return ""
}

// CommandFolder is where workers, schedulers and one-off commands start.
// PHP commands stay in the application directory. Its folder is only the
// document root. Direct sites have no commands.
func (s Spec) CommandFolder(c Candidate) string {
	switch s.Type {
	case "go", "node", "python", "docker":
		return c.Folder
	}
	return ""
}

// PlainFolder keeps one spelling of a choice. A dot is the default of every
// type except PHP, where it moves the document root.
func (s Spec) PlainFolder(folder string) string {
	if folder == "." && s.Type != "php" {
		return ""
	}
	return folder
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

// FolderError is a refusal code shared by the engine, the static files and
// the agent. The message tells an operator what to change.
type FolderError string

const (
	FolderMissing     FolderError = "folder_missing"
	FolderLink        FolderError = "folder_link"
	FolderUnreadable  FolderError = "folder_unreadable"
	FolderUnsupported FolderError = "folder_unsupported"
	FolderSetting     FolderError = "folder_setting"
	FolderIndex       FolderError = "folder_index"
	FolderHealth      FolderError = "folder_health"
	FolderUpgrade     FolderError = "folder_upgrade"
	FolderAmbiguous   FolderError = "folder_ambiguous"
	FolderFiles       FolderError = "folder_files"
	FolderSame        FolderError = "folder_same"
	FolderStaging     FolderError = "folder_staging"
)

func (e FolderError) Error() string {
	switch e {
	case FolderMissing:
		return "this release has no folder with that name"
	case FolderLink:
		return "that folder is a link; choose the real folder"
	case FolderUnreadable:
		return "the application cannot open that folder; fix its permissions in the image"
	case FolderUnsupported:
		return "this image does not support choosing a folder; it needs a working directory such as /app and, for PHP, the standard FrankenPHP configuration"
	case FolderSetting:
		return "remove SERVER_ROOT, SERVER_NAME, FRANKENPHP_CONFIG and Caddy settings from the environment first; the image sets them"
	case FolderIndex:
		return "that folder needs an index.html file"
	case FolderHealth:
		return "a file at the health check path would hide the application's own answer; remove or rename it"
	case FolderUpgrade:
		return "choosing a folder requires inventory schema 28; run keelstead inventory upgrade --to=28 first"
	case FolderAmbiguous:
		return "a kept release or open candidate of this site uses a folder; add --root=FOLDER or --default-root"
	case FolderFiles:
		return "a reverse proxy needs uploaded files before choosing a folder"
	case FolderSame:
		return "the active release already uses that folder"
	case FolderStaging:
		return "change the folder on the staging copy, then promote it"
	}
	return string(e)
}

// FolderCode reports whether a refusal code is one of FolderError, FoldersError,
// FilesError, StaticError or OriginError. Every known code has its own message.
func FolderCode(code string) bool {
	return FolderError(code).Error() != code || FoldersError(code).known() || FilesError(code).Error() != code || StaticError(code).Error() != code || startCode(code) || OriginError(code).Error() != code
}

// FolderVariable tells the standard FrankenPHP configuration what to serve.
const FolderVariable = "SERVER_ROOT"

// ServerVariable reports whether that configuration inserts the variable.
// Each one can add a website or change its document root.
func ServerVariable(name string) bool {
	switch name {
	case FolderVariable, VisitorVariable, "SERVER_NAME", "FRANKENPHP_CONFIG",
		"CADDY_GLOBAL_OPTIONS", "CADDY_EXTRA_CONFIG", "CADDY_SERVER_EXTRA_DIRECTIVES",
		"MERCURE_TRUSTED_ISSUERS", "MERCURE_EXTRA_DIRECTIVES":
		return true
	}
	return false
}

var plainPath = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)

// PlainPath reports whether an image's directory can be displayed and is one
// word in a server configuration. web/src/folders.ts has the same rule.
func PlainPath(dir string) bool { return len(dir) <= 4096 && plainPath.MatchString(dir) }

// FolderWarning explains a choice that is allowed but often unintended.
func (s Spec) FolderWarning(folder string) string {
	if s.Type == "php" && folder == "." {
		return "Visitors may be able to download project files such as composer.json. Use the public folder if your application has one."
	}
	return ""
}
