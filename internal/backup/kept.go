// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"cmp"
	"context"
	"errors"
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
	keptText    = 72 << 20
	// keptDepth is how many folders are open at the same time. See uploadLevels.
	keptDepth = 48
	// keptPath leaves room for the place of a restored folder. A longer path
	// than 4096 cannot be opened.
	keptPath = 3000
	// keptNames is how many names are read at once.
	keptNames = 1024
	// keptNamed is how many entries with a problem an archive names in each
	// folder, and as many that it has, but that changed.
	keptNamed = 20
	// patience is how many files can keep changing until the next one is read
	// only once.
	patience = 100
)

// noBytes is the SHA-256 of nothing, which an archive has for each folder.
const noBytes = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// KeptFolder is one that a site keeps for all its versions. Its files are
// sites/ID/kept/NAME, see site.Folder.
type KeptFolder struct {
	Path     string
	LeaveOut []string `json:",omitempty"`
	// Named has the first entries with a problem. Count is the number of all, and
	// Changed that of the files among them that are in the archive.
	Named   []Named `json:",omitempty"`
	Count   int     `json:",omitempty"`
	Changed int     `json:",omitempty"`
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
	NamedReplaced = "replaced"
	NamedChanged  = "changed"
)

// Saved reports an entry that is in the archive, but may be damaged.
func (n Named) Saved() bool { return n.Reason == NamedChanged }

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
	case NamedReplaced:
		return "not saved: it became something else while the backup read it"
	case NamedChanged:
		return "saved while it changed, so it may be damaged; leave it out if it can be made again"
	}
	return "not saved"
}

func (f *KeptFolder) name(at, reason string) {
	n := Named{archive.Shown(at), reason}
	f.Count++
	before := f.Count - f.Changed
	if n.Saved() {
		f.Changed++
		before = f.Changed
	}
	if before <= keptNamed {
		f.Named = append(f.Named, n)
	}
}

func (f KeptFolder) folder() string { return site.Folder{Path: f.Path}.Name() }

// Kept looks at a kept folder of a site without reading a file.
func (s *Sizes) Kept(ctx context.Context, siteID string, f KeptFolder, dir string) error {
	w := keptWalk{ctx: ctx, f: &f, sizes: s, site: siteID, prefix: KeptMember(siteID, f.Path)}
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
	f.Named, f.Count, f.Changed = nil, 0, 0
	walk := keptWalk{ctx: w.ctx, f: f, sizes: &w.sizes, site: siteID, out: w, prefix: KeptMember(siteID, f.Path), scratch: scratch}
	return walk.open(dir)
}

// KeptMember is the name of a kept folder in an archive.
func KeptMember(siteID, folder string) string {
	return "sites/" + siteID + "/kept/" + KeptFolder{Path: folder}.folder()
}

// KeptEntries lists what Kept writes of a folder that nobody changes any more,
// without an archive. hash returns the size and SHA-256 of an open file, or what
// HashKept has for it.
func KeptEntries(ctx context.Context, siteID string, f *KeptFolder, dir string, hash func(*os.File) (Entry, error)) ([]Entry, error) {
	f.Named, f.Count, f.Changed = nil, 0, 0
	walk := keptWalk{ctx: ctx, f: f, sizes: &Sizes{}, site: siteID, prefix: KeptMember(siteID, f.Path), hash: hash}
	err := walk.open(dir)
	return walk.list, err
}

type keptWalk struct {
	ctx     context.Context
	f       *KeptFolder
	sizes   *Sizes
	site    string
	prefix  string
	dev     uint64
	changed int
	// Without an archive and hash it only measures.
	out     *Writer
	scratch io.ReadWriteSeeker
	// holes is how much of a file may be holes until it is saved in parts, and
	// levels how deep the walk goes. Zero is what a kept folder has.
	holes  int64
	levels int
	// With hash it lists the entries, see KeptEntries.
	hash func(*os.File) (Entry, error)
	list []Entry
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
		if end == io.EOF || errors.Is(end, unix.ENOENT) {
			return nil // Linux says the second when somebody removed the folder.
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
	case len(at) > keptPath || kind == unix.S_IFDIR && depth == cmp.Or(k.levels, keptDepth):
		reason = NamedDeep
	}
	if reason != "" {
		k.f.name(at, reason)
		return nil
	}
	if kind == unix.S_IFREG {
		k.sizes.add(k.site, k.f.Path, 0, 0, takes(&st))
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
	k.f.name(at, NamedReplaced)
	return nil
}

// count refuses early what the archive could not hold in the end. It also counts
// what is only named, or a site could keep this going for hours.
func (k *keptWalk) count(at string) error {
	all := &k.sizes.kept
	own := k.sizes.add(k.site, k.f.Path, 1, entryText(k.prefix+"/"+at), 0)
	if k.out == nil {
		// Only what the site has itself can stop here, see Sizes.Check.
		all = &own.size
	}
	if k.f.Path != "" && all.many() {
		return ErrKeptMany
	}
	return nil
}

// entryText is the most that an entry with this name takes in the manifest.
func entryText(name string) int { return 200 + 6*len(name) - 5*plain(name) }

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
	if k.out == nil && k.hash == nil {
		return nil
	}
	return k.add(Entry{Directory: true, UID: int(st.Uid), GID: int(st.Gid), Mode: int(st.Mode & 0777)}, at)
}

func (k *keptWalk) add(e Entry, at string) error {
	e.Name = path.Join(k.prefix, at)
	if k.hash == nil {
		return k.out.add(e, k.scratch)
	}
	if e.Directory {
		e.SHA256 = noBytes
	}
	k.list = append(k.list, e)
	return nil
}

func (k *keptWalk) file(dir *os.File, st *unix.Stat_t, name, at string) error {
	if k.hash != nil {
		f, err := inspect.Child(dir, name)
		if err != nil {
			return k.lost(at, err)
		}
		defer f.Close()
		e, err := k.hash(f)
		if err != nil {
			return err
		}
		e.UID, e.GID, e.Mode = int(st.Uid), int(st.Gid), int(st.Mode&0777)
		return k.add(e, at)
	}
	if k.out == nil {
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
		k.f.name(at, NamedReplaced)
		return nil, false, nil
	}
	n, holes, short, err := stageFile(k.ctx, k.scratch, f, &before, k.holes)
	if err != nil {
		return nil, false, err
	}
	err = unix.Fstatat(int(dir.Fd()), name, &after, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return nil, false, err
	}
	same = err == nil && !short && before.Dev == after.Dev && before.Ino == after.Ino && before.Size == after.Size &&
		before.Mtim == after.Mtim && before.Ctim == after.Ctim
	return &Entry{UID: int(before.Uid), GID: int(before.Gid), Mode: int(before.Mode & 0777), Size: n, Holes: holes}, same, nil
}

// wrong reports numbers that no walk gives.
func (f KeptFolder) wrong() bool {
	return len(f.Named) > min(f.Count, 2*keptNamed) || f.Changed < 0 || f.Changed > f.Count
}

// checkKept compares the kept folders with the list of each site. A path can
// only be one that a restore can write, below folders that are there too.
func (m *Manifest) checkKept(entries []Entry) error {
	bad := errors.New("the kept folders do not belong to this backup")
	roots := map[string]bool{}
	for _, e := range m.Environments {
		if f := e.Named; f != nil && (!e.Site.Uploads || f.Path != "" || f.LeaveOut != nil || f.Count == 0 || f.wrong()) {
			return bad
		}
		for _, f := range e.Kept {
			root := KeptMember(e.Site.ID, f.Path)
			if (e.Site.Type == "docker") != path.IsAbs(f.Path) || site.KnownFolders([]site.Folder{{Path: f.Path, Kept: true}}, "") != nil || site.ValidLeaveOut(f.LeaveOut) != nil || roots[root] || f.wrong() {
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
