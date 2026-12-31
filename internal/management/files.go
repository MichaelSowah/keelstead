// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/site"
)

// Direct requests about files. None of them is in the job queue, and nothing
// that is online changes.
const (
	UploadBegin   = "upload_begin"
	UploadPiece   = "upload_piece"
	UploadFinish  = "upload_finish"
	UploadCancel  = "upload_cancel"
	CheckBegin    = "check_begin"
	CheckStop     = "check_stop"
	CommitsLookup = "commits_lookup"
	PHPInstall    = "php_install"
	// SaveSource is the queued change of where the files of a site come from.
	SaveSource = "source-save"
)

const (
	// PieceSize is what one request carries of a ZIP. In its two envelopes it
	// fits into MaxSettingFrame.
	PieceSize = 96 << 10
	// MaxUpload is the largest ZIP.
	MaxUpload = 100 << 20
)

// FilesAction reports a direct request about files.
func FilesAction(action string) bool {
	return slices.Contains([]string{UploadBegin, UploadPiece, UploadFinish, UploadCancel, CheckBegin, CheckStop, CommitsLookup, PHPInstall}, action)
}

// FilesRead reports a read of an upload, a check, the files of a site or the
// access secrets.
func FilesRead(action string) bool {
	return action == "upload" || action == "check" || action == "files" || action == "access"
}

// Upload is a ZIP on its way. State is "sending" or "done". After a lost
// connection the browser goes on with piece Next.
type Upload struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Sent      int64  `json:"sent"`
	State     string `json:"state"`
	Piece     int64  `json:"pieceSize"`
	Next      int64  `json:"next"`
	ExpiresAt string `json:"expiresAt"`
}

// UploadInput begins one, and with the SHA-256 of the whole file ends it.
type UploadInput struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// CheckInput asks for a check. A site that exists has its source saved, so only
// the form for a new site names one here.
type CheckInput struct {
	// Source is git, files, online or SourceWorking.
	Source     string           `json:"source"`
	Repository string           `json:"repository"`
	Branch     string           `json:"branch"`
	Folder     string           `json:"projectFolder"`
	Commit     string           `json:"commit"`
	Upload     string           `json:"uploadId"`
	PHP        string           `json:"phpVersion"`
	Writable   []WritableFolder `json:"writableFolders"`
	// Type is only for a new site, and empty for PHP. A Node.js site has its
	// version and its start command instead of the version of PHP. A static site
	// has none of them, and no writable folders.
	Type  string `json:"type"`
	Node  string `json:"nodeVersion"`
	Start string `json:"startCommand"`
}

// Commit is one commit at GitHub.
type Commit struct {
	ID      string `json:"id"`
	ShortID string `json:"shortId"`
	Message string `json:"message"`
	Author  string `json:"author"`
	At      string `json:"at"`
	URL     string `json:"url"`
	Online  bool   `json:"online"`
}

// CommitList are the newest commits of the branch that are not online, the
// newest first. Online is the one that is, if the branch still has it nearby.
// More says that there are older ones that are not online either.
type CommitList struct {
	Repository string   `json:"repository"`
	Branch     string   `json:"branch"`
	Items      []Commit `json:"items"`
	Online     *Commit  `json:"online,omitempty"`
	More       bool     `json:"more,omitempty"`
	CheckedAt  string   `json:"checkedAt"`
}

// CheckRefusal says why files cannot be used. Entry is a name from the archive.
// Limit and Found are a limit and the measured value, in bytes for "sent",
// "unpacked" and "disk". Until is when GitHub accepts requests again.
type CheckRefusal struct {
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
	Entry  string `json:"entry,omitempty"`
	Limit  int64  `json:"limit,omitempty"`
	Found  int64  `json:"found,omitempty"`
	Until  string `json:"until,omitempty"`
	// Command must be run once as root on the server.
	Command string `json:"command,omitempty"`
	// Composer names the host and the package, with the version of a harmful
	// one. Reason is then a sentence, or for a limit what it counts.
	Host    string `json:"host,omitempty"`
	Package string `json:"package,omitempty"`
	Version string `json:"version,omitempty"`
	// The project needs this PHP version, or this extension. PHP was tried.
	Extension string   `json:"extension,omitempty"`
	Needs     string   `json:"needs,omitempty"`
	PHP       string   `json:"php,omitempty"`
	Available []string `json:"available,omitempty"`
	// Packages are those that a Node.js build lacks, or that were compiled for
	// other systems.
	Packages []BuildPackage `json:"packages,omitempty"`
	// Output is the end of what Composer wrote, without secrets.
	Output    string `json:"output,omitempty"`
	OutputCut bool   `json:"outputCut,omitempty"`
	// Text is for the terminal. The dashboard has its own.
	Text string `json:"-"`
}

func (r *CheckRefusal) Error() string {
	if r.Text != "" {
		return r.Text
	}
	return r.Code
}

func (r *CheckRefusal) describe(body map[string]any) {
	if r == nil {
		return
	}
	for name, text := range map[string]string{"reason": r.Reason, "entry": r.Entry, "until": r.Until, "command": r.Command, "host": r.Host, "package": r.Package, "version": r.Version} {
		if text != "" {
			body[name] = text
		}
	}
	if r.Limit != 0 || r.Found != 0 {
		body["limit"], body["found"] = r.Limit, r.Found
	}
}

// BuildPackage is one of node_modules. Systems are those that it was compiled
// for, such as macos, windows, alpine, amd64 or node-137.
type BuildPackage struct {
	Name    string   `json:"name"`
	Systems []string `json:"systems,omitempty"`
}

// CheckStep is one line of the progress: "get", "unpack" or "packages". State is
// "waiting", "running", "done", "skipped" or "failed".
type CheckStep struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// CheckNotice is something the developer should know. Items is not complete if
// Total is larger.
type CheckNotice struct {
	Code  string   `json:"code"`
	Items []string `json:"items"`
	Total int      `json:"total"`
}

// Packages says where vendor came from: "sent", "installed" or "none".
type Packages struct {
	State string `json:"state"`
	Count int    `json:"count"`
}

// Detected are values that the project suggests for the form. Commands are those
// that create files, and Migration is null if there is none.
type Detected struct {
	Preset    string           `json:"preset"`
	Root      string           `json:"rootFolder"`
	Writable  []WritableFolder `json:"writableFolders"`
	Commands  []CommandLine    `json:"fileCommands"`
	Migration *CommandLine     `json:"migration"`
	Health    string           `json:"healthPath"`
	// Node and Start are for a Node.js build. Both can be empty.
	Node  string `json:"nodeVersion,omitempty"`
	Start string `json:"startCommand,omitempty"`
}

// StartFolders are the folders with an index.php, those with the fewest levels
// first. An empty list says that there is none. Levels is how deep the list
// goes: nothing is known about a folder with more.
type StartFolders struct {
	Folders []string `json:"folders"`
	Levels  int      `json:"levels"`
}

// FileCheck is a check that goes on, or its result. State is "running",
// "ready", "failed" or "stopped". Changed says that the branch or the settings
// changed since: then it has to be made again before a deployment.
type FileCheck struct {
	ID         string           `json:"id"`
	Site       string           `json:"environmentId,omitempty"`
	Source     string           `json:"source"`
	State      string           `json:"state"`
	Steps      []CheckStep      `json:"steps"`
	StartedAt  string           `json:"startedAt"`
	FinishedAt string           `json:"finishedAt,omitempty"`
	ExpiresAt  string           `json:"expiresAt"`
	PHP        string           `json:"phpVersion"`
	Node       string           `json:"nodeVersion,omitempty"`
	Command    string           `json:"startCommand,omitempty"` // The one whose file was looked for.
	Repository string           `json:"repository,omitempty"`
	Branch     string           `json:"branch,omitempty"`
	Folder     string           `json:"projectFolder,omitempty"`
	Commit     *Commit          `json:"commit,omitempty"`
	File       string           `json:"fileName,omitempty"`
	Reported   string           `json:"reportedCommit,omitempty"` // What CI says. Nobody can prove it.
	Files      int              `json:"files"`
	Bytes      int64            `json:"bytes"`
	Packages   *Packages        `json:"packages,omitempty"`
	Migrations []string         `json:"migrations"`
	Notices    []CheckNotice    `json:"notices"`
	Writable   []WritableFolder `json:"writableFolders"`
	Detected   *Detected        `json:"detected,omitempty"`
	// Start is only there for a new site, whose form has the folder to serve.
	Start *StartFolders `json:"startFolders,omitempty"`
	// Folders are those that a new site can write in: all but vendor.
	Folders *StartFolders `json:"projectFolders,omitempty"`
	// Directories are the folders that it can serve, "." first.
	Directories []string `json:"directories,omitempty"`
	// Public are the finished sites among the files, for a static site.
	Public  []PublicFolder `json:"publicFolders,omitempty"`
	Refusal *CheckRefusal  `json:"refusal,omitempty"`
	Changed string         `json:"changed,omitempty"`
}

// PublicFolder is one of them. SPA is a suggestion, and Digest names the files
// that visitors would get.
type PublicFolder struct {
	Path   string   `json:"path"`
	HTML   []string `json:"htmlFiles"`
	SPA    bool     `json:"spa"`
	Digest string   `json:"digest"`
}

// ProjectReview is what the review of a deployment says about files. All of it
// is in the digest of the plan, so exactly this goes online.
type ProjectReview struct {
	// Project is the check whose files go online, as it is now.
	Project *FileCheck `json:"project,omitempty"`
	// CurrentPHP is the version that the site runs now.
	CurrentPHP string `json:"currentPhpVersion,omitempty"`
	// CurrentNode is the same for a Node.js site.
	CurrentNode string `json:"currentNodeVersion,omitempty"`
	// Writable are the writable folders of the new version.
	Writable []WritableFolder `json:"writableFolders,omitempty"`
}

// SiteFiles is the page of a site that runs files. Reason says why it cannot,
// and Upgrade is then the command that has to run first.
type SiteFiles struct {
	Source  site.Source `json:"source"`
	Reason  string      `json:"reason,omitempty"`
	Upgrade string      `json:"upgrade,omitempty"`
	PHP     []string    `json:"phpVersions"`
	Version string      `json:"phpVersion"`
	// Node are the versions for a Node.js site, and NodeVersion is its own. Such
	// a site has none of PHP.
	Node        []string `json:"nodeVersions,omitempty"`
	NodeVersion string   `json:"nodeVersion,omitempty"`
	// Start is the command of the version online.
	Start string `json:"startCommand,omitempty"`
	// Newer is there when this release has a newer image of the same version.
	Newer  *NewerImage `json:"newerImage,omitempty"`
	Checks []FileCheck `json:"checks"`
}

// NewerImage has the exact versions of PHP or Node.js in both images. They can be the same,
// because an image also has other programs.
type NewerImage struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// PHPImage is a version of PHP or Node.js in this release, and has one of the
// two. State is "available", "installing"
// or "installed" for its newest image, or "unknown" if Docker does not answer.
// Reason is "install_failed" if the last attempt since the start of the agent
// did not work.
type PHPImage struct {
	PHP          string    `json:"phpVersion,omitempty"`
	Node         string    `json:"nodeVersion,omitempty"`
	Version      string    `json:"version,omitempty"`
	SupportUntil string    `json:"supportUntil,omitempty"`
	ImageDate    string    `json:"imageDate,omitempty"`
	State        string    `json:"state"`
	Reason       string    `json:"reason,omitempty"`
	Sites        []PHPSite `json:"sites"`
}

// PHPSite is a site or staging copy whose version from files runs on one of the
// images. Newer says that there is a newer one of the same version.
type PHPSite struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	Newer  bool   `json:"newerImage,omitempty"`
}

var (
	phpVersion  = regexp.MustCompile(`^8\.[0-9]{1,2}$`)
	nodeVersion = regexp.MustCompile(`^[1-9][0-9]$`)
)

// PHPVersion reports a version such as 8.5.
func PHPVersion(v string) bool { return phpVersion.MatchString(v) }

// NodeVersion reports a version such as 26.
func NodeVersion(v string) bool { return nodeVersion.MatchString(v) }

// ParseUpload reads the body of upload_begin and upload_finish.
func ParseUpload(action string, raw []byte) (in UploadInput, ok bool) {
	f := exactObject(raw, &in)
	if in.Size <= 0 {
		return in, false
	}
	if action == UploadBegin {
		return in, len(f) == 2 && f["name"] && f["size"] && in.Name != "" && len(in.Name) <= 255 && printable(in.Name) && !strings.ContainsAny(in.Name, `/\`)
	}
	sum, err := hex.DecodeString(in.SHA256)
	return in, len(f) == 2 && f["size"] && f["sha256"] && err == nil && len(sum) == 32 && in.SHA256 == strings.ToLower(in.SHA256)
}

// ParseCheck reads a request for a check. It names the field that is wrong, if
// only its value is.
func ParseCheck(raw []byte, saved bool) (in CheckInput, field string, ok bool) {
	f := exactObject(raw, &in)
	if f == nil {
		return in, "", false
	}
	take := func(name string) bool { found := f[name]; delete(f, name); return found }
	node := take("nodeVersion")
	if node && !nodeVersion.MatchString(in.Node) {
		return in, "nodeVersion", false
	}
	if take("startCommand") {
		if _, err := site.ParseStart(in.Start); err != nil {
			return in, "startCommand", false
		}
		node = true
	}
	// Only the server knows the type of a site that exists.
	if take("type") && (saved || in.Type != "node" && in.Type != "php" && in.Type != "static") || node && (!saved && in.Type != "node" || f["phpVersion"]) {
		return in, "", false
	}
	if in.Type == "node" && (in.Source != "files" || f["phpVersion"]) {
		return in, "", false // A repository has no finished build.
	}
	if in.Type == "static" && (f["phpVersion"] || f["writableFolders"]) {
		return in, "", false
	}
	if !take("source") || in.Source != "git" && in.Source != "files" && in.Source != "online" && in.Source != SourceWorking {
		return in, "", false
	}
	if in.Source == SourceWorking {
		return in, "", saved && len(f) == 0
	}
	if in.Source == "online" {
		// The files of the version that is online, for another PHP image.
		if version := take("phpVersion"); version && !phpVersion.MatchString(in.PHP) {
			return in, "phpVersion", false
		}
		return in, "", saved && len(f) == 0
	}
	git := in.Source == "git"
	upload, commit := take("uploadId"), take("commit")
	if git == upload || upload && !backup.ValidID(in.Upload) || commit && (!git || !github.ValidCommit(in.Commit)) {
		return in, "", false
	}
	version, writable := take("phpVersion"), take("writableFolders")
	if !saved {
		if repository := take("repository"); repository != git {
			return in, "", false
		}
		if branch := take("branch"); branch && !git {
			return in, "", false
		}
		take("projectFolder")
	}
	if len(f) != 0 {
		return in, "", false
	}
	if git && !saved {
		source, wrong := ParseSource(in.Repository, in.Branch, in.Folder, true)
		if wrong != "" {
			return in, wrong, false
		}
		in.Repository = source.Repository
	}
	if in.Folder != "" && !validProject(in.Folder) {
		return in, "projectFolder", false
	}
	if version && !phpVersion.MatchString(in.PHP) {
		return in, "phpVersion", false
	}
	if writable {
		if in.Writable, ok = parseFolders(raw, "writableFolders"); !ok {
			return in, "writableFolders", false
		}
	}
	return in, "", true
}

// ParsePHPInstall reads which version of PHP or Node.js to bring to the server.
// Only one of PHP has a dot.
func ParsePHPInstall(raw []byte) (version string, ok bool) {
	var in struct {
		PHP  string `json:"phpVersion"`
		Node string `json:"nodeVersion"`
	}
	f := exactObject(raw, &in)
	return in.PHP + in.Node, len(f) == 1 && (phpVersion.MatchString(in.PHP) || nodeVersion.MatchString(in.Node))
}

func validProject(folder string) bool { return folder != "." && site.ValidFolder(folder) == nil }

// ParseSource checks where files come from and names the wrong field. Only a new
// site may leave the branch to GitHub.
func ParseSource(repository, branch, folder string, open bool) (out site.Source, field string) {
	if repository != "" {
		clean, ok := github.ParseRepository(repository)
		if !ok {
			return out, "repository"
		}
		repository = clean
	}
	if branch == "" && repository != "" && !open || branch != "" && (repository == "" || !github.ValidBranch(branch)) {
		return out, "branch"
	}
	if folder != "" && !validProject(folder) {
		return out, "projectFolder"
	}
	return site.Source{Repository: repository, Branch: branch, Folder: folder}, ""
}

// parseSourceSave reads the change of a source. An empty repository means ZIP
// files.
func parseSourceSave(preview bool, raw []byte) (in Confirmation, field string, ok bool) {
	f := exactObject(raw, &in)
	if f == nil || !f["source"] || in.Source == nil {
		return in, "", false
	}
	if preview && len(f) != 1 || !preview && (len(f) != 3 || !f["expectedRevision"] || in.Expected < 0 || !f["planDigest"] || !PlanHash.MatchString(in.Plan)) {
		return in, "", false
	}
	source, field := ParseSource(in.Source.Repository, in.Source.Branch, in.Source.Folder, false)
	if field != "" {
		return in, field, false
	}
	in.Source = &source
	return in, "", true
}

// EmptyBody accepts {} alone.
func EmptyBody(raw []byte) bool { return len(raw) <= 16 && strings.TrimSpace(string(raw)) == "{}" }

// ParseCommits reads whether the button asks. Otherwise an answer that is a few
// minutes old is good enough.
func ParseCommits(raw []byte) (now, ok bool) {
	var in struct {
		Now bool `json:"now"`
	}
	f := exactObject(raw, &in)
	return in.Now, f != nil && (len(f) == 0 || len(f) == 1 && f["now"])
}

// parseFiles fills q for a direct request about files.
func parseFiles(r *http.Request, q *Request) (mine bool, refused SetupError) {
	const files, sites = "/api/v1/files/", "/api/v1/environments/"
	var action, id string
	var piece *int64
	if tail, ok := strings.CutPrefix(r.URL.Path, files); ok {
		mine = true
		parts := strings.Split(tail, "/")
		switch {
		case tail == "uploads":
			action = UploadBegin
		case tail == "checks":
			action = CheckBegin
		case tail == "php":
			action = PHPInstall
		case len(parts) == 3 && parts[0] == "uploads" && (parts[2] == "finish" || parts[2] == "cancel"):
			action, id = "upload_"+parts[2], parts[1]
		case len(parts) == 3 && parts[0] == "checks" && parts[2] == "stop":
			action, id = CheckStop, parts[1]
		case len(parts) == 4 && parts[0] == "uploads" && parts[2] == "pieces":
			n, err := strconv.ParseInt(parts[3], 10, 64)
			if err != nil || n < 0 || strconv.FormatInt(n, 10) != parts[3] {
				return
			}
			action, id, piece = UploadPiece, parts[1], &n
		}
	} else if tail, ok = strings.CutPrefix(r.URL.Path, sites); ok {
		target, name, _ := strings.Cut(tail, "/")
		switch name {
		case "files/check":
			action, id = CheckBegin, target
		case "files/commits":
			action, id = CommitsLookup, target
		}
		mine = action != ""
	}
	if action == "" || strings.Contains(r.URL.Path, "/"+files) || id != "" && !backup.ValidID(id) || id == "" && action != UploadBegin && action != CheckBegin && action != PHPInstall ||
		len(r.Header.Values("Idempotency-Key")) != 0 || len(r.Header.Values("Content-Type")) != 1 {
		return
	}
	want, limit := "application/json", int64(4096)
	if action == UploadPiece {
		want, limit = "application/octet-stream", PieceSize
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != want {
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(data)) > limit || len(data) == 0 {
		return
	}
	ok := true
	switch action {
	case UploadBegin, UploadFinish:
		_, ok = ParseUpload(action, data)
	case UploadCancel, CheckStop:
		ok = EmptyBody(data)
	case CommitsLookup:
		_, ok = ParseCommits(data)
	case PHPInstall:
		_, ok = ParsePHPInstall(data)
	case CheckBegin:
		var field string
		if _, field, ok = ParseCheck(data, id != ""); field != "" {
			refused = SetupError{Code: "invalid", Field: field}
		}
	}
	if ok && (action == UploadPiece || utf8.Valid(data)) {
		q.Action, q.Target, q.Revision, q.Body = action, id, piece, data
	}
	return
}
