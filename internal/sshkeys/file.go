// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sshkeys

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// List returns the CI lines in all files of root. It only reads. With an error
// there can be more.
func (s Service) List(ctx context.Context) ([]Entry, error) {
	paths, unnamed := s.lines(ctx)
	entries, unread := list(paths)
	return entries, errors.Join(unnamed, unread)
}

func list(paths []string) (out []Entry, unread error) {
	for _, path := range paths {
		data, err := readSmall(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unread = refuse(KeysFile, "cannot read %s: %w", path, err)
			continue
		}
		out = append(out, Entries(data)...)
	}
	return
}

// Install writes the line of a new key and nothing else. The same line again is
// no error, so an interrupted installation can be repeated. The service uses
// the first line that fits a key, so a key that is there in any other form is
// refused.
func (s Service) Install(ctx context.Context, siteID string, k Key) error {
	paths, err := s.Files(ctx)
	if err != nil {
		return err
	}
	line := Restricted(siteID, k)
	target, found := "", 0
	for _, path := range paths {
		data, err := readSmall(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return refuse(KeysFile, "cannot read %s: %w", path, err)
		}
		if target == "" {
			target = path
		}
		found += count(data, k.Fingerprint)
		if found == 1 && hasLine(data, line) {
			continue
		}
		if found > 0 {
			return refuse(KeyPresent, "it is in %s; make a new key", path)
		}
	}
	if found == 1 {
		return nil
	}
	if target == "" {
		target = paths[0]
	}
	return s.edit(target, true, func(data []byte) ([]byte, error) {
		if count(data, k.Fingerprint) > 0 {
			return nil, refuse(KeyPresent, "it is in %s; make a new key", target)
		}
		return add(data, line), nil
	})
}

func hasLine(data []byte, line string) bool {
	for have := range bytes.Lines(data) {
		if string(bytes.TrimSuffix(have, []byte("\n"))) == line {
			return true
		}
	}
	return false
}

// Remove takes out the lines of a key for one site. left reports a line with
// the same key that is not one of these, for example one for a person. A file
// that fails does not protect the lines in another one.
func (s Service) Remove(ctx context.Context, siteID, fingerprint string) (left bool, err error) {
	paths, err := s.lines(ctx)
	for _, path := range paths {
		data, e := readSmall(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			err = errors.Join(err, refuse(KeysFile, "cannot read %s: %w", path, e))
			continue
		}
		if next := remove(data, siteID, fingerprint); len(next) != len(data) {
			if e = s.edit(path, false, func(data []byte) ([]byte, error) { return remove(data, siteID, fingerprint), nil }); e != nil {
				err = errors.Join(err, e)
			} else {
				data = next
			}
		}
		left = left || count(data, fingerprint) > 0
	}
	return
}

// between is where a test starts a second writer.
var between = func(string) {}

// edit replaces the file in one move and keeps its owner and rights. Two runs
// of Keelstead wait for each other. Another program does not, so what it wrote
// meanwhile is taken into the file as well.
func (s Service) edit(path string, create bool, change func([]byte) ([]byte, error)) error {
	dir := filepath.Dir(path)
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return refuse(KeysFile, "%w", err)
		}
	}
	// The service refuses the file if another account could write to its folder.
	d, err := s.open(dir, unix.O_DIRECTORY, unix.S_IFDIR)
	if err != nil {
		return err
	}
	defer d.Close()
	if err = unix.Flock(int(d.Fd()), unix.LOCK_EX); err != nil {
		return refuse(KeysFile, "cannot lock %s: %w", dir, err)
	}
	// Nobody else holds the lock, so these are from a run that was killed.
	for _, name := range leftovers(dir) {
		if err = os.Remove(name); err != nil {
			return refuse(KeysFile, "%w", err)
		}
	}
	if err = s.repeat(path, create, change); err != nil {
		return err
	}
	return d.Sync()
}

// keep saves the file of another program that could not go back. A later run
// removes only files with the temporary name.
func keep(name, path string, why error) error {
	saved := filepath.Join(filepath.Dir(name), "keelstead-saved-"+strings.TrimPrefix(filepath.Base(name), temporary))
	if err := os.Rename(name, saved); err != nil {
		return refuse(KeysFile, "another program replaced %s, and its file cannot be saved: %w", path, errors.Join(why, err))
	}
	return refuse(KeysFile, "another program replaced %s, and its file could not go back; it is in %s: %w", path, saved, why)
}

const temporary = ".keelstead-keys-"

func leftovers(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), temporary) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func (s Service) repeat(path string, create bool, change func([]byte) ([]byte, error)) error {
	for range 10 {
		if again, err := s.replace(path, create, change); err != nil || !again {
			return err
		}
	}
	return refuse(KeysFile, "%s changes all the time; try again", path)
}

// open refuses a link, another kind of file and wrong rights.
func (s Service) open(path string, flags int, kind uint32) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC|flags, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, err
	}
	if err != nil {
		return nil, refuse(KeysFile, "%s is a link or cannot be opened: %w", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil {
		switch {
		case uint32(st.Mode)&unix.S_IFMT != kind || kind == unix.S_IFREG && st.Nlink != 1:
			err = refuse(KeysFile, "%s is not an ordinary file", path)
		case int(st.Uid) != s.UID:
			err = refuse(KeysFile, "%s does not belong to root", path)
		case st.Mode&0022 != 0:
			err = refuse(KeysFile, "other accounts can write to %s, so the SSH service ignores it; run chmod go-w on it", path)
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (s Service) replace(path string, create bool, change func([]byte) ([]byte, error)) (again bool, err error) {
	old, err := s.open(path, 0, unix.S_IFREG)
	if errors.Is(err, unix.ENOENT) && create {
		old, err = nil, nil
	}
	if err != nil {
		return false, err
	}
	var before []byte
	mode, uid, gid := uint32(0600), s.UID, -1
	if old != nil {
		defer old.Close()
		if before, err = content(old); err != nil {
			return false, err
		}
		var st unix.Stat_t
		if err = unix.Fstat(int(old.Fd()), &st); err != nil {
			return false, err
		}
		mode, uid, gid = uint32(st.Mode)&07777, int(st.Uid), int(st.Gid)
	}
	after, err := change(before)
	if err != nil {
		return false, err
	}
	next, err := os.CreateTemp(filepath.Dir(path), temporary)
	if err != nil {
		return false, err
	}
	defer os.Remove(next.Name())
	defer next.Close()
	if _, err = next.Write(after); err == nil {
		err = errors.Join(unix.Fchown(int(next.Fd()), uid, gid), unix.Fchmod(int(next.Fd()), mode), next.Sync())
	}
	if err != nil {
		return false, err
	}
	between("written")
	// Another writer may have changed or replaced the file since it was read.
	if same, err := unchanged(path, old, before); err != nil || !same {
		return true, err
	}
	between("checked")
	if old == nil {
		// Never over a file that appeared meanwhile.
		if err = os.Link(next.Name(), path); errors.Is(err, os.ErrExist) {
			return true, nil
		}
		return false, err
	}
	err = exchange(next.Name(), path)
	if errors.Is(err, errors.ErrUnsupported) {
		// Without it, a file that another program moves here right now is lost.
		err = os.Rename(next.Name(), path)
	} else if err == nil {
		// What came out must be the file that was read. If another program put
		// its own there meanwhile, it goes back and the change starts again.
		if same, e := isFile(next.Name(), old); e != nil || !same {
			if back := exchange(next.Name(), path); back != nil {
				return false, errors.Join(e, keep(next.Name(), path, back))
			}
			return true, e
		}
	}
	if err != nil {
		return false, err
	}
	between("moved")
	// A program that had the old file open may have written its line to it.
	late, err := content(old)
	if err != nil || bytes.Equal(late, before) {
		return false, err
	}
	return false, s.rescue(path, before, late)
}

// rescue brings what was added to the old file into the new one.
func (s Service) rescue(path string, before, late []byte) error {
	added, ok := bytes.CutPrefix(late, before)
	if !ok {
		return refuse(KeysFile, "another program changed %s at the same moment; look at it and try again", path)
	}
	return s.repeat(path, false, func(data []byte) ([]byte, error) {
		if len(data) > 0 && data[len(data)-1] != '\n' {
			data = append(data, '\n')
		}
		return append(data, added...), nil
	})
}

func content(f *os.File) ([]byte, error) {
	data, err := io.ReadAll(io.NewSectionReader(f, 0, maxFile+1))
	if err == nil && len(data) > maxFile {
		err = refuse(KeysFile, "%s is larger than 1 MiB", f.Name())
	}
	return data, err
}

func isFile(path string, f *os.File) (bool, error) {
	was, err := f.Stat()
	if err != nil {
		return false, err
	}
	now, err := os.Lstat(path)
	return err == nil && os.SameFile(now, was), err
}

func unchanged(path string, old *os.File, before []byte) (bool, error) {
	if old == nil {
		_, err := os.Lstat(path)
		return errors.Is(err, os.ErrNotExist), nil
	}
	if same, err := isFile(path, old); err != nil || !same {
		return false, nil
	}
	data, err := content(old)
	return bytes.Equal(data, before), err
}
