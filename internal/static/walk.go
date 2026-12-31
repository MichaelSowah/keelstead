// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"syscall"
)

// ErrChanged says that somebody wrote a file while it was read.
var ErrChanged = errors.New("file changed during copy")

// ErrTooLarge says that the files have more than 1 GiB together.
var ErrTooLarge = errors.New("the files have more than 1 GiB together")

// Walk reads the files of an open folder that others can change meanwhile, with
// the names that a rule accepts. Each goes to keep, or only into the list. It
// follows no link, and a program or a link refuses the folder with its name.
func Walk(ctx context.Context, dir *os.File, rule string, keep func(name string, size int64, src io.Reader) error) (Manifest, error) {
	var m Manifest
	verdict, err := ruleOf(rule)
	if err != nil {
		return m, err
	}
	err = m.walk(ctx, dir, verdict, func(f *os.File, name string) error {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return &Refused{Path: name, Err: errors.New("expected regular files with a single link")}
		}
		if info.Size() > maxBytes-m.Bytes {
			return ErrTooLarge
		}
		hash, n := sha256.New(), count(0)
		src := io.TeeReader(io.LimitReader(f, info.Size()+1), io.MultiWriter(hash, &n))
		if keep != nil {
			err = keep(name, info.Size(), src)
		}
		if err == nil {
			_, err = io.Copy(io.Discard, src)
		}
		if int64(n) != info.Size() && ctx.Err() == nil {
			return errors.Join(ErrChanged, err)
		}
		if err != nil {
			return err
		}
		m.Bytes += info.Size()
		m.Files = append(m.Files, Entry{name, info.Size(), hex.EncodeToString(hash.Sum(nil))})
		return nil
	})
	return m, err
}

type count int64

func (c *count) Write(p []byte) (int, error) { *c += count(len(p)); return len(p), nil }
