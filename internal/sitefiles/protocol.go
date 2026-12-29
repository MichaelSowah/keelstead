// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package sitefiles works with the files of one site in a helper of its own.
// The site can write there anything it likes, also on purpose, so the agent,
// which is root, neither reads nor writes these files. Each helper gets one or
// two open folders and sees nothing else. See docs/SECURITY.md.
package sitefiles

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Limits of one copy, one ZIP and one ZIP that is unpacked.
const (
	MaxBytes   = 1 << 30
	MaxEntries = 10_000
	MaxLevels  = 32
	// MaxText is the largest file that a page can edit.
	MaxText = 1 << 20
	// Page is how many entries one answer has.
	Page = 200
	// maxNames is how many entries of one folder are looked at.
	maxNames = 100_000
	// maxPath is that of Linux.
	maxPath = 4096
	// pathLevels is how deep a file can be that somebody opens.
	pathLevels = 512

	maxHead = 2 << 20
	maxData = MaxText
)

// The requests. Place 0 is the folder of the site. Place 1 is an empty folder
// that nobody but the helper uses, in which it makes something new. The agent
// moves that to its place as soon as it is complete.
const (
	opList    = "list"
	opSearch  = "search"
	opLook    = "look"
	opRead    = "read"
	opText    = "text"
	opFolder  = "folder"
	opFolders = "folders"
	opFile    = "file"
	opMode    = "mode"
	opWrite   = "write"
	opEnd     = "end"
	opCopy    = "copy"
	opZip     = "zip"
	opUnzip   = "unzip"
	opMeasure = "measure"
)

// request is one of them. A path is bytes, because a file name is.
type request struct {
	Op       string
	Path     []byte   `json:",omitempty"`
	Paths    [][]byte `json:",omitempty"`
	Names    [][]byte `json:",omitempty"`
	Query    string   `json:",omitempty"`
	Sort     string   `json:",omitempty"`
	Down     bool     `json:",omitempty"`
	Folders  bool     `json:",omitempty"`
	Offset   int64    `json:",omitempty"`
	Length   int      `json:",omitempty"`
	Mode     uint32   `json:",omitempty"`
	Version  string   `json:",omitempty"`
	Room     int64    `json:",omitempty"`
	Bytes    int      `json:",omitempty"` // How much data follows.
	New      bool     `json:",omitempty"`
	MostTime int64    `json:",omitempty"` // In milliseconds.
}

// Entry is one file or folder. Path is only there in the results of a search.
type Entry struct {
	Name     []byte
	Path     []byte `json:",omitempty"`
	Kind     string
	Mode     uint32
	UID      uint32
	Size     int64
	Modified time.Time
	// Items is how many entries a folder has, at most MostItems, or -1 if nobody
	// may look.
	Items int `json:",omitempty"`
	// Version changes with the file. Whoever saves it sends it back.
	Version string `json:",omitempty"`
}

// The kinds of an entry.
const (
	Folder  = "folder"
	File    = "file"
	Special = "special" // Also a link.
)

// MostItems is where the count of a folder ends.
const MostItems = 1000

// List is a page of a folder or of a search.
type List struct {
	Entries []Entry
	Total   int
	// Cut says that there is more than the helper looked at.
	Cut bool `json:",omitempty"`
}

// Done is what a long work did. Skipped are links and special files, which are
// never copied.
type Done struct {
	Files, Skipped int
	Bytes          int64
}

type answer struct {
	Refusal *Refusal `json:",omitempty"`
	List    *List    `json:",omitempty"`
	Entry   *Entry   `json:",omitempty"`
	Done    *Done    `json:",omitempty"`
	Bytes   int      `json:",omitempty"`
	// More says that this is progress, of Now out of All bytes.
	More     bool  `json:",omitempty"`
	Now, All int64 `json:",omitempty"`
}

// The codes of a Refusal.
const (
	NotFound   = "not_found"
	Exists     = "name_taken"
	Unreadable = "no_permission"
	IsSpecial  = "special_file"
	NotFolder  = "not_a_folder"
	NotText    = "not_text"
	TooLarge   = "too_large"
	BadArchive = "bad_archive"
	Changed    = "file_changed"
	DiskFull   = "disk_full"
	Invalid    = "invalid"
	Inside     = "inside_itself"
	PieceOrder = "piece_order"
	Stopped    = "stopped"
)

// The reasons of TooLarge and of BadArchive.
const (
	ManyBytes   = "bytes"
	ManyEntries = "files"
	ManyLevels  = "levels"
	BadPath     = "path"
	BadLink     = "link"
	BadSize     = "size"
	BadFormat   = "format"
	BadPassword = "password"
)

// Refusal says why something was not done. Name is a file, as bytes.
type Refusal struct {
	Code   string
	Reason string `json:",omitempty"`
	Name   []byte `json:",omitempty"`
	Limit  int64  `json:",omitempty"`
	Found  int64  `json:",omitempty"`
}

func (r *Refusal) Error() string {
	text := r.Code
	if r.Reason != "" {
		text += " (" + r.Reason + ")"
	}
	if r.Name != nil {
		text += fmt.Sprintf(": %q", r.Name)
	}
	return text
}

func refuse(code, reason, name string) *Refusal {
	r := &Refusal{Code: code, Reason: reason}
	if name != "" {
		r.Name = []byte(name)
	}
	return r
}

// CodeOf is the code of a refusal, or nothing.
func CodeOf(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func send(w io.Writer, head any, data []byte) error {
	b, err := json.Marshal(head)
	if err != nil || len(b) > maxHead {
		return errors.Join(errors.New("message too long"), err)
	}
	out := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(b)+len(data)), uint32(len(b)))
	_, err = w.Write(append(append(out, b...), data...))
	return err
}

func receive(r io.Reader, head any, bytes func() int) ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > maxHead {
		return nil, errors.New("message too long")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, head); err != nil {
		return nil, err
	}
	more := bytes()
	if more < 0 || more > maxData {
		return nil, errors.New("message too long")
	}
	data := make([]byte, more)
	_, err := io.ReadFull(r, data)
	return data, err
}
