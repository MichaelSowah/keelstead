// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/site"
)

// A site writes its kept folders while a backup reads them, and can do so on
// purpose. So one entry that a backup cannot hold never stops it. It is named
// in the archive instead, and so is a file that changed all the time.
const (
	// keptEntries is the limit of all kept folders in one archive, and keptText
	// that of the space they take in its manifest.
	keptEntries = 200_000
	keptText    = 48 << 20
	// keptDepth is how many folders are open at the same time.
	keptDepth = 48
	// keptPath leaves room for the place of a restored folder. A longer path
	// than 4096 cannot be opened.
	keptPath = 3000
	// keptNames is how many names are read at once.
	keptNames = 1024
	// keptNamed is how many entries with a problem an archive names.
	keptNamed = 20
	// patience is how many files can keep changing until the next one is read
	// only once.
	patience = 100
)

// ErrKeptMany stops a backup, because nobody knows which files matter.
var ErrKeptMany = fmt.Errorf("the kept folders have more than %d files, or very long names; leave out a subfolder that can be made again", keptEntries)

// KeptFolder is one that a site keeps for all its versions. Its files are
// sites/ID/kept/NAME, see site.Folder.
type KeptFolder struct {
	Path     string
	LeaveOut []string `json:",omitempty"`
	// Named has the first entries with a problem. Count is the number of all.
	Named []Named `json:",omitempty"`
	Count int     `json:",omitempty"`
}

// Named is an entry that is not in the archive or, if it changed while it was
// read, is there as it was at the last try.
type Named struct{ Path, Reason string }

const (
	NamedLink     = "link"
	NamedHardLink = "hard_link"
	NamedSpecial  = "special"
	NamedMount    = "mount"
	NamedDeep     = "deep"
	NamedName     = "name"
	NamedChanged  = "changed"
)

// Text says what happened to the entry.
func (n Named) Text() string {
	switch n.Reason {
	case NamedLink:
		return "not saved: a link"
	case NamedHardLink:
		return "not saved: a file with a second name"
	case NamedSpecial:
		return "not saved: no file and no folder"
	case NamedMount:
		return "not saved: on another disk"
	case NamedDeep:
		return "not saved: too many folders inside each other, or a very long path"
	case NamedName:
		return "not saved: its name is not valid text"
	case NamedChanged:
		return "saved while it changed, so it may be damaged; leave it out if it can be made again"
	}
	return "not saved"
}

func (f *KeptFolder) name(at, reason string) {
	f.Count++
	if len(f.Named) < keptNamed {
		f.Named = append(f.Named, Named{archive.Shown(at), reason})
	}
}

func (f KeptFolder) folder() string { return site.Folder{Path: f.Path}.Name() }

// KeptSize is what the kept folders for one archive take.
type KeptSize struct {
	Bytes, Largest int64
	entries, text  int
}

// Add looks at another kept folder without reading a file.
func (s *KeptSize) Add(ctx context.Context, f KeptFolder, dir string) error {
	w := keptWalk{ctx: ctx, f: &f, size: s}
	return w.open(dir)
}

// Kept adds a kept folder of a site. The caller knows that dir is one.
func (w *Writer) Kept(siteID string, f *KeptFolder, dir, tmp string) error {
	scratch, err := os.CreateTemp(tmp, "kept-*")
	if err != nil {
		return err
	}
	defer scratch.Close()
	if err = os.Remove(scratch.Name()); err != nil {
		return err
	}
	return w.kept(siteID, f, dir, struct {
		io.ReadSeeker
		io.Writer
	}{scratch, GuardWrites(w.ctx, tmp, scratch)})
}

func (w *Writer) kept(siteID string, f *KeptFolder, dir string, scratch io.ReadWriteSeeker) error {
	f.Named, f.Count = nil, 0
	walk := keptWalk{ctx: w.ctx, f: f, size: &w.keptSize, out: w, prefix: KeptMember(siteID, f.Path), scratch: scratch}
	return walk.open(dir)
}

// KeptMember is the name of a kept folder in an archive.
func KeptMember(siteID, folder string) string {
	return "sites/" + siteID + "/kept/" + KeptFolder{Path: folder}.folder()
}

type keptWalk struct {
	ctx     context.Context
	f       *KeptFolder
	size    *KeptSize
	dev     uint64
	changed int
	// Without an archive it only measures.
	out     *Writer
	prefix  string
	scratch io.ReadWriteSeeker
}

func (k *keptWalk) open(name string) error {
	dir, err := inspect.Open(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	var st unix.Stat_t
	if err = unix.Fstat(int(dir.Fd()), &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return errors.New("expected a kept folder")
	}
	k.dev = uint64(st.Dev)
	if err = k.count(""); err != nil {
		return err
	}
	if err = k.folder(&st, ""); err != nil {
		return err
	}
	return k.below(dir, "", 1)
}

// below goes through a folder that the site can change at the same time. Every
// step starts at an open folder and follows no link.
func (k *keptWalk) below(dir *os.File, rel string, depth int) error {
	for {
		names, end := dir.Readdirnames(keptNames)
		for _, name := range names {
			if err := k.child(dir, name, path.Join(rel, name), depth); err != nil {
				return err
			}
		}
		if end == io.EOF {
			return nil
		} else if end != nil {
			return end
		}
	}
}

func (k *keptWalk) child(dir *os.File, name, at string, depth int) error {
	if err := k.ctx.Err(); err != nil {
		return err
	}
	if slices.Contains(k.f.LeaveOut, at) {
		return nil
	}
	if k.out != nil && k.out.names[k.prefix+"/"+at] {
		return nil // A folder that changes can show a name twice.
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return err
	}
	if err := k.count(at); err != nil {
		return err
	}
	kind := st.Mode & unix.S_IFMT
	reason := ""
	switch {
	case kind == unix.S_IFLNK:
		reason = NamedLink
	case uint64(st.Dev) != k.dev:
		reason = NamedMount
	case kind != unix.S_IFDIR && kind != unix.S_IFREG:
		reason = NamedSpecial
	case kind == unix.S_IFREG && st.Nlink > 1:
		reason = NamedHardLink
	case !validName(at):
		reason = NamedName
	case len(at) > keptPath || kind == unix.S_IFDIR && depth == keptDepth:
		reason = NamedDeep
	}
	if reason != "" {
		k.f.name(at, reason)
		return nil
	}
	if kind == unix.S_IFREG {
		return k.file(dir, &st, name, at)
	}
	next, err := inspect.Child(dir, name)
	if err != nil {
		return k.lost(at, err)
	}
	defer next.Close()
	if err = k.folder(&st, at); err != nil {
		return err
	}
	return k.below(next, at, depth+1)
}

// lost decides about an entry that is no longer what it was a moment ago.
func (k *keptWalk) lost(at string, err error) error {
	var code unix.Errno
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil
	case errors.As(err, &code) && !slices.Contains([]unix.Errno{unix.ELOOP, unix.EXDEV, unix.EAGAIN, unix.ENOTDIR}, code):
		return err
	}
	k.f.name(at, NamedChanged)
	return nil
}

// count refuses early what the archive could not hold in the end. It also counts
// what is only named, or a site could keep this going for hours.
func (k *keptWalk) count(at string) error {
	k.size.entries++
	k.size.text += 256 + 6*len(at) - 5*plain(at)
	if k.size.entries > keptEntries || k.size.text > keptText {
		return ErrKeptMany
	}
	return nil
}

// plain counts the bytes that take one byte in the manifest.
func plain(name string) (n int) {
	for i := range len(name) {
		if c := name[i]; c >= ' ' && c < 0x7f && !strings.ContainsRune(`"\<>&`, rune(c)) {
			n++
		}
	}
	return
}

func (k *keptWalk) folder(st *unix.Stat_t, at string) error {
	if k.out == nil {
		return nil
	}
	return k.add(Entry{Directory: true, UID: int(st.Uid), GID: int(st.Gid), Mode: int(st.Mode & 0777)}, at)
}

func (k *keptWalk) add(e Entry, at string) error {
	e.Name = path.Join(k.prefix, at)
	return k.out.add(e, k.scratch)
}

func (k *keptWalk) file(dir *os.File, st *unix.Stat_t, name, at string) error {
	if k.out == nil {
		k.size.Bytes += st.Size
		k.size.Largest = max(k.size.Largest, st.Size)
		return nil
	}
	for try := 1; ; try++ {
		e, same, err := k.stage(dir, name, at)
		if err != nil {
			return err
		}
		if e == nil {
			return nil
		}
		if !same && try < uploadAttempts && k.changed < patience {
			select {
			case <-k.ctx.Done():
				return k.ctx.Err()
			case <-time.After(time.Duration(try) * 25 * time.Millisecond):
			}
			continue
		}
		if !same {
			k.changed++
			k.f.name(at, NamedChanged)
		}
		return k.add(*e, at)
	}
}

// stage copies one file, because its size stands before it in the archive. The
// copy is the same if nobody touched the file meanwhile. Without an entry the
// file is gone, or was replaced by something that is named.
func (k *keptWalk) stage(dir *os.File, name, at string) (e *Entry, same bool, err error) {
	f, err := inspect.Child(dir, name)
	if err != nil {
		return nil, false, k.lost(at, err)
	}
	defer f.Close()
	var before, after unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &before); err != nil {
		return nil, false, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG {
		k.f.name(at, NamedChanged)
		return nil, false, nil
	}
	if _, err = k.scratch.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	// A file that grows ends where it did at the start, as a log should.
	n, err := io.CopyN(k.scratch, f, before.Size)
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	if _, err = k.scratch.Seek(0, io.SeekStart); err != nil {
		return nil, false, err
	}
	err = unix.Fstatat(int(dir.Fd()), name, &after, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return nil, false, err
	}
	same = err == nil && n == before.Size && before.Dev == after.Dev && before.Ino == after.Ino && before.Size == after.Size &&
		before.Mtim == after.Mtim && before.Ctim == after.Ctim
	return &Entry{UID: int(before.Uid), GID: int(before.Gid), Mode: int(before.Mode & 0777), Size: n}, same, nil
}

// checkKept compares the kept folders with the list of each site. A path can
// only be one that a restore can write, below folders that are there too.
func (m *Manifest) checkKept(entries []Entry) error {
	bad := errors.New("the kept folders do not belong to this backup")
	roots := map[string]bool{}
	for _, e := range m.Environments {
		for _, f := range e.Kept {
			root := KeptMember(e.Site.ID, f.Path)
			if f.Path == "." || site.ValidFolder(f.Path) != nil || site.ValidLeaveOut(f.LeaveOut) != nil || roots[root] || len(f.Named) > min(f.Count, keptNamed) {
				return bad
			}
			roots[root] = true
		}
	}
	folders := map[string]bool{}
	for _, e := range entries {
		parts := strings.SplitN(e.Name, "/", 5)
		if len(parts) < 3 || parts[0] != "sites" || parts[2] != "kept" {
			continue
		}
		if len(parts) < 4 || !e.Directory && len(parts) == 4 || !roots[strings.Join(parts[:4], "/")] {
			return bad
		}
		if len(parts) == 5 && (!folders[path.Dir(e.Name)] || len(parts[4]) > keptPath || strings.Count(parts[4], "/") >= keptDepth) {
			return bad
		}
		folders[e.Name] = e.Directory
	}
	for root := range roots {
		if !folders[root] {
			return bad
		}
	}
	return nil
}

// roomForKept refuses to unpack kept folders that would take the reserve of the
// disk. They have no limit of their size.
func (m Manifest) roomForKept(ctx context.Context, dir string) error {
	if !slices.ContainsFunc(m.Environments, func(e Environment) bool { return len(e.Kept) > 0 }) {
		return nil
	}
	var need uint64
	for _, e := range m.Entries {
		need += uint64(e.Size) + 4096
	}
	return CheckSpace(ctx, SpaceNeed{Path: dir, Bytes: need})
}
