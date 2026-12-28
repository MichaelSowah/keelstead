// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package archive turns a ZIP or a tar.gz that somebody else made into the
// files of a project. A helper without rights reads the archive. The agent
// trusts nothing that it says: it checks every name and limit itself and writes
// the files itself.
package archive

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The conversation has four parts. Every message of the helper is its length in
// four bytes and then its text, and the first byte of the text says what it is.
//
//	agent:  one byte for the format, eight for the size, the archive
//	helper: one message for each entry, then "listed"
//	agent:  the number of files that it wants, then the place of each in the list
//	helper: the content of each in pieces, a "finished" after each, then "done"
//
// Instead of any message the helper can send the reason why it stops.
const (
	msgEntry    = 'e'
	msgCommit   = 'c'
	msgListed   = 'l'
	msgPiece    = 'p'
	msgFinished = 'f'
	msgDone     = 'd'
	msgRefused  = 'x'

	pieceSize  = 64 << 10
	maxMessage = pieceSize + 1

	entryHead = 2 + 8 + 4 // Kind, executable, size and the length of the name.
)

// The formats.
const (
	ZIP   byte = 'z'
	TarGz byte = 't'
)

const (
	// MaxSent is the largest archive.
	MaxSent = 100 << 20
	// What the helper reads at most, with everything that is left out later.
	maxListed   = 200000
	maxNames    = 24 << 20
	maxUnpacked = 2 << 30
	// maxCommit is the longest name of a commit, with SHA-256.
	maxCommit = 64
)

// Kinds of entries in an archive.
const (
	kindFile   byte = 'f'
	kindFolder byte = 'd'
	kindLink   byte = 'l'
	kindOther  byte = 'o' // A device, a pipe or anything else that no project has.
)

// entry is one line of the list. Its name is exactly as in the archive.
type entry struct {
	kind         byte
	executable   bool
	size         int64
	name, target string
}

func (e entry) encode() []byte {
	b := make([]byte, entryHead, entryHead+len(e.name)+len(e.target))
	b[0] = e.kind
	if e.executable {
		b[1] = 1
	}
	binary.BigEndian.PutUint64(b[2:], uint64(e.size))
	binary.BigEndian.PutUint32(b[10:], uint32(len(e.name)))
	return append(append(b, e.name...), e.target...)
}

var errProtocol = errors.New("the archive helper sent something unexpected")

func decodeEntry(b []byte) (e entry, err error) {
	if len(b) < entryHead || b[1] > 1 {
		return e, errProtocol
	}
	size, name := binary.BigEndian.Uint64(b[2:]), binary.BigEndian.Uint32(b[10:])
	rest := b[entryHead:]
	if size > 1<<62 || uint64(name) > uint64(len(rest)) {
		return e, errProtocol
	}
	return entry{b[0], b[1] == 1, int64(size), string(rest[:name]), string(rest[name:])}, nil
}

type sender struct{ out *bufio.Writer }

func (s sender) send(kind byte, text []byte) error {
	var head [5]byte
	binary.BigEndian.PutUint32(head[:], uint32(1+len(text)))
	head[4] = kind
	if _, err := s.out.Write(head[:]); err != nil {
		return err
	}
	_, err := s.out.Write(text)
	return err
}

type receiver struct {
	in  *bufio.Reader
	buf []byte
}

func newReceiver(in io.Reader) *receiver {
	return &receiver{bufio.NewReaderSize(in, maxMessage), make([]byte, maxMessage)}
}

// next returns one message. Its text is only good until the next call.
func (r *receiver) next() (kind byte, text []byte, err error) {
	var head [4]byte
	if _, err = io.ReadFull(r.in, head[:]); err != nil {
		return 0, nil, fmt.Errorf("the archive helper stopped: %w", err)
	}
	n := binary.BigEndian.Uint32(head[:])
	if n < 1 || n > maxMessage {
		return 0, nil, errProtocol
	}
	if _, err = io.ReadFull(r.in, r.buf[:n]); err != nil {
		return 0, nil, fmt.Errorf("the archive helper stopped: %w", err)
	}
	if kind, text = r.buf[0], r.buf[1:n]; kind == msgRefused {
		return kind, nil, helperRefusal(text)
	}
	return kind, text, nil
}
