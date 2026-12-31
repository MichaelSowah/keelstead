// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// OwnImage are the choices of a Docker site since inventory 39. A site from
// before has none of them and keeps working as it always did.
type OwnImage struct {
	// Managed says that every new version has a saved list of its folders.
	Managed bool `json:",omitzero"`
	// Overlap lets the old version run until the new one is online, although
	// both write in the same folders.
	Overlap bool `json:",omitzero"`
	// Clients gives the site the usual names for its database on both engines.
	Clients bool `json:",omitzero"`
}

// Listed reports a version of a finished image with a saved list of folders.
// The list is there also when it is empty.
func (c Candidate) Listed() bool { return c.Tree.Files == "" && c.Tree.Folders != "" }

// HasContents reports a version whose containers must match a saved list.
func (c Candidate) HasContents() bool { return c.FromFiles() || c.Listed() }

// TakesFolders checks a list for the next version of this site.
func (s Site) TakesFolders(list []Folder) error {
	if s.Type == "docker" {
		return ValidKept(list)
	}
	return s.Active.TakesFolders(list)
}

// StopsFirst reports whether the version online has to stop before this one
// starts, because both would write in the same folders.
func (s Site) StopsFirst(next Candidate) bool {
	if s.Overlap || !next.Listed() {
		return false
	}
	list, err := next.WritableFolders()
	return err != nil || len(list) > 0
}

// FirstStart is how long such an application may take until it answers. At its
// first start it makes its tables, which took Ghost two minutes.
var FirstStart = 5 * time.Minute

// StartTime is how long a version of this site may take until its health page
// answers well.
func (s Site) StartTime() time.Duration {
	if s.Managed || s.Candidate.Listed() {
		return FirstStart
	}
	return ReadyTime
}

// MoreTime is what a limit for a whole change needs beside the usual time.
func (s Site) MoreTime() time.Duration { return max(0, s.StartTime()-ReadyTime) }

var keptPath = regexp.MustCompile(`^(/[A-Za-z0-9_.][A-Za-z0-9._-]{0,63}){1,8}$`)

// systemFolders belong to the image or to Keelstead, with all that is in them.
// The image could not start, or a site could replace what Keelstead gives it.
var systemFolders = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/tmp", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/usr", "/boot", "/root", "/uploads", "/keelstead", "/var/lib/mysql", "/var/lib/postgresql", Socket, MySQLSocket,
	"/etc/hosts", "/etc/hostname", "/etc/resolv.conf", "/etc/passwd", "/etc/group", "/etc/ssl"}

// validKeptPath checks where a container of a finished image sees a kept
// folder. An application can have its settings in a folder below /etc.
func validKeptPath(value string) bool {
	name := strings.ToLower(value)
	return len(value) <= 200 && keptPath.MatchString(value) && path.Clean(value) == value && !strings.HasSuffix(name, ".sock") &&
		!slices.ContainsFunc(systemFolders, func(folder string) bool { return inside(name, folder) || inside(folder, name) })
}

// ValidKept checks the kept folders of a Docker site. All of them belong to the
// site, because nothing could fill a folder that is new for each version.
func ValidKept(list []Folder) error {
	if len(list) > WritableFolders {
		return FoldersMany
	}
	for i, f := range list {
		if !f.Kept || !validKeptPath(f.Path) {
			return FoldersInvalid
		}
		name := strings.ToLower(f.Path)
		for _, o := range list[:i] {
			if other := strings.ToLower(o.Path); inside(name, other) || inside(other, name) {
				return FoldersNested
			}
		}
	}
	return nil
}

// KnownFolders is what the inventory and backups ask about a list, whose
// version has passed its own rule. A site has folders in its project or full
// paths, never both.
func KnownFolders(list []Folder, root string) error {
	if len(list) > 0 && path.IsAbs(list[0].Path) {
		return ValidKept(list)
	}
	return FoldersFit(list, root)
}

// VolumeError refuses an image that keeps data in a folder nobody named. Path
// comes from the image. Inside is the kept folder that has it, if there is one:
// Docker would still make a hidden volume for it, whose data no backup has.
type VolumeError struct{ Path, Inside string }

func (e VolumeError) Error() string {
	if e.Inside != "" {
		return "this image keeps data in " + e.Path + " and mounts it apart from " + e.Inside + "; name exactly this folder"
	}
	return "this image keeps data in " + e.Path + "; add it as a kept folder"
}

// Code is the refusal for the dashboard, which shows Path with it.
func (e VolumeError) Code() string {
	if e.Inside != "" {
		return "volume_inside"
	}
	return "volume_missing"
}

// VolumeUnknown is VolumeError for a folder that can never be a kept one.
const VolumeUnknown FoldersError = "volume_system"

// TakesVolumes checks the folders that an image declares for data against the
// kept ones. Uploads says that the site has a folder at /uploads.
func TakesVolumes(declared []string, list []Folder, uploads bool) error {
	declared = slices.Clone(declared)
	slices.Sort(declared)
	for _, name := range declared {
		name = path.Clean(name) // As Docker does, so that /data/ is /data.
		if name == "/uploads" && uploads || slices.ContainsFunc(list, func(f Folder) bool { return f.Path == name }) {
			continue
		}
		if !validKeptPath(name) {
			return VolumeUnknown
		}
		e := VolumeError{Path: name}
		for _, f := range list {
			if inside(name, f.Path) {
				e.Inside = f.Path
			}
		}
		return e
	}
	return nil
}

var readOnlyPath = regexp.MustCompile(`(?i)(?:read-only file system|EROFS)[^\n/]{0,120}(/[A-Za-z0-9_./-]{1,200})|(/[A-Za-z0-9_./-]{1,200})['":,) ]{0,8}(?:is )?[^\n/]{0,40}(?:read-only file system|EROFS)`)

// ReadOnlyPath finds where a program tried to write outside its folders. The
// output is that of the application, so only a clean path leaves this function.
// It is a hint and allows nothing.
func ReadOnlyPath(output string) (at string, found bool) {
	for _, m := range readOnlyPath.FindAllStringSubmatch(output, 20) {
		found = true
		name := strings.TrimRight(m[1]+m[2], "./")
		if len(name) > 1 && keptPath.MatchString(name) && path.Clean(name) == name {
			return name, true
		}
	}
	lower := strings.ToLower(output)
	return "", found || strings.Contains(lower, "read-only file system") || strings.Contains(output, "EROFS")
}

var denied = regexp.MustCompile(`(?i)operation not permitted|permission denied|\bEPERM\b|\bEACCES\b|(?:must|needs? to|has to) (?:be )?(?:run|started|executed) (?:as|with) (?:the )?(?:root|administrator)`)

// WantsAdministrator reports a program that ended because it may not do
// something. Every site runs as the same user without rights.
func WantsAdministrator(output string) bool { return denied.MatchString(output) }
