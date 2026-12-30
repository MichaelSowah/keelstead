// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// work makes something new in the empty folder. If it stops halfway, the agent
// throws that folder away, so nobody ever sees a part of it.
type work struct {
	*helper
	from, to *os.File
	room     int64
	all      int64
	seen     int
	done     Done
	buf      []byte
	zipped   *zip.Writer
	written  int64 // Into the ZIP.
}

// limits refuses what is too much, before and while it is copied.
func (w *work) limits(bytes int64, entries int) error {
	if entries > MaxEntries {
		return &Refusal{Code: TooLarge, Reason: ManyEntries, Limit: MaxEntries, Found: int64(entries)}
	}
	if bytes > MaxBytes {
		return &Refusal{Code: TooLarge, Reason: ManyBytes, Limit: MaxBytes, Found: bytes}
	}
	if bytes > w.room {
		return &Refusal{Code: DiskFull, Limit: w.room, Found: bytes}
	}
	return nil
}

// each calls fn for an entry and everything in it. A folder comes before what it
// has. Links and special files are only counted.
func (w *work) each(dir *os.File, name, as string, depth int, fn func(dir *os.File, name, as string, st *unix.Stat_t) error) error {
	st, err := lstat(dir, name)
	if CodeOf(err) == NotFound && depth > 0 {
		return nil // It went away meanwhile.
	} else if err != nil {
		return err
	}
	if w.seen++; w.seen > MaxEntries {
		return w.limits(0, w.seen)
	}
	kind := st.Mode & unix.S_IFMT
	if kind != unix.S_IFDIR && kind != unix.S_IFREG {
		if depth == 0 {
			return refuse(IsSpecial, "", name)
		}
		w.done.Skipped++
		return nil
	}
	if err = fn(dir, name, as, &st); err != nil || kind == unix.S_IFREG {
		if depth > 0 && CodeOf(err) == NotFound {
			err = nil
		}
		return err
	}
	if depth == MaxLevels {
		return &Refusal{Code: TooLarge, Reason: ManyLevels, Name: []byte(as), Limit: MaxLevels, Found: MaxLevels + 1}
	}
	sub, err := openAt(dir, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer sub.Close()
	for {
		names, end := sub.Readdirnames(1024)
		for _, child := range names {
			if err = w.each(sub, child, path.Join(as, child), depth+1, fn); err != nil {
				return err
			}
		}
		if end == io.EOF || errors.Is(end, unix.ENOENT) {
			return nil
		} else if end != nil {
			return end
		}
	}
}

func (w *work) eachOf(paths, names [][]byte, fn func(dir *os.File, name, as string, st *unix.Stat_t) error) error {
	w.seen, w.done = 0, Done{}
	for i, p := range paths {
		dir, name, err := Parent(w.from, string(p))
		if err != nil {
			return err
		}
		err = w.each(dir, name, string(names[i]), 0, fn)
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// measureAll adds up what there is, so that too much is refused at once.
func (w *work) measureAll(paths, names [][]byte) error {
	if len(paths) == 0 || len(paths) != len(names) {
		return refuse(Invalid, "", "")
	}
	for i, n := range names {
		if single(string(n)) != nil || slices.ContainsFunc(names[:i], func(m []byte) bool { return string(m) == string(n) }) {
			return refuse(Invalid, "", "")
		}
	}
	return w.eachOf(paths, names, func(_ *os.File, _, _ string, st *unix.Stat_t) error {
		if st.Mode&unix.S_IFMT == unix.S_IFREG {
			w.all += st.Size
		}
		return w.limits(w.all, w.seen)
	})
}

// pour copies one file. It ends where the limits do, also if it grows meanwhile.
func (w *work) pour(dst io.Writer, src io.Reader) (n int64, err error) {
	if w.buf == nil {
		w.buf = make([]byte, 128<<10)
	}
	for {
		k, end := src.Read(w.buf)
		if k > 0 {
			n += int64(k)
			w.done.Bytes += int64(k)
			if err = w.limits(w.done.Bytes, w.seen); err != nil {
				return
			}
			if _, err = dst.Write(w.buf[:k]); err != nil {
				return n, Wrong(err, "")
			}
			if err = w.progress(w.done.Bytes, max(w.all, w.done.Bytes)); err != nil {
				return
			}
		}
		if end == io.EOF {
			return n, nil
		} else if end != nil {
			return n, end
		}
	}
}

// put writes one new file.
func (w *work) put(name string, mode uint32, src io.Reader) (n int64, err error) {
	dir, base, err := Parent(w.to, name)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	dst, err := openAt(dir, base, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	n, err = w.pour(dst, src)
	if err == nil {
		err = Wrong(unix.Fchmod(int(dst.Fd()), mode), base)
	}
	return n, errors.Join(err, dst.Close())
}

// flush waits until everything is on the disk. Only then the agent moves it.
func (w *work) flush() error {
	dir, err := OpenFolder(w.to, "")
	if err != nil {
		return err
	}
	defer dir.Close()
	return syncAll(dir)
}

func (w *work) copy(paths, names [][]byte) error {
	if err := w.measureAll(paths, names); err != nil {
		return err
	}
	type folder struct {
		name string
		mode uint32
	}
	var folders []folder
	err := w.eachOf(paths, names, func(dir *os.File, name, as string, st *unix.Stat_t) error {
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			folders = append(folders, folder{as, uint32(st.Mode)&0777 | 0700})
			return makeFolder(w.to, as)
		}
		f, now, err := regular(dir, name)
		if err != nil {
			return err
		}
		defer f.Close()
		w.done.Files++
		_, err = w.put(as, uint32(now.Mode)&0777|0600, f)
		return err
	})
	for _, f := range slices.Backward(folders) {
		if err == nil {
			err = setMode(w.to, f.name, f.mode)
		}
	}
	return errors.Join(err, w.flush())
}

// counted keeps the ZIP itself within the free room.
type counted struct {
	*work
	io.Writer
}

func (c counted) Write(p []byte) (int, error) {
	if c.written += int64(len(p)); c.written > c.room {
		return 0, &Refusal{Code: DiskFull, Limit: c.room, Found: c.written}
	}
	return c.Writer.Write(p)
}

func (w *work) zip(paths, names [][]byte, target string) (err error) {
	if err = w.measureAll(paths, names); err != nil {
		return err
	}
	if err = single(target); err != nil {
		return err
	}
	out, err := openAt(w.to, target, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, newFile)
	if err != nil {
		return err
	}
	defer out.Close()
	z := zip.NewWriter(counted{w, out})
	err = w.eachOf(paths, names, func(dir *os.File, name, as string, st *unix.Stat_t) error {
		head := &zip.FileHeader{Name: as, Method: zip.Deflate, Modified: modified(st), NonUTF8: !utf8.ValidString(as)}
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			head.Name, head.Method = as+"/", zip.Store
			head.SetMode(os.ModeDir | os.FileMode(st.Mode&0777))
			_, err := z.CreateHeader(head)
			return err
		}
		f, now, err := regular(dir, name)
		if err != nil {
			return err
		}
		defer f.Close()
		head.SetMode(os.FileMode(now.Mode & 0777))
		dst, err := z.CreateHeader(head)
		if err != nil {
			return err
		}
		w.done.Files++
		_, err = w.pour(dst, f)
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err == nil {
		err = out.Sync()
	}
	return Wrong(err, target)
}

// smallList looks at the end of a ZIP before anything reads its list. A list
// can say that it has millions of entries.
func smallList(f *os.File, size int64) error {
	bad := refuse(BadArchive, BadFormat, "")
	buf := make([]byte, min(size, 65535+22))
	if _, err := f.ReadAt(buf, size-int64(len(buf))); err != nil && err != io.EOF {
		return err
	}
	for i := len(buf) - 22; i >= 0; i-- {
		if string(buf[i:i+4]) != "PK\x05\x06" || i+22+int(binary.LittleEndian.Uint16(buf[i+20:])) != len(buf) {
			continue
		}
		n, list := binary.LittleEndian.Uint16(buf[i+10:]), binary.LittleEndian.Uint32(buf[i+12:])
		if n > MaxEntries {
			return &Refusal{Code: TooLarge, Reason: ManyEntries, Limit: MaxEntries, Found: int64(n)}
		}
		// A larger kind of list exists, for more than is allowed here.
		large := binary.LittleEndian.Uint32(buf[i+16:]) == 1<<32-1 || i >= 20 && string(buf[i-20:i-16]) == "PK\x06\x07"
		if large || list > MaxEntries*(maxPath+512) || int64(list) > size {
			return bad
		}
		return nil
	}
	return bad
}

// unzip writes a ZIP into a new folder. One bad entry refuses all of it.
func (w *work) unzip(name, as string) error {
	src, st, err := openFile(w.from, name)
	if err != nil {
		return err
	}
	defer src.Close()
	if st.Size > MaxBytes {
		return &Refusal{Code: TooLarge, Reason: ManyBytes, Limit: MaxBytes, Found: st.Size}
	}
	if err = smallList(src, st.Size); err != nil {
		return err
	}
	z, err := zip.NewReader(src, st.Size)
	if err != nil {
		return refuse(BadArchive, BadFormat, "")
	}
	if err = w.checkZip(z); err != nil {
		return err
	}
	if err = single(as); err != nil {
		return err
	}
	if err = makeFolder(w.to, as); err != nil {
		return err
	}
	w.seen = 0
	for _, f := range z.File {
		w.seen++
		at := path.Join(as, strings.TrimSuffix(f.Name, "/"))
		if strings.HasSuffix(f.Name, "/") {
			err = makeFolders(w.to, at)
		} else {
			err = w.unzipFile(f, at)
		}
		switch CodeOf(err) {
		case Exists, NotFolder:
			// Two entries want the same name.
			return refuse(BadArchive, BadPath, f.Name)
		}
		if err != nil {
			return err
		}
	}
	return w.flush()
}

func (w *work) unzipFile(f *zip.File, at string) error {
	if err := makeFolders(w.to, path.Dir(at)); err != nil {
		return err
	}
	src, err := f.Open()
	if err != nil {
		return refuse(BadArchive, BadFormat, f.Name)
	}
	defer src.Close()
	mode := uint32(newFile)
	if f.Mode()&0100 != 0 {
		mode = 0750
	}
	before := w.done.Bytes
	// One byte more than it says is enough to know that it lies.
	n, err := w.put(at, mode, io.LimitReader(src, int64(f.UncompressedSize64)+1))
	var known *Refusal
	if err != nil && !errors.As(err, &known) {
		if errors.As(err, new(*os.PathError)) {
			return err
		}
		return refuse(BadArchive, BadSize, f.Name)
	}
	if err == nil && n != int64(f.UncompressedSize64) {
		w.done.Bytes = before
		return refuse(BadArchive, BadSize, f.Name)
	}
	w.done.Files++
	return err
}

func (w *work) checkZip(z *zip.Reader) error {
	for i, f := range z.File {
		w.seen = i + 1
		if f.UncompressedSize64 > MaxBytes {
			return &Refusal{Code: TooLarge, Reason: ManyBytes, Limit: MaxBytes, Found: int64(min(f.UncompressedSize64, 1<<62))}
		}
		w.all += int64(f.UncompressedSize64)
		if err := w.limits(w.all, w.seen); err != nil {
			return err
		}
		folder := strings.HasSuffix(f.Name, "/")
		parts, err := Split(strings.TrimSuffix(f.Name, "/"))
		if err != nil || len(parts) == 0 || strings.Contains(f.Name, `\`) {
			return refuse(BadArchive, BadPath, f.Name)
		}
		if len(parts) > MaxLevels {
			return &Refusal{Code: TooLarge, Reason: ManyLevels, Name: []byte(f.Name), Limit: MaxLevels, Found: int64(len(parts))}
		}
		if kind := f.Mode().Type(); kind != 0 && (kind != os.ModeDir || !folder) {
			return refuse(BadArchive, BadLink, f.Name)
		}
		if f.Flags&1 != 0 {
			return refuse(BadArchive, BadPassword, f.Name)
		}
		if f.Method != zip.Store && f.Method != zip.Deflate || folder && f.UncompressedSize64 != 0 {
			return refuse(BadArchive, BadFormat, f.Name)
		}
	}
	return nil
}

// measure adds up entries for the trash. After most it stops and says what it has.
func measure(root *os.File, paths [][]byte, most time.Duration) (*Done, error) {
	until := time.Now().Add(most)
	var done Done
	enough := errors.New("enough")
	for _, p := range paths {
		dir, name, err := Parent(root, string(p))
		if err != nil {
			return nil, err
		}
		err = sum(dir, name, 0, &done, func() error {
			if done.Files%256 == 0 && time.Now().After(until) {
				return enough
			}
			return nil
		})
		dir.Close()
		if err != nil {
			break
		}
	}
	return &done, nil
}

func sum(dir *os.File, name string, depth int, done *Done, more func() error) error {
	st, err := lstat(dir, name)
	if err != nil {
		return nil
	}
	done.Files++
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		done.Bytes += st.Size
	}
	if err = more(); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || depth == pathLevels {
		return err
	}
	sub, err := openAt(dir, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil
	}
	defer sub.Close()
	for {
		names, end := sub.Readdirnames(1024)
		for _, child := range names {
			if err = sum(sub, child, depth+1, done, more); err != nil {
				return err
			}
		}
		if end != nil {
			return nil
		}
	}
}
