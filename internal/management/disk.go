// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/backup"
)

// Disk is the action of every request of the page Files. Its View says which.
// None waits in the job queue. docs/milestones/v0.4.7-api-files.md describes
// them.
const Disk = "disk"

// The requests. Those of DiskReads change no file that somebody
// wrote.
const (
	DiskPlaces   = "places"
	DiskList     = "list"
	DiskFolders  = "directories"
	DiskOpen     = "open"
	DiskRead     = "read"
	DiskTasks    = "tasks"
	DiskTrashed  = "trash-list"
	DiskTargets  = "targets"
	DiskLook     = "look"
	DiskOld      = "trash-open"
	DiskCreate   = "create"
	DiskRename   = "rename"
	DiskMode     = "mode"
	DiskMove     = "move"
	DiskCopy     = "copy"
	DiskCompress = "compress"
	DiskExtract  = "extract"
	DiskTrash    = "trash"
	DiskRestore  = "restore"
	DiskDelete   = "delete"
	DiskEmpty    = "empty"
	DiskUpload   = "upload"
	DiskPiece    = "piece"
	DiskFinish   = "finish"
	DiskCancel   = "cancel"
	DiskClear    = "clear"
	DiskWorking  = "working"
	DiskEdit     = "edit"
	DiskReset    = "reset"
)

const (
	// MaxDiskFile is the largest file that a page uploads or downloads.
	MaxDiskFile = 100_000_000
	// MaxDiskText is the largest text that a page edits.
	MaxDiskText = 1_000_000
	// DiskReadSize is what one request reads of a file.
	DiskReadSize = 512 << 10
	// MaxDiskItems is how many entries one request can name.
	MaxDiskItems = 500
	// TrashDays is how long the trash keeps a file.
	TrashDays = 30
)

// diskFields are the fields of each request. A name with a question mark can be
// missing.
var diskFields = map[string][]string{
	DiskPlaces: {}, DiskFolders: {}, DiskTasks: {}, DiskTargets: {}, DiskEmpty: {}, DiskClear: {},
	DiskWorking: {}, DiskEdit: {}, DiskReset: {},
	DiskList:     {"id", "query?", "sort?", "descending?", "from?", "folders?"},
	DiskOpen:     {"id"},
	DiskRead:     {"id", "version", "at"},
	DiskTrashed:  {"query?", "from?"},
	DiskLook:     {"ids"},
	DiskOld:      {"id"},
	DiskCreate:   {"to", "name", "kind"},
	DiskRename:   {"id", "name"},
	DiskMode:     {"ids", "mode"},
	DiskMove:     {"ids", "to"},
	DiskCopy:     {"ids", "to"},
	DiskCompress: {"ids", "to", "name"},
	DiskExtract:  {"id"},
	DiskTrash:    {"ids"},
	DiskRestore:  {"ids"},
	DiskDelete:   {"ids"},
	DiskUpload:   {"to", "name", "size", "how", "id?", "version?"},
	DiskFinish:   {"task"},
	DiskCancel:   {"task"},
}

// DiskReads reports a request that changes nothing.
func DiskReads(verb string) bool {
	return slices.Contains([]string{DiskPlaces, DiskList, DiskFolders, DiskOpen, DiskRead, DiskTasks, DiskTrashed, DiskTargets, DiskLook, DiskOld, DiskWorking}, verb)
}

// How an upload treats a name that exists.
const (
	HowNew     = "new"     // Refuse it.
	HowReplace = "replace" // The old file goes to the trash.
	HowBoth    = "both"    // The new one gets a number.
	HowEdit    = "edit"    // Replace the version that somebody opened, and no other.
)

// DiskInput is the body of a request.
type DiskInput struct {
	ID         string   `json:"id"`
	IDs        []string `json:"ids"`
	To         string   `json:"to"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Mode       string   `json:"mode"`
	Query      string   `json:"query"`
	Sort       string   `json:"sort"`
	Descending bool     `json:"descending"`
	From       int64    `json:"from"`
	Folders    bool     `json:"folders"` // Only these, to choose one.
	Version    string   `json:"version"`
	At         int64    `json:"at"`
	Size       int64    `json:"size"`
	How        string   `json:"how"`
	Task       string   `json:"task"`
}

// ParseDisk reads the body of a request about files.
func ParseDisk(verb string, raw []byte) (in DiskInput, ok bool) {
	fields, known := diskFields[verb]
	found := exactFields(raw, PieceSize, &in)
	if !known || found == nil || !utf8.Valid(raw) {
		return in, false
	}
	for _, f := range fields {
		name, optional := strings.CutSuffix(f, "?")
		if !found[name] && !optional {
			return in, false
		}
		delete(found, name)
	}
	if len(found) != 0 || in.From < 0 || in.At < 0 || len(in.Query) > 255 || len(in.IDs) > MaxDiskItems || slices.Contains(in.IDs, "") || !slices.Contains([]string{"", "name", "size", "modified"}, in.Sort) {
		return in, false
	}
	switch verb {
	case DiskLook, DiskMode, DiskMove, DiskCopy, DiskCompress, DiskTrash, DiskRestore, DiskDelete:
		ok = len(in.IDs) > 0
	case DiskCreate:
		ok = in.Kind == "folder" || in.Kind == "file"
	case DiskUpload:
		edit := in.How == HowEdit
		ok = in.Size >= 0 && slices.Contains([]string{HowNew, HowReplace, HowBoth, HowEdit}, in.How) && edit == (in.ID != "") && edit == (in.Version != "")
	case DiskFinish, DiskCancel:
		ok = backup.ValidID(in.Task)
	default:
		ok = true
	}
	return in, ok
}

// ParseDiskMode reads four octal digits.
func ParseDiskMode(text string) (uint32, bool) {
	n, err := strconv.ParseUint(text, 8, 32)
	return uint32(n), err == nil && len(text) == 4 && text[0] == '0'
}

// DiskName checks a name that somebody types. Names that a site made can be any
// bytes.
func DiskName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && utf8.ValidString(name) && strings.TrimSpace(name) == name &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || r == '\\' || !unicode.IsPrint(r) })
}

// DiskItem is one file or folder. ID names it by its place and path, so it
// changes with the name. Kind is folder, image, text, archive, binary or
// special. Items is how many entries a folder has, at most 1,000. Version is
// what an edit sends back.
type DiskItem struct {
	ID       string `json:"id"`
	Parent   string `json:"parent"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Mode     string `json:"mode"`
	Owner    string `json:"owner,omitempty"`
	Size     int64  `json:"size"`
	Items    *int   `json:"items,omitempty"`
	Modified string `json:"modified"`
	Version  string `json:"version,omitempty"`
	// Path is where a result of a search is.
	Path string `json:"path,omitempty"`
}

// DiskPlace is one of the site folders. Kind is uploads, kept, version or
// release. Only the first two can change.
type DiskPlace struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Writable bool   `json:"writable"`
}

// DiskState is what the page needs before its first list. Busy says why files
// cannot be changed now: staging, folder, retire or work.
type DiskState struct {
	Places         []DiskPlace `json:"places"`
	Busy           string      `json:"busy,omitempty"`
	Image          bool        `json:"image"`
	UploadsOff     bool        `json:"uploadsOff"`
	Trash          int         `json:"trash"`
	TrashDays      int         `json:"trashDays"`
	MaxFile        int64       `json:"maxFile"`
	MaxText        int64       `json:"maxText"`
	PieceSize      int         `json:"pieceSize"`
	ReadSize       int         `json:"readSize"`
	UpgradeCommand string      `json:"upgradeCommand,omitempty"`
	// Editable is a static site that can have a working copy.
	Editable bool `json:"editable,omitempty"`
}

// SourceWorking checks the working copy of a static site.
const SourceWorking = "working"

// States of a working copy.
const (
	WorkingNone     = "none"
	WorkingSame     = "same"     // As the version online.
	WorkingBehind   = "behind"   // Unchanged, and a newer version is online.
	WorkingChanged  = "changed"  // Somebody changed files.
	WorkingOutdated = "outdated" // The same, and a newer version is online.
)

// WorkingCopy says how the copy compares with the version online. Revision is
// the version it began with. Entry is a file that cannot be published.
type WorkingCopy struct {
	State    string `json:"state"`
	Revision int64  `json:"revision,omitempty"`
	Online   int64  `json:"online"`
	Entry    string `json:"entry,omitempty"`
}

// DiskPage is a part of a folder, a search or the trash. Next is where the next
// part begins, or null. Truncated says that a search stopped early.
type DiskPage struct {
	Items     []DiskItem  `json:"items"`
	Total     int         `json:"total"`
	Next      *int64      `json:"next"`
	Truncated bool        `json:"truncated"`
	Busy      string      `json:"busy,omitempty"`
	Path      []DiskCrumb `json:"path"`
}

// DiskCrumb is a folder above the open one, the place first.
type DiskCrumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DiskFile is an open file. Text is null if it is none. Picture is the type of
// a picture that a page may show. Everything else is a download.
type DiskFile struct {
	Item    DiskItem `json:"item"`
	Text    *string  `json:"text"`
	Picture string   `json:"picture,omitempty"`
}

// DiskTarget is a folder where files can go. Path is how the page shows it.
type DiskTarget struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type DiskTargetList struct {
	Folders   []DiskTarget `json:"folders"`
	Truncated bool         `json:"truncated"`
}

// DiskFound are the entries that were asked for and still exist.
type DiskFound struct {
	Items []DiskItem `json:"items"`
}

// DiskOldText is a text in the trash, or null if it is none.
type DiskOldText struct {
	Text *string `json:"text"`
}

// DiskDirectories are the folders of the release for a form that asks for one.
// Reason says why there is nothing to choose.
type DiskDirectories struct {
	Directories []string `json:"directories"`
	Truncated   bool     `json:"truncated"`
	Reason      string   `json:"reason,omitempty"`
}

// DiskChange says what became of each entry. A request that changed nothing is
// refused as a whole.
type DiskChange struct {
	Changed int           `json:"changed"`
	Items   []DiskItem    `json:"items"`
	Refused []DiskRefused `json:"refused"`
}

type DiskRefused struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// TrashItem is a file in the trash. Reason is deleted, replaced or edited.
type TrashItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	OldPath   string `json:"oldPath"`
	Reason    string `json:"reason"`
	DeletedAt string `json:"deletedAt"`
	ExpiresAt string `json:"expiresAt"`
}

type TrashPage struct {
	Items []TrashItem `json:"items"`
	Total int         `json:"total"`
	Next  *int64      `json:"next"`
	Busy  string      `json:"busy,omitempty"`
}

// DiskTask is an upload, a copy or a ZIP. State is running, done, failed or
// cancelled. Done and Bytes are its progress. Next is the piece that an upload
// waits for. Folder is where the result is, and Item the result.
type DiskTask struct {
	ID      string        `json:"id"`
	Kind    string        `json:"kind"`
	Name    string        `json:"name"`
	State   string        `json:"state"`
	Bytes   int64         `json:"bytes"`
	Done    int64         `json:"done"`
	Next    int64         `json:"next"`
	Folder  string        `json:"folder"`
	Item    *DiskItem     `json:"item,omitempty"`
	Skipped int           `json:"skipped,omitempty"`
	Refusal *CheckRefusal `json:"refusal,omitempty"`
}

type DiskTaskList struct {
	Items []DiskTask `json:"items"`
}

// DiskAnswer is what the host gives back: a value for the page, or a piece of a
// file. Event is for the audit log.
type DiskAnswer struct {
	Value any
	Data  []byte
	Event string
}

// parseDisk fills q for a request about the files of a site.
func parseDisk(r *http.Request, q *Request) (mine bool) {
	tail, ok := strings.CutPrefix(r.URL.Path, "/api/v1/environments/")
	id, rest, _ := strings.Cut(tail, "/")
	verb, below := strings.CutPrefix(rest, "disk/")
	if !ok || !below {
		return false
	}
	want, task, piece := "application/json", "", (*int64)(nil)
	if parts := strings.Split(verb, "/"); len(parts) == 3 && parts[0] == "pieces" {
		n, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil || n < 0 || strconv.FormatInt(n, 10) != parts[2] || !backup.ValidID(parts[1]) {
			return true
		}
		want, verb, task, piece = "application/octet-stream", DiskPiece, parts[1], &n
	} else if _, known := diskFields[verb]; !known {
		return true
	}
	if !backup.ValidID(id) || len(r.Header.Values("Idempotency-Key")) != 0 || len(r.Header.Values("Content-Type")) != 1 {
		return true
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != want {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, PieceSize+1))
	if err != nil || len(data) > PieceSize || len(data) == 0 {
		return true
	}
	if piece == nil {
		if _, ok = ParseDisk(verb, data); !ok {
			return true
		}
	}
	q.Action, q.View, q.Target, q.Cursor, q.Revision, q.Body = Disk, verb, id, task, piece, data
	return true
}

// slowDisk reports a request that carries a piece of a file, in or out.
func slowDisk(path string) bool {
	tail, ok := strings.CutPrefix(path, "/api/v1/environments/")
	_, verb, _ := strings.Cut(tail, "/")
	return ok && (verb == "disk/"+DiskRead || strings.HasPrefix(verb, "disk/pieces/"))
}

// writeDisk sends an answer. What is in a file never gets a type that a browser
// would run, show or guess.
func writeDisk(w http.ResponseWriter, res Response) {
	if res.DiskData == nil {
		_, _ = w.Write(append(slices.Clip(res.Disk), '\n'))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(*res.DiskData)
}

// DiskRefusal reports a code that only the page Files has.
func DiskRefusal(code string) bool {
	return slices.Contains([]string{"files_busy", "read_only", "no_permission", "special_file", "not_a_folder", "not_text", "bad_archive", "file_changed", "inside_itself", "task_limit", "stopped", "folder_gone"}, code)
}
