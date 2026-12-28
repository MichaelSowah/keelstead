// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
)

// Helper reads one archive for the agent. It runs in a unit of its own, as a
// user without rights, and keeps the archive in a temporary file that has no
// name. It decides nothing: what an archive may contain is up to the agent.
func Helper(in io.Reader, out io.Writer, dir string) error {
	s := sender{bufio.NewWriterSize(out, pieceSize)}
	err := help(bufio.NewReader(in), s, dir)
	var r *Refusal
	if errors.As(err, &r) {
		err = s.send(msgRefused, []byte(r.Reason+"\x00"+r.Entry))
	}
	return errors.Join(err, s.out.Flush())
}

func help(in *bufio.Reader, s sender, dir string) error {
	var head [9]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint64(head[1:])
	if size > MaxSent {
		return errProtocol
	}
	sent := &io.LimitedReader{R: in, N: int64(size)}
	f, err := keep(dir, sent)
	if Full(err) {
		// The agent hears the reason only after it has sent everything.
		_, err = io.Copy(io.Discard, sent)
		err = errors.Join(err, refuse(noRoom, ""))
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if sent.N != 0 {
		return io.ErrUnexpectedEOF
	}
	var a source
	switch head[0] {
	case ZIP:
		a, err = openZIP(f, int64(size))
	case TarGz:
		a, err = openTar(f)
	default:
		err = errProtocol
	}
	if err != nil {
		return err
	}
	files, err := list(a, s)
	if err != nil {
		return err
	}
	wanted, err := readWanted(in, files)
	if err != nil {
		return err
	}
	if err = a.contents(wanted, func(name string, r io.Reader) error { return sendFile(s, name, r) }); err != nil {
		return err
	}
	return s.send(msgDone, nil)
}

// keep writes the archive into a file that ends with this process.
func keep(dir string, in io.Reader) (*os.File, error) {
	f, err := os.CreateTemp(dir, "archive-")
	if err != nil {
		return nil, err
	}
	err = os.Remove(f.Name())
	if err == nil {
		_, err = io.Copy(f, in)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// source is an archive that can be read twice: its list, and then some files.
type source interface {
	commit() string
	entries(func(entry) error) error
	// contents visits the files at these places of the list, in their order.
	contents(places []int, visit func(string, io.Reader) error) error
}

func list(a source, s sender) (files []bool, err error) {
	names := 0
	err = a.entries(func(e entry) error {
		if names += len(e.name) + len(e.target); len(files) == maxListed || names > maxNames {
			return refuse(Files, "")
		}
		if len(e.name)+len(e.target) > pieceSize-entryHead {
			return refuse(Unreadable, "")
		}
		files = append(files, e.kind == kindFile)
		return s.send(msgEntry, e.encode())
	})
	if err != nil {
		return nil, err
	}
	if id := a.commit(); id != "" && len(id) <= maxCommit {
		if err = s.send(msgCommit, []byte(id)); err != nil {
			return nil, err
		}
	}
	return files, errors.Join(s.send(msgListed, nil), s.out.Flush())
}

func readWanted(in io.Reader, files []bool) ([]int, error) {
	var n uint32
	if err := binary.Read(in, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	if int64(n) > int64(len(files)) {
		return nil, errProtocol
	}
	places := make([]uint32, n)
	if err := binary.Read(in, binary.BigEndian, places); err != nil {
		return nil, err
	}
	out, last := make([]int, n), -1
	for i, p := range places {
		if int64(p) >= int64(len(files)) || int(p) <= last || !files[p] {
			return nil, errProtocol
		}
		out[i], last = int(p), int(p)
	}
	return out, nil
}

// sendFile sends what is there. The agent compares it with the declared size.
func sendFile(s sender, name string, r io.Reader) error {
	buf := make([]byte, pieceSize)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if e := s.send(msgPiece, buf[:n]); e != nil {
				return e
			}
		}
		switch {
		case err == io.EOF:
			return s.send(msgFinished, nil)
		case errors.Is(err, zip.ErrFormat), errors.Is(err, io.ErrUnexpectedEOF):
			return refuse(WrongSize, name)
		case err != nil:
			return unreadable(err, name)
		}
	}
}

func unreadable(err error, name string) error {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	return refuse(Unreadable, name)
}

func kindOf(mode fs.FileMode) byte {
	switch mode.Type() {
	case 0:
		return kindFile
	case fs.ModeDir:
		return kindFolder
	case fs.ModeSymlink:
		return kindLink
	}
	return kindOther
}

type zipSource struct{ r *zip.Reader }

// directoryLimit stops a ZIP whose list of files is too long for the memory of
// the helper. The library reads the whole list at once.
type directoryLimit struct {
	r    io.ReaderAt
	left int64
}

var errDirectory = errors.New("too many files")

func (d *directoryLimit) ReadAt(p []byte, off int64) (int, error) {
	if d.left >= 0 {
		if d.left -= int64(len(p)); d.left < 0 {
			d.left = 0
			return 0, errDirectory
		}
	}
	return d.r.ReadAt(p, off)
}

func openZIP(f *os.File, size int64) (source, error) {
	limit := &directoryLimit{f, maxNames}
	r, err := zip.NewReader(limit, size)
	if errors.Is(err, errDirectory) {
		return nil, refuse(Files, "")
	}
	// The agent checks the names. This error would only name the first.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, refuse(Unreadable, "")
	}
	limit.left = -1
	return zipSource{r}, nil
}

func (zipSource) commit() string { return "" }

func (z zipSource) entries(visit func(entry) error) error {
	for _, f := range z.r.File {
		if f.Flags&1 != 0 {
			return refuse(Encrypted, f.Name)
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return refuse(Compression, f.Name)
		}
		e := entry{kind: kindOf(f.Mode()), name: f.Name}
		switch e.kind {
		case kindFile:
			if f.UncompressedSize64 > 1<<62 {
				return refuse(WrongSize, f.Name)
			}
			e.size, e.executable = int64(f.UncompressedSize64), f.Mode()&0111 != 0
		case kindLink:
			target, err := readLink(f)
			if err != nil {
				return err
			}
			e.target = target
		}
		if err := visit(e); err != nil {
			return err
		}
	}
	return nil
}

// readLink reads the target, which a ZIP keeps as the content of the entry.
func readLink(f *zip.File) (string, error) {
	r, err := f.Open()
	if err != nil {
		return "", refuse(Unreadable, f.Name)
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 4097))
	if err != nil || len(b) > 4096 {
		return "", refuse(Unreadable, f.Name)
	}
	return string(b), nil
}

func (z zipSource) contents(places []int, visit func(string, io.Reader) error) error {
	for _, p := range places {
		f := z.r.File[p]
		r, err := f.Open()
		if err != nil {
			return refuse(Unreadable, f.Name)
		}
		err = visit(f.Name, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

type tarSource struct {
	f  *os.File
	id string
}

func openTar(f *os.File) (source, error) { return &tarSource{f: f}, nil }

func (t *tarSource) commit() string { return t.id }

// unpackLimit ends a tar that unpacks without end, also inside a file that
// nobody wants.
type unpackLimit struct {
	r    io.Reader
	left int64
}

func (l *unpackLimit) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, refuse(UnpackedBytes, "")
	}
	n, err := l.r.Read(p[:min(int64(len(p)), l.left)])
	l.left -= int64(n)
	return n, err
}

// walk visits all entries. The comment that Git writes at the start is the
// commit.
func (t *tarSource) walk(visit func(entry, io.Reader) error) error {
	if _, err := t.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	z, err := gzip.NewReader(bufio.NewReader(t.f))
	if err != nil {
		return refuse(Unreadable, "")
	}
	all := &unpackLimit{z, maxUnpacked}
	r := tar.NewReader(all)
	for name := ""; ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return unreadable(err, name)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			t.id = h.PAXRecords["comment"]
			continue
		}
		name = h.Name
		e := entry{kind: kindOther, name: h.Name}
		switch h.Typeflag {
		case tar.TypeReg:
			e.kind, e.size, e.executable = kindFile, h.Size, h.Mode&0111 != 0
		case tar.TypeDir:
			e.kind = kindFolder
		case tar.TypeSymlink:
			e.kind, e.target = kindLink, h.Linkname
		}
		if err = visit(e, r); err != nil {
			return err
		}
	}
	// The checksum of the whole archive is behind the last entry.
	if _, err = io.Copy(io.Discard, all); err != nil {
		return unreadable(err, "")
	}
	return nil
}

func (t *tarSource) entries(visit func(entry) error) error {
	return t.walk(func(e entry, _ io.Reader) error { return visit(e) })
}

func (t *tarSource) contents(places []int, visit func(string, io.Reader) error) error {
	at := 0
	return t.walk(func(e entry, r io.Reader) error {
		if at++; len(places) == 0 || places[0] != at-1 {
			return nil
		}
		places = places[1:]
		return visit(e.name, r)
	})
}
