// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"bufio"
	"bytes"
	"cmp"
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

// helper answers the requests of one connection.
type helper struct {
	places []*os.File
	in     io.Reader
	out    io.Writer
	last   time.Time // Of the progress.
}

// serve works until the agent closes the connection.
func serve(places []*os.File, in io.Reader, out io.Writer) error {
	h := &helper{places: places, in: bufio.NewReader(in), out: out}
	for {
		var r request
		data, err := receive(h.in, &r, func() int { return r.Bytes })
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		a, more, err := h.do(r, data)
		if err != nil {
			var known *Refusal
			if !errors.As(err, &known) {
				if errors.As(wrong(err, ""), &known); known == nil {
					known = refuse(Stopped, "", "")
				}
			}
			a, more = answer{Refusal: known}, nil
		}
		a.Bytes = len(more)
		if err = send(h.out, a, more); err != nil {
			return err
		}
	}
}

// progress says how far a long work is, and notices that the agent went away.
func (h *helper) progress(now, all int64) error {
	if time.Since(h.last) < 200*time.Millisecond {
		return nil
	}
	h.last = time.Now()
	return send(h.out, answer{More: true, Now: now, All: all}, nil)
}

func (h *helper) place(n int) (*os.File, error) {
	if n >= len(h.places) {
		return nil, refuse(Invalid, "", "")
	}
	return h.places[n], nil
}

func (h *helper) do(r request, data []byte) (a answer, out []byte, err error) {
	root := h.places[0]
	name := string(r.Path)
	switch r.Op {
	case opList:
		a.List, err = list(root, r)
	case opSearch:
		a.List, err = search(root, r)
	case opLook:
		var e Entry
		e, err = look(root, name)
		a.Entry = &e
	case opRead:
		var e Entry
		e, out, err = read(root, name, r)
		a.Entry = &e
	case opText:
		var e Entry
		e, out, err = ReadText(root, name)
		a.Entry = &e
	case opFolder:
		err = makeFolder(root, name)
	case opFile:
		err = makeFile(root, name)
	case opFolders:
		err = makeFolders(root, name)
	case opMode:
		err = setMode(root, name, r.Mode)
	case opWrite, opEnd:
		if root, err = h.place(1); err == nil && r.Op == opWrite {
			err = write(root, name, r, data)
		} else if err == nil {
			err = end(root, name)
		}
	case opCopy, opZip, opUnzip:
		var to *os.File
		if to, err = h.place(1); err != nil {
			break
		}
		w := &work{helper: h, from: root, to: to, room: r.Room}
		switch r.Op {
		case opCopy:
			err = w.copy(r.Paths, r.Names)
		case opZip:
			err = w.zip(r.Paths, r.Names, name)
		default:
			err = w.unzip(name, string(r.Query))
		}
		a.Done = &w.done
	case opMeasure:
		a.Done, err = measure(root, r.Paths, time.Duration(r.MostTime)*time.Millisecond)
	default:
		err = refuse(Invalid, "", "")
	}
	return
}

func look(root *os.File, name string) (Entry, error) {
	if name == "" {
		dir, err := OpenFolder(root, "")
		if err != nil {
			return Entry{}, err
		}
		defer dir.Close()
		return Look(dir, ".")
	}
	dir, base, err := Parent(root, name)
	if err != nil {
		return Entry{}, err
	}
	defer dir.Close()
	return Look(dir, base)
}

// names reads at most maxNames of a folder.
func names(dir *os.File) (list []string, cut bool, err error) {
	list, err = dir.Readdirnames(maxNames + 1)
	if err == io.EOF {
		err = nil
	}
	if len(list) > maxNames {
		list, cut = list[:maxNames], true
	}
	return
}

func count(dir *os.File, name string) int {
	d, err := openAt(dir, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return -1
	}
	defer d.Close()
	list, _ := d.Readdirnames(MostItems)
	return len(list)
}

// order puts folders first and is always complete, so that pages fit together.
func order(list []Entry, by string, down bool) {
	slices.SortFunc(list, func(a, b Entry) int {
		if (a.Kind == Folder) != (b.Kind == Folder) {
			if a.Kind == Folder {
				return -1
			}
			return 1
		}
		n := 0
		switch by {
		case "size":
			n = cmp.Compare(a.Size, b.Size)
		case "modified":
			n = a.Modified.Compare(b.Modified)
		}
		n = cmp.Or(n, bytes.Compare(bytes.ToLower(a.Name), bytes.ToLower(b.Name)), bytes.Compare(a.Name, b.Name), bytes.Compare(a.Path, b.Path))
		if down {
			return -n
		}
		return n
	})
}

func page(l *List, r request) {
	l.Total = len(l.Entries)
	from := int(min(max(r.Offset, 0), int64(l.Total)))
	l.Entries = l.Entries[from:min(from+Page, l.Total)]
}

func list(root *os.File, r request) (*List, error) {
	dir, err := OpenFolder(root, string(r.Path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	all, cut, err := names(dir)
	if err != nil {
		return nil, err
	}
	l := &List{Entries: []Entry{}, Cut: cut}
	for _, name := range all {
		e, err := Look(dir, name)
		if CodeOf(err) == NotFound {
			continue // It went away meanwhile.
		} else if err != nil {
			return nil, err
		}
		if !r.Folders || e.Kind == Folder {
			l.Entries = append(l.Entries, e)
		}
	}
	order(l.Entries, r.Sort, r.Down)
	page(l, r)
	for i, e := range l.Entries {
		if e.Kind == Folder {
			l.Entries[i].Items = count(dir, string(e.Name))
		}
	}
	return l, nil
}

// search looks at the names of the first MaxEntries entries, the nearest first.
func search(root *os.File, r request) (*List, error) {
	want := strings.ToLower(r.Query)
	l := &List{Entries: []Entry{}}
	seen := 0
	for folders := []string{string(r.Path)}; len(folders) > 0; folders = folders[1:] {
		dir, err := OpenFolder(root, folders[0])
		if err != nil && folders[0] == string(r.Path) {
			return nil, err
		} else if err != nil {
			continue
		}
		all, cut, err := names(dir)
		l.Cut = l.Cut || cut || err != nil
		slices.Sort(all)
		for _, name := range all {
			if seen++; seen > MaxEntries {
				l.Cut = true
				dir.Close()
				order(l.Entries, r.Sort, r.Down)
				page(l, r)
				return l, nil
			}
			e, err := Look(dir, name)
			if err != nil {
				continue
			}
			at := path.Join(folders[0], name)
			if e.Kind == Folder {
				folders = append(folders, at)
			}
			if strings.Contains(strings.ToLower(name), want) && (!r.Folders || e.Kind == Folder) {
				if e.Path = []byte(at); e.Kind == Folder {
					e.Items = count(dir, name)
				}
				l.Entries = append(l.Entries, e)
			}
		}
		dir.Close()
	}
	order(l.Entries, r.Sort, r.Down)
	page(l, r)
	return l, nil
}

// read gives a piece of a file. With a version it must still be that one.
func read(root *os.File, name string, r request) (e Entry, data []byte, err error) {
	if r.Length < 0 || r.Length > maxData || r.Offset < 0 {
		return e, nil, refuse(Invalid, "", "")
	}
	f, st, err := openFile(root, name)
	if err != nil {
		return e, nil, err
	}
	defer f.Close()
	if e = entryOf(path.Base(name), st); r.Version != "" && r.Version != e.Version {
		return e, nil, refuse(Changed, "", path.Base(name))
	}
	data = make([]byte, r.Length)
	n, err := f.ReadAt(data, r.Offset)
	if err == io.EOF {
		err = nil
	}
	return e, data[:n], err
}

// ReadText reads a whole text of at most MaxText bytes.
func ReadText(root *os.File, name string) (e Entry, data []byte, err error) {
	f, st, err := openFile(root, name)
	if err != nil {
		return e, nil, err
	}
	defer f.Close()
	e = entryOf(path.Base(name), st)
	if st.Size > MaxText {
		return e, nil, &Refusal{Code: TooLarge, Reason: ManyBytes, Limit: MaxText, Found: st.Size}
	}
	data = make([]byte, st.Size)
	if _, err = io.ReadFull(f, data); errors.Is(err, io.ErrUnexpectedEOF) || err == io.EOF && st.Size > 0 {
		err = refuse(Changed, "", path.Base(name))
	} else if err == io.EOF {
		err = nil
	}
	if err == nil && (!utf8.Valid(data) || bytes.ContainsRune(data, 0)) {
		err = refuse(NotText, "", path.Base(name))
	}
	var now unix.Stat_t
	if err == nil {
		if err = unix.Fstat(int(f.Fd()), &now); err == nil && version(&now) != e.Version {
			err = refuse(Changed, "", path.Base(name))
		}
	}
	return e, data, err
}

const (
	newFolder = 0750
	newFile   = 0640
)

func makeFolder(root *os.File, name string) error {
	dir, base, err := Parent(root, name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return Wrong(unix.Mkdirat(int(dir.Fd()), base, newFolder), base)
}

func makeFile(root *os.File, name string) error {
	dir, base, err := Parent(root, name)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := openAt(dir, base, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, newFile)
	if err != nil {
		return err
	}
	return f.Close()
}

// makeFolders makes what is missing of a path.
func makeFolders(root *os.File, name string) error {
	parts, err := Split(name)
	if err != nil {
		return err
	}
	for i := range parts {
		if err = makeFolder(root, strings.Join(parts[:i+1], "/")); err != nil && CodeOf(err) != Exists {
			return err
		}
	}
	dir, err := OpenFolder(root, name)
	if err == nil {
		dir.Close()
	}
	return err
}

// setMode never takes the rights of the owner away: the site could then not use
// its own file.
func setMode(root *os.File, name string, mode uint32) error {
	dir, base, err := Parent(root, name)
	if err != nil {
		return err
	}
	defer dir.Close()
	st, err := lstat(dir, base)
	if err != nil {
		return err
	}
	needed := uint32(0600)
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		needed = 0700
	case unix.S_IFREG:
	default:
		return refuse(IsSpecial, "", base)
	}
	if mode > 0777 || mode&needed != needed {
		return refuse(Invalid, "", base)
	}
	f, err := openAt(dir, base, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if CodeOf(err) == Unreadable {
		// Its owner may repair a file that nobody can read.
		return Wrong(unix.Fchmodat(int(dir.Fd()), base, mode, unix.AT_SYMLINK_NOFOLLOW), base)
	} else if err != nil {
		return err
	}
	defer f.Close()
	var now unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &now); err != nil || now.Ino != st.Ino || now.Mode&unix.S_IFMT != st.Mode&unix.S_IFMT {
		return errors.Join(refuse(Changed, "", base), err)
	}
	return Wrong(unix.Fchmod(int(f.Fd()), mode), base)
}

// write adds a piece to a new file. Every piece starts where the last one ended.
func write(root *os.File, name string, r request, data []byte) error {
	if err := single(name); err != nil {
		return err
	}
	flags := unix.O_WRONLY
	if r.New {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	f, err := openAt(root, name, flags, newFile)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() < r.Offset {
		return refuse(PieceOrder, "", "")
	}
	// A piece that came before is written again, and so is one that was cut off.
	if err = f.Truncate(r.Offset); err == nil {
		_, err = f.WriteAt(data, r.Offset)
	}
	return Wrong(err, "")
}

func end(root *os.File, name string) error {
	if err := single(name); err != nil {
		return err
	}
	f, err := openAt(root, name, unix.O_RDONLY, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
