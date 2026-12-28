// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inspect"
)

// A backup keeps a tree as one stream: its list on the first line, then the
// contents of all files in the order of that list, with nothing in between. The
// name of the tree covers everything in it.

// StreamSize is how long the stream of this tree is.
func (l List) StreamSize() int64 { return int64(len(l.encode())) + 1 + l.Bytes }

// Save writes the stream of a tree. It fails if a file is not the one that was
// published. The caller holds the tree.
func Save(ctx context.Context, root, name string, dst io.Writer) error {
	l, err := Read(root, name)
	if err != nil {
		return err
	}
	if _, err = dst.Write(append(l.encode(), '\n')); err != nil {
		return err
	}
	app, err := os.OpenRoot(filepath.Join(root, name, "app"))
	if err != nil {
		return err
	}
	defer app.Close()
	for _, e := range l.Entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		if e.Kind != "" {
			continue
		}
		// A link would stay inside app, and sameFile compares the content.
		f, err := app.OpenFile(filepath.FromSlash(e.Path), os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return changed(e.Path, err)
		}
		err = sameFile(f, e, dst)
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ReadList returns the list at the start of a stream. Only Check says that its
// files are there too.
func ReadList(src io.Reader, name string) (List, error) { return readList(bufio.NewReader(src), name) }

func readList(in *bufio.Reader, name string) (l List, err error) {
	var line []byte
	for more := true; more; {
		part, err := in.ReadSlice('\n')
		if more = errors.Is(err, bufio.ErrBufferFull); err != nil && !more {
			return l, fmt.Errorf("the list of the files is incomplete: %w", err)
		}
		if line = append(line, part...); len(line) > listSize {
			return l, errors.New("the list of the files is too long")
		}
	}
	line = line[:len(line)-1]
	other := errors.New("the list does not belong to these files")
	if fmt.Sprintf("%x", sha256.Sum256(line)) != name {
		return l, other
	}
	// Anybody can name a list of their own correctly, so count before decoding.
	if inspect.FewValues(line, MaxFiles+1) != nil {
		return l, fmt.Errorf("more than %d files and folders", MaxFiles)
	}
	if json.Unmarshal(line, &l) != nil || !bytes.Equal(line, l.encode()) {
		return List{}, other
	}
	return l, l.check()
}

// readStream checks a stream and gives each entry to add, which reads all of a
// file. Nothing about the stream is known before: it comes out of an archive.
func readStream(ctx context.Context, src io.Reader, name string, add func(Entry, io.Reader) error) (List, error) {
	in := bufio.NewReaderSize(src, 64<<10)
	l, err := readList(in, name)
	if err != nil {
		return List{}, err
	}
	for _, e := range l.Entries {
		if err = ctx.Err(); err != nil {
			return List{}, err
		}
		hash := sha256.New()
		file := io.LimitReader(in, e.Bytes)
		if err = add(e, io.TeeReader(file, hash)); err != nil {
			return List{}, err
		}
		if e.Kind == "" && hex.EncodeToString(hash.Sum(nil)) != e.SHA256 {
			return List{}, fmt.Errorf("%q is damaged", e.Path)
		}
	}
	if _, err = in.ReadByte(); err != io.EOF {
		return List{}, errors.Join(errors.New("there is more after the files"), err)
	}
	return l, nil
}

// Check reads a whole stream and writes nothing.
func Check(ctx context.Context, src io.Reader, name string) (List, error) {
	return readStream(ctx, src, name, func(_ Entry, file io.Reader) error {
		_, err := io.Copy(io.Discard, file)
		return err
	})
}

// Load publishes the tree of a stream. The files go through a draft like those
// of every other archive.
func Load(ctx context.Context, root string, src io.Reader, name string) error {
	d, err := Begin(root)
	if err != nil {
		return err
	}
	defer d.Discard()
	_, err = readStream(ctx, src, name, func(e Entry, file io.Reader) error {
		switch e.Kind {
		case Folder:
			return d.Folder(e.Path)
		case Link:
			return d.Link(e.Path, e.Target)
		}
		return d.File(e.Path, e.Executable, e.Bytes, file)
	})
	if err != nil {
		return err
	}
	got, err := d.Publish(ctx)
	if err == nil && got != name {
		err = errors.New("the published files have another name")
	}
	return err
}

// locked opens a folder and locks it, or returns nil if somebody else has it.
func locked(dir string, alone bool) (*os.File, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	how := unix.LOCK_SH
	if alone {
		how = unix.LOCK_EX
	}
	if err = unix.Flock(int(f.Fd()), how|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = nil
		}
		return nil, err
	}
	return f, nil
}

// Hold keeps Remove away from a tree until release, also in another program. It
// is for whoever needs the files without a version that names them.
func Hold(ctx context.Context, root, name string) (release func(), err error) {
	app, err := Dir(root, name)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(app)
	for {
		f, err := locked(dir, false)
		if err != nil {
			return nil, err
		}
		if f != nil {
			// The lock can be on a folder that was removed or replaced meanwhile.
			mine, err := f.Stat()
			if err == nil {
				var now os.FileInfo
				if now, err = os.Lstat(dir); err == nil && os.SameFile(mine, now) {
					return func() { f.Close() }, nil
				}
			}
			f.Close()
			if err != nil {
				return nil, err
			}
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Remove deletes a tree that nothing names any more. It leaves one that
// somebody holds, and says so.
func Remove(root, name string) (gone bool, err error) {
	app, err := Dir(root, name)
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(app)
	f, err := locked(dir, true)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || f == nil {
		return false, err
	}
	defer f.Close()
	// Without its list a tree that is only half there never counts as complete.
	if err = os.Remove(filepath.Join(dir, listFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, os.RemoveAll(dir)
}
