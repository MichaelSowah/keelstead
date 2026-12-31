// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"path"
	"strings"
	"syscall"
)

// Sink gets the files of the project. tree.Draft is one.
type Sink interface {
	Folder(name string) error
	File(name string, executable bool, size int64, src io.Reader) error
	Link(name, target string) error
}

type Options struct {
	Format byte
	Size   int64
	// Commit must be the one that Git wrote into the archive.
	Commit string
	// Folder is the project folder inside the archive.
	Folder string
	// Writable are folders that must exist in the project.
	Writable []string
	// Modules keeps node_modules, which a finished build of Node.js needs. Other
	// projects have it only to build with.
	Modules bool
	// Environments leaves out what Python makes on the computer of the
	// developer. Its packages for the server have a folder of their own.
	Environments bool
	// Package is the folder that a package of somebody known has around all its
	// files, or "." for none. Such a package is unpacked whole, so that it can be
	// compared with its checksums. It is no project of a developer, so it has no
	// secrets that could have come along by accident. AnyPackage takes the one
	// folder that is there, see Plan.Package.
	Package string
	// Read names small files of the project that the caller wants to see.
	Read []string
	// Begin is called once, when every name and size is known and good and
	// nothing is written yet.
	Begin func(Plan) (Sink, error)
}

type Result struct {
	Plan
	// Texts are the files of Options.Read that exist.
	Texts map[string][]byte
	// Pointers are files that Git LFS keeps elsewhere.
	Pointers bool
}

const smallFile = 64 << 10

// Unpack sends an archive to the helper at the other end of c and gives what
// comes back to the sink. It closes c.
func Unpack(ctx context.Context, c io.ReadWriteCloser, src io.Reader, o Options) (res Result, err error) {
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	defer func() {
		if e := ctx.Err(); err != nil && e != nil {
			err = e
		}
	}()
	if o.Size > MaxSent {
		return res, large(SentBytes, o.Size, MaxSent)
	}
	out := bufio.NewWriterSize(c, pieceSize)
	head := binary.BigEndian.AppendUint64([]byte{o.Format}, uint64(o.Size))
	if _, err = out.Write(head); err != nil {
		return res, err
	}
	if _, err = io.CopyN(out, src, o.Size); err != nil {
		return res, err
	}
	if err = out.Flush(); err != nil {
		return res, err
	}
	in := newReceiver(c)
	entries, commit, err := in.list()
	if err != nil {
		return res, err
	}
	if o.Commit != "" && commit != o.Commit {
		return res, refuse(OtherCommit, commit)
	}
	if res.Plan, err = plan(entries, o); err != nil {
		return res, err
	}
	sink, err := o.Begin(res.Plan)
	if err != nil {
		return res, err
	}
	places := binary.BigEndian.AppendUint32(nil, uint32(len(res.Files)))
	for _, f := range res.Files {
		places = binary.BigEndian.AppendUint32(places, uint32(f.place))
	}
	if _, err = c.Write(places); err != nil {
		return res, err
	}
	for _, f := range res.Folders {
		if err = sink.Folder(f.Name); err != nil {
			return res, err
		}
	}
	wanted := map[string]bool{}
	for _, name := range o.Read {
		wanted[name] = true
	}
	res.Texts = map[string][]byte{}
	kept := res.Files[:0:0]
	for _, f := range res.Files {
		content := &fileReader{in: in, name: f.Name, left: f.Size}
		var from io.Reader = content
		if f.Size <= smallFile {
			data, err := io.ReadAll(content)
			if err != nil {
				return res, err
			}
			if o.Package == "" && privateKey(f.Name, data) {
				res.LeftOut = append(res.LeftOut, f.Name)
				res.Bytes -= f.Size
				delete(res.kinds, f.Name)
				continue
			}
			res.Pointers = res.Pointers || bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/"))
			if wanted[f.Name] {
				res.Texts[f.Name] = data
			}
			from = bytes.NewReader(data)
		}
		if err = sink.File(f.Name, f.Executable, f.Size, from); err != nil {
			return res, err
		}
		if err = content.end(); err != nil {
			return res, err
		}
		kept = append(kept, f)
	}
	res.Files = kept
	if len(kept) == 0 {
		return res, refuse(NoFiles, "")
	}
	if kind, _, err := in.next(); err != nil {
		return res, err
	} else if kind != msgDone {
		return res, errProtocol
	}
	for _, l := range res.Links {
		if err = sink.Link(l.Name, l.Target); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (r *receiver) list() (entries []entry, commit string, err error) {
	names := 0
	for {
		kind, text, err := r.next()
		if err != nil {
			return nil, "", err
		}
		switch kind {
		case msgEntry:
			e, err := decodeEntry(text)
			if err != nil {
				return nil, "", err
			}
			if names += len(e.name) + len(e.target); len(entries) == maxListed || names > maxNames {
				return nil, "", large(Files, maxListed+1, maxListed)
			}
			entries = append(entries, e)
		case msgCommit:
			if commit != "" || len(text) == 0 || len(text) > maxCommit {
				return nil, "", errProtocol
			}
			commit = string(text)
		case msgListed:
			return entries, commit, nil
		default:
			return nil, "", errProtocol
		}
	}
}

// fileReader reads one file with exactly the size from the list.
type fileReader struct {
	in       *receiver
	name     string
	left     int64
	piece    []byte
	finished bool
}

func (f *fileReader) Read(p []byte) (int, error) {
	for len(f.piece) == 0 {
		if f.finished {
			return 0, io.EOF
		}
		kind, text, err := f.in.next()
		if err != nil {
			return 0, err
		}
		switch {
		case kind == msgPiece && len(text) > 0 && int64(len(text)) <= f.left:
			f.piece = text
			f.left -= int64(len(text))
		case kind == msgFinished && f.left == 0:
			f.finished = true
		case kind == msgPiece && len(text) > 0 || kind == msgFinished:
			return 0, refuse(WrongSize, f.name)
		default:
			return 0, errProtocol
		}
	}
	n := copy(p, f.piece)
	f.piece = f.piece[n:]
	return n, nil
}

// end reads the message behind the last piece, if the sink did not.
func (f *fileReader) end() error {
	n, err := f.Read(make([]byte, 1))
	if n > 0 {
		return refuse(WrongSize, f.name)
	}
	if err == io.EOF {
		return nil
	}
	return err
}

// privateKey finds the text form of a private key. Program text that only names
// this form, as many PHP packages do, is no key.
func privateKey(name string, data []byte) bool {
	text := strings.TrimSpace(string(data))
	first, _, _ := strings.Cut(text, "\n")
	if strings.HasPrefix(first, "-----BEGIN ") && strings.Contains(first, "PRIVATE KEY") || strings.HasPrefix(text, "PuTTY-User-Key-File-") {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".pem", ".key":
		return strings.Contains(text, "PRIVATE KEY-----")
	}
	return false
}

// Reason turns any error into a Refusal, or nil if it is none.
func Reason(err error) *Refusal {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	return nil
}

// Full reports that a write failed because there is no room.
func Full(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
