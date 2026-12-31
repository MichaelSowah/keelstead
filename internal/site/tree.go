// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// A version from files has no code in its image. Keelstead shows the files to
// each of its containers in ProjectFolder, read-only.
const (
	ProjectFolder = "/app"
	// VisitorVariable tells the server in Keelstead's own PHP images which web
	// addresses lead into a writable folder. It never runs a file there.
	VisitorVariable = "KEELSTEAD_VISITOR_FILES"
	// WritableFolders is how many a version can have.
	WritableFolders = 8
	maxLeaveOut     = 32
)

// Tree is what a version from files has beside its image. All of it is empty for
// a finished image. Only text, so that two Candidates can still be compared.
type Tree struct {
	// Files is the digest of the prepared files in the private store. It is not
	// Candidate.Files: those are public, and Caddy itself serves them. It is
	// empty for a finished image with kept folders, see Candidate.Listed.
	Files string
	// Folders are the writable folders and Commands those that create files,
	// both as they were saved with the version.
	Folders  string `json:",omitzero"`
	Commands string `json:",omitzero"`
	// PHP are the settings of PHP, as PHPSettings.Encode writes them. Empty
	// means that the image decides.
	PHP string `json:",omitzero"`
	// Start is the command of a version whose image does not know what to run,
	// as EncodeStart writes it.
	Start string `json:",omitzero"`
	// WordPress is what the version has of it, as wordpress.Contents writes it.
	WordPress string `json:",omitzero"`
	// Origin and Revision say where the files came from, such as a commit. Name
	// is the ZIP, or the repository of the commit. They do not make another
	// version.
	Origin   string `json:",omitzero"`
	Revision string `json:",omitzero"`
	Name     string `json:",omitzero"`
	// Key names the folders per version, and Contents is what its containers
	// get. Both exist once the version has started on this server.
	Key      string `json:",omitzero"`
	Contents string `json:",omitzero"`
}

// Choice leaves out what belongs to one start on one server.
func (t Tree) Choice() Tree {
	t.Key, t.Contents = "", ""
	return t
}

func (t Tree) same(o Tree) bool {
	return t.Files == o.Files && t.Folders == o.Folders && t.Commands == o.Commands && t.PHP == o.PHP && t.Start == o.Start && t.WordPress == o.WordPress
}

// EncodeCommands returns the one text for the commands that create files.
func EncodeCommands(list []Command) string {
	if len(list) == 0 {
		return ""
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// FileCommands reads the commands that create files and checks them again. They
// follow the rules of the deploy commands, and start at number 1.
func (t Tree) FileCommands() ([]NumberedCommand, error) {
	if t.Commands == "" {
		return nil, nil
	}
	var set CommandSet
	if err := json.Unmarshal([]byte(t.Commands), &set.Commands); err != nil || EncodeCommands(set.Commands) != t.Commands {
		return nil, errors.New("invalid commands that create files")
	}
	return set.List()
}

// CommandTime is what these commands may take together. Every start of the
// version can need it in addition to its own time.
func (t Tree) CommandTime() (all time.Duration) {
	list, _ := t.FileCommands()
	for _, c := range list {
		all += c.Duration()
	}
	return
}

// SameCode reports whether two releases run the same program. Two commits on
// one PHP image do not, so never compare the image alone.
func (c Candidate) SameCode(o Candidate) bool {
	return c.Image == o.Image && c.Tree.Files == o.Tree.Files
}

// FromFiles reports whether the code of this version comes from the store.
func (c Candidate) FromFiles() bool { return c.Tree.Files != "" }

// Reserves reports a variable that a site cannot set because Keelstead or the
// server in the image does. For a version that has started, that includes what
// an Addition sets.
func (c Candidate) Reserves(name string) bool {
	var list Contents
	_ = json.Unmarshal([]byte(c.Tree.Contents), &list) // Every start checks it.
	if c.FromFiles() && c.Tree.Start != "" {
		// Its program must answer where Keelstead asks. Spec.Reserves has the
		// names for the types other than Node.js.
		return name == "PORT" || name == "HOST" || name == "HOSTNAME" || list.Sets(name)
	}
	if ServerVariable(name) || !c.FromFiles() {
		return ServerVariable(name)
	}
	return name == "PHP_INI_SCAN_DIR" || name == "PHPRC" || list.Sets(name)
}

// sets reports a variable that an Addition set when the version started.
func (c Candidate) sets(name string) bool {
	var list Contents
	_ = json.Unmarshal([]byte(c.Tree.Contents), &list) // Every start checks it.
	return list.Sets(name)
}

// SettingTaken refuses a variable that a version reserves, by its name.
func SettingTaken(name string) error {
	if ServerVariable(name) {
		return fmt.Errorf("%w: %s", FolderSetting, name)
	}
	if name == "PORT" {
		return fmt.Errorf("%w: %s; the port is in the settings of the site", FilesSetting, name)
	}
	return fmt.Errorf("%w: %s", FilesSetting, name)
}

// Folder is a writable folder inside the project. A kept one belongs to the
// site, like its uploads. Any other belongs to one version.
type Folder struct {
	Path string
	Kept bool
}

// Name is the folder on the disk. A path has no plus sign, so two paths never
// share a name, and none lies inside another even if the list changes later.
// No name starts with a dot, because the drafts beside these folders do.
func (f Folder) Name() string {
	name := strings.ReplaceAll(f.Path, "/", "+")
	if strings.HasPrefix(name, ".") {
		return "+" + name
	}
	return name
}

// Target is where the containers see it.
func (f Folder) Target() string {
	if path.IsAbs(f.Path) {
		return f.Path // Of a finished image, which has no project.
	}
	return path.Join(ProjectFolder, f.Path)
}

// FoldersError says which rule a list of writable folders breaks.
type FoldersError string

const (
	FoldersInvalid FoldersError = "writable_invalid"
	FoldersMany    FoldersError = "writable_many"
	FoldersNested  FoldersError = "writable_nested"
	FoldersServed  FoldersError = "writable_served"
	FoldersVendor  FoldersError = "writable_vendor"
	FoldersMissing FoldersError = "writable_missing"
	FoldersModules FoldersError = "writable_modules"
	FoldersStart   FoldersError = "writable_start"
	FoldersUnclear FoldersError = "writable_unclear"
	FoldersAddress FoldersError = "writable_address"
	FoldersFile    FoldersError = "writable_file"
	FoldersUsed    FoldersError = "writable_used"
	FoldersUnsafe  FoldersError = "writable_unsafe"
	// FoldersImage is for a path that a finished image has as a link or a file.
	FoldersImage FoldersError = "writable_image"
	// FoldersConflict is for a version of another site, such as staging.
	FoldersConflict FoldersError = "writable_conflict"
	// FoldersWaiting is the same for a new list while such a version waits.
	FoldersWaiting FoldersError = "writable_waiting"
)

// Why the data of a kept folder cannot be copied to staging.
const (
	FoldersRunning  FoldersError = "writable_running"
	FoldersLink     FoldersError = "writable_link"
	FoldersHardLink FoldersError = "writable_hard_link"
	FoldersSpecial  FoldersError = "writable_special"
	FoldersOwner    FoldersError = "writable_owner"
	FoldersMount    FoldersError = "writable_mount"
	FoldersDeep     FoldersError = "writable_deep"
	FoldersEntries  FoldersError = "writable_entries"
	FoldersLarge    FoldersError = "writable_large"
	FoldersWatches  FoldersError = "writable_watches"
	FoldersSpace    FoldersError = "writable_space"
	FoldersTime     FoldersError = "writable_time"
	FoldersChanged  FoldersError = "writable_changed"
)

func (e FoldersError) known() bool {
	return e == FoldersInvalid || e.Error() != FoldersInvalid.Error()
}

func (e FoldersError) Error() string {
	switch e {
	case FoldersMany:
		return "a site can have at most 8 writable folders"
	case FoldersNested:
		return "a writable folder cannot be inside another one"
	case FoldersServed:
		return "the root folder that visitors see cannot be writable"
	case FoldersVendor:
		return "vendor holds the code of packages and cannot be writable"
	case FoldersModules:
		return "node_modules holds the code of packages and cannot be writable"
	case FoldersUnclear:
		return "with writable folders, the start command must name its file and write options as --name=value, for example node --title=shop dist/main.js"
	case FoldersStart:
		return "this folder has the file that the start command runs and cannot be writable"
	case FoldersAddress:
		return "visitors would reach a writable folder at a web address that Keelstead cannot protect; change or remove that link"
	case FoldersFile:
		return "the project has a file or a link at this path, not a folder"
	case FoldersImage:
		return "the image has a link or a file at this path or on the way to it; choose the real folder"
	case FoldersUsed:
		return "a version that can still start, a container or the list of writable folders needs this folder"
	case FoldersUnsafe:
		return "this folder could not be copied safely"
	case FoldersConflict:
		return "a kept folder of this version does not fit beside the writable folders of the site; change that list first"
	case FoldersWaiting:
		return "a version that waits has a kept folder that does not fit beside this list; put it online or discard it first"
	case FoldersRunning:
		return "this folder can be copied, but production must be stopped first"
	case FoldersLink:
		return "this folder has a link, and a copy never follows or keeps one"
	case FoldersHardLink:
		return "this folder has a file with a second name"
	case FoldersSpecial:
		return "this folder has something that is no file and no folder"
	case FoldersOwner:
		return "this folder has something that belongs to another user"
	case FoldersMount:
		return "another disk is mounted in this folder"
	case FoldersDeep:
		return "this folder has more than 32 folders inside each other"
	case FoldersEntries:
		return "this folder has more than 200,000 files and folders"
	case FoldersLarge:
		return "this folder has more than 20 GiB"
	case FoldersWatches:
		return "this folder has more subfolders than this server can watch for changes"
	case FoldersSpace:
		return "there is not enough free disk space for the copy and the reserve"
	case FoldersTime:
		return "the copy took longer than two hours"
	case FoldersChanged:
		return "this folder changed during the copy"
	case VolumeUnknown:
		return "this image keeps data in a folder that belongs to the system, so Keelstead cannot run it"
	case FoldersMissing:
		return "a writable folder is not in the prepared files; prepare them again with the present list"
	}
	return "expected a writable folder inside the project such as storage or bootstrap/cache"
}

// inside reports whether a path is a folder or lies in it.
func inside(name, folder string) bool {
	return folder == "." || name == folder || strings.HasPrefix(name, folder+"/")
}

// ValidFolders checks the writable folders of a version that serves root. A
// folder inside another one would let a site replace part of its path with a
// link. Names that differ only in capital letters count as equal.
func ValidFolders(list []Folder, root string) error {
	return validFolders(list, root, func(name string) bool { return ValidFolder(name) == nil })
}

// FoldersFit also takes hidden folders such as .next/cache. That is the rule of a
// version with a start command, whose program serves the files itself. The
// inventory and backups ask only this, because a version has passed its own rule.
func FoldersFit(list []Folder, root string) error { return validFolders(list, root, validBuildFolder) }

// ValidWritable checks the name of one such folder, for work on its data.
func ValidWritable(name string) bool { return validBuildFolder(name) || validKeptPath(name) }

// Served is the root folder that visitors see. Those of a version with a start
// command see only what its program answers.
func (c Candidate) Served() string {
	if c.Tree.Start != "" {
		return ""
	}
	return c.Folder
}

func validFolders(list []Folder, root string, valid func(string) bool) error {
	if len(list) > WritableFolders {
		return FoldersMany
	}
	for i, f := range list {
		name := strings.ToLower(f.Path)
		if f.Path == "." || !valid(f.Path) {
			return FoldersInvalid
		}
		if inside(name, "vendor") {
			return FoldersVendor
		}
		if inside(strings.ToLower(root), name) {
			return FoldersServed
		}
		for _, o := range list[:i] {
			if other := strings.ToLower(o.Path); inside(name, other) || inside(other, name) {
				return FoldersNested
			}
		}
	}
	return nil
}

// ValidLeaveOut checks the subfolders that backups and copies leave out. Their
// paths start inside the kept folder.
func ValidLeaveOut(list []string) error {
	if len(list) > maxLeaveOut {
		return FoldersInvalid
	}
	for i, name := range list {
		if name == "." || ValidFolder(name) != nil || slices.Contains(list[:i], name) {
			return FoldersInvalid
		}
	}
	return nil
}

// EncodeFolders returns the one text for a list, whatever its order.
func EncodeFolders(list []Folder) string {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b Folder) int { return strings.Compare(a.Path, b.Path) })
	b, _ := json.Marshal(append([]Folder{}, list...))
	return string(b)
}

// WritableFolders reads the saved list and checks it again.
func (c Candidate) WritableFolders() ([]Folder, error) {
	var list []Folder
	if err := json.Unmarshal([]byte(c.Tree.Folders), &list); err != nil || EncodeFolders(list) != c.Tree.Folders {
		return nil, errors.New("invalid writable folders of a version")
	}
	return list, c.TakesFolders(list)
}

// TakesFolders checks a list of writable folders against the code of a version.
func (c Candidate) TakesFolders(list []Folder) error {
	if c.Listed() {
		return ValidKept(list)
	}
	if c.Tree.Start == "" {
		return ValidFolders(list, c.Folder)
	}
	words, err := c.Tree.StartWords()
	if err != nil {
		return err
	}
	if err = FoldersFit(list, c.Served()); err != nil {
		return err
	}
	return ValidStartFolders(list, words, c.WorkDir())
}

// Mount is one folder that a container gets from the server.
type Mount struct {
	Source, Target string
	Writable       bool `json:",omitzero"`
}

// Contents is everything that the containers of a version from files get beside
// the variables of the site. It is saved before the first one is made, and every
// later check compares a container with it. Values are never secret.
type Contents struct {
	Mounts []Mount
	Values []string `json:",omitempty"`
}

// Sets reports a variable that these contents give a container.
func (c Contents) Sets(name string) bool {
	return slices.ContainsFunc(c.Values, func(v string) bool { key, _, _ := strings.Cut(v, "="); return key == name })
}

// Addition is what a version can give its containers beside code and writable
// folders. The zero value adds nothing. All of it is on the saved list, so
// every check of a container covers it.
type Addition struct {
	// Name and Text are one read-only file. Folder is where the containers see
	// the folder that holds it and nothing else, such as /keelstead/php.
	Name, Folder string
	Text         []byte
	// Values are variables, never secret. A site cannot set the same names.
	Values []string
	// Temporary is where they see a writable folder on the disk, such as
	// /keelstead/tmp. It is empty when the version starts, and belongs to it.
	Temporary string
	// Files are more read-only files, each one in a folder of its own.
	Files []AddedFile
}

// AddedFile is one more file of an Addition. A program can be started by its name
// if Values has its folder in PATH.
type AddedFile struct {
	Name, Folder string
	Text         []byte
	Program      bool
}

// All lists every file of an addition.
func (a Addition) All() []AddedFile {
	if a.Name == "" {
		return a.Files
	}
	return append([]AddedFile{{Name: a.Name, Folder: a.Folder, Text: a.Text}}, a.Files...)
}

// Validate refuses what would hide another folder of the container.
func (a Addition) Validate() error {
	bad := errors.New("invalid addition to the containers of a version")
	if (a.Name == "") != (a.Folder == "") || a.Name == "" && len(a.Text) > 0 {
		return bad
	}
	var places []string
	if a.Temporary != "" {
		places = append(places, a.Temporary)
	}
	for _, f := range a.All() {
		if f.Name == "" || path.Base(f.Name) != f.Name || strings.HasPrefix(f.Name, ".") || strings.HasPrefix(f.Name, "/") {
			return bad
		}
		places = append(places, f.Folder)
	}
	for i, p := range places {
		if path.Clean(p) != p || !strings.HasPrefix(p, "/keelstead/") {
			return bad
		}
		if slices.ContainsFunc(places[:i], func(o string) bool { return inside(p, o) || inside(o, p) }) {
			return bad
		}
	}
	for _, v := range a.Values {
		if name, _, ok := strings.Cut(v, "="); !ok || name == "" || name == VisitorVariable || name == FolderVariable {
			return bad
		}
	}
	return nil
}

// Encode returns the one text for these contents, whatever their order.
func (c Contents) Encode() string {
	c.Mounts, c.Values = slices.Clone(c.Mounts), slices.Clone(c.Values)
	slices.SortFunc(c.Mounts, func(a, b Mount) int { return strings.Compare(a.Target, b.Target) })
	slices.Sort(c.Values)
	b, _ := json.Marshal(c)
	return string(b)
}

// SavedContents is the list that every container of this version must match. A
// version from files never starts without one.
func (c Candidate) SavedContents() (list Contents, err error) {
	if err = json.Unmarshal([]byte(c.Tree.Contents), &list); err != nil || list.Encode() != c.Tree.Contents {
		return list, errors.New("this version has no saved list of folders; deploy it again")
	}
	seen := map[string]bool{}
	for _, m := range list.Mounts {
		if !path.IsAbs(m.Source) || path.Clean(m.Source) != m.Source || !path.IsAbs(m.Target) || path.Clean(m.Target) != m.Target || m.Target == "/" || seen[m.Target] {
			return list, errors.New("invalid folder in the saved list of this version")
		}
		seen[m.Target] = true
	}
	if c.FromFiles() && !slices.ContainsFunc(list.Mounts, func(m Mount) bool { return m.Target == ProjectFolder && !m.Writable }) {
		return list, errors.New("the saved list of this version has no files")
	}
	return list, nil
}

// FilesError is a refusal code for a version from files.
type FilesError string

// Upgrade reports a code that goes away with a newer inventory.
func (e FilesError) Upgrade() bool {
	switch e {
	case FilesUpgrade, NodeUpgrade, FilesError(StaticUpgrade), PythonUpgrade, GoUpgrade, AppsUpgrade, ImageUpgrade:
		return true
	}
	return false
}

const (
	FilesUpgrade FilesError = "files_upgrade"
	FilesOnly    FilesError = "files_only"
	FilesImage   FilesError = "files_image"
	FilesType    FilesError = "files_type"
	FilesMissing FilesError = "files_missing"
	FilesBuild   FilesError = "files_unavailable"
	FilesCommand FilesError = "file_command_failed"
	FilesSetting FilesError = "files_setting"
	PHPUpgrade   FilesError = "php_upgrade"
	PHPImage     FilesError = "php_image"
	NodeUpgrade  FilesError = "node_upgrade"
	NodeSetting  FilesError = "node_setting"
	// PythonUpgrade is for any site of this type, also one from an image.
	PythonUpgrade FilesError = "python_upgrade"
	NodeUnclear   FilesError = "node_setting_unclear"
	// ProgramSetting is NodeSetting for the other types with a start command.
	ProgramSetting FilesError = "program_setting"
	// GoUpgrade is for a Go site from files.
	GoUpgrade FilesError = "go_upgrade"
	// AppsUpgrade is for WordPress.
	AppsUpgrade FilesError = "apps_upgrade"
	// ImageUpgrade is for a Docker site with the choices of OwnImage.
	ImageUpgrade FilesError = "docker_upgrade"
)

func (e FilesError) Error() string {
	switch e {
	case FilesUpgrade:
		return "a site from files requires inventory schema 33; run keelstead inventory upgrade --to=33 first"
	case FilesOnly:
		return "this site runs files on one of Keelstead's own images; deploy files, not a finished image"
	case FilesImage:
		return "this site runs finished images; create a new site for files"
	case FilesType:
		return "this type of site cannot take files from there; a PHP site needs a root folder such as public, and Node.js and Go sites take a finished build"
	case FilesMissing:
		return "the files of this version are no longer on this server; deploy its commit again"
	case PHPUpgrade:
		return "PHP settings require inventory schema 34; run keelstead inventory upgrade --to=34 first"
	case NodeUpgrade:
		return "this Node.js site needs inventory schema 36"
	case PythonUpgrade:
		return "a Python site needs inventory schema 38"
	case NodeSetting:
		return "this variable makes Node.js load code from a folder that the site can write; choose another place or remove it"
	case ProgramSetting:
		return "this variable makes the program load code from a folder that the site can write; choose another place or remove it"
	case GoUpgrade:
		return "a Go site from files needs inventory schema 38"
	case AppsUpgrade:
		return "WordPress needs inventory schema 39"
	case ImageUpgrade:
		return "a Docker site with kept folders needs inventory schema 39"
	case NodeUnclear:
		return "write options for Node.js as --name=value, and files that it loads as plain paths, for example --import=./instrument.mjs"
	case PHPImage:
		return "the image of this site sets PHP; only a site from files on one of Keelstead's PHP images has these settings"
	case FilesSetting:
		return "Keelstead sets this variable for a version from files; remove it from the environment of the site first"
	case FilesBuild:
		return "this part of deploying files is not built yet"
	case FilesCommand:
		return "a command that creates files did not end well, so this version did not start; the result of the change shows its output"
	}
	return string(e)
}

// Missing is the refusal for a version whose files are gone.
func (t Tree) Missing() error {
	if t.Origin == "zip" {
		return zipMissing{}
	}
	return FilesMissing
}

type zipMissing struct{}

func (zipMissing) Error() string {
	return "the files of this version are no longer on this server; upload and deploy the same ZIP again"
}
func (zipMissing) Unwrap() error { return FilesMissing }

// Source says where the next files of a site come from. Without a repository
// only a ZIP or CI brings them.
type Source struct {
	Repository string `json:"repository,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// Folder is the project inside the repository or ZIP, empty at the top.
	Folder string `json:"projectFolder,omitempty"`
}
