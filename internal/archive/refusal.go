// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"bytes"
	"fmt"
	"strings"
	"syscall"
	"unicode"
)

// Codes of a Refusal.
const (
	Refused  = "archive_refused"
	TooLarge = "too_large"
	DiskFull = "disk_full"
)

// Reasons for archive_refused.
const (
	Unreadable    = "unreadable"
	Encrypted     = "encrypted"
	Compression   = "compression"
	UnsafeName    = "unsafe_name"
	Twice         = "twice"
	Capitals      = "capitals"
	Special       = "special"
	LinkOutside   = "link_outside"
	WrongSize     = "wrong_size"
	FileAndFolder = "file_and_folder"
	FolderBlocked = "folder_blocked"
	NoFiles       = "no_files"
	NoProject     = "project_folder"
	OtherCommit   = "other_commit"
)

// What a limit counts, for too_large.
const (
	SentBytes     = "sent"
	UnpackedBytes = "unpacked"
	Files         = "files"
	Levels        = "levels"
)

// noRoom is what the helper says when it cannot keep the archive.
const noRoom = "disk"

// Refusal says why files cannot be used. Entry is a name from the archive.
type Refusal struct {
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
	Entry  string `json:"entry,omitempty"`
	Limit  int64  `json:"limit,omitempty"`
	Found  int64  `json:"found,omitempty"`
}

var reasons = map[string]string{
	Unreadable:    "it is damaged or not a supported archive",
	Encrypted:     "it is encrypted",
	Compression:   "it uses a compression that Keelstead does not support",
	UnsafeName:    "a name is not a safe path",
	Twice:         "a name is there twice",
	Capitals:      "two names differ only in capital letters",
	Special:       "it contains something that is not a file, a folder or a link",
	LinkOutside:   "a link leads out of the project",
	WrongSize:     "a file does not have the size that was declared",
	FileAndFolder: "a name is a file and a folder",
	FolderBlocked: "a file or a link is where a writable folder must be",
	NoFiles:       "it contains no files",
	NoProject:     "the project folder is not in it",
	OtherCommit:   "it is not the requested commit",
}

func (r *Refusal) Error() string {
	switch r.Code {
	case TooLarge:
		return fmt.Sprintf("too large: %d %s, at most %d", r.Found, r.Reason, r.Limit)
	case DiskFull:
		return fmt.Sprintf("the disk is full: %d bytes needed, %d free", r.Found, r.Limit)
	}
	text := "this file cannot be used: " + reasons[r.Reason]
	if r.Entry != "" {
		text += fmt.Sprintf(" (%q)", r.Entry)
	}
	return text
}

// Shown makes a name from an archive safe to show and to store.
func Shown(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(name, "?"))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:100]) + "…" + string(r[len(r)-99:])
	}
	return name
}

func refuse(reason, name string) *Refusal {
	return &Refusal{Code: Refused, Reason: reason, Entry: Shown(name)}
}

func large(what string, found, limit int64) *Refusal {
	return &Refusal{Code: TooLarge, Reason: what, Found: found, Limit: limit}
}

// helperRefusal reads what the helper gives as its reason. It can only choose
// one of a few.
func helperRefusal(text []byte) error {
	reason, name, _ := bytes.Cut(text, []byte{0})
	switch r := string(reason); r {
	case Unreadable, Encrypted, Compression, WrongSize:
		return refuse(r, string(name))
	case Files:
		return large(Files, maxListed+1, maxListed)
	case noRoom:
		return fmt.Errorf("the archive helper has no room: %w", syscall.ENOSPC)
	case UnpackedBytes:
		return large(UnpackedBytes, maxUnpacked+1, maxUnpacked)
	}
	return errProtocol
}
