// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package backup writes and checks Keelstead's encrypted recovery sets.
package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const maxManifest = 64 << 20
const maxEntries = 250000
const Archive = "archive.tar.age"

type Revision struct {
	Number  int64
	Mode    string
	Release site.Candidate
}

type Environment struct {
	Site                             site.Site
	Retired                          bool
	Revisions                        []Revision
	Database, AppRole, MigrationRole string
	PostgreSQLMajor                  int
	DatabaseSnapshot                 time.Time `json:",omitzero"`
}

type Manifest struct {
	Coverage                                                  *CoverageV1 `json:"-"`
	Format, Schema, KeyVersion                                int
	ID, ServerID, Scope, Version, OS, Architecture, Recipient string
	Started, Completed                                        time.Time
	Environments                                              []Environment
	Entries                                                   []Entry
}
type Entry struct {
	Name           string
	Directory      bool
	UID, GID, Mode int
	Size           int64
	SHA256         string
}

type Writer struct {
	ctx     context.Context
	tar     *tar.Writer
	entries []Entry
	names   map[string]bool
}

func ValidID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func validName(s string) bool {
	return fs.ValidPath(s) && s != "." && !strings.ContainsRune(s, 0) && utf8.ValidString(s)
}

func (w *Writer) add(e Entry, r io.Reader) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if !validName(e.Name) || w.names[e.Name] || len(w.entries) >= maxEntries {
		return errors.New("invalid, duplicate or excessive backup entries")
	}
	w.names[e.Name] = true
	h := &tar.Header{Name: e.Name, Typeflag: tar.TypeReg, Size: e.Size, Mode: int64(e.Mode), Uid: e.UID, Gid: e.GID, Format: tar.FormatPAX}
	if e.Directory {
		h.Typeflag = tar.TypeDir
	}
	if err := w.tar.WriteHeader(h); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(w.tar, hash), r, e.Size); err != nil {
		return err
	}
	e.SHA256 = fmt.Sprintf("%x", hash.Sum(nil))
	w.entries = append(w.entries, e)
	return nil
}

func (w *Writer) Dump(name string, f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Sys().(*syscall.Stat_t).Nlink != 0 {
		return errors.New("expected anonymous database dump")
	}
	return w.add(Entry{Name: name, Size: info.Size(), Mode: 0600}, f)
}

func (w *Writer) Bytes(name string, b []byte) error {
	return w.add(Entry{Name: name, Size: int64(len(b)), Mode: 0600}, bytes.NewReader(b))
}

func (w *Writer) JSON(name string, item any) error {
	b, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return w.Bytes(name, b)
}

func children(dir *os.File) ([]os.DirEntry, error) {
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

// Use descriptors relative to an already opened directory. Never follow
// application-controlled links or open a FIFO in blocking mode.
func openChild(dir *os.File, child os.DirEntry) (*os.File, error) {
	if !child.Type().IsRegular() && !child.IsDir() {
		return nil, errors.New("links and special files are not supported in backups")
	}
	fd, err := unix.Openat(int(dir.Fd()), child.Name(), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), child.Name()), nil
}

func (w *Writer) File(name string, f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() && (!info.Mode().IsRegular() || st.Nlink != 1) {
		return errors.New("backup requires directories or single-link regular files")
	}
	e := Entry{Name: name, UID: int(st.Uid), GID: int(st.Gid), Mode: int(info.Mode().Perm()), Directory: info.IsDir()}
	if !e.Directory {
		e.Size = info.Size()
	}
	if err = w.add(e, f); err != nil {
		return err
	}
	if e.Directory {
		entries, err := children(f)
		if err != nil {
			return err
		}
		for _, child := range entries {
			sub, err := openChild(f, child)
			if err != nil {
				return err
			}
			err = w.File(name+"/"+child.Name(), sub)
			sub.Close()
			if err != nil {
				return err
			}
		}
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) || after.Mode() != info.Mode() {
		return errors.New("files changed during backup")
	}
	return nil
}
func (w *Writer) Path(name, path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return w.File(name, f)
}

func Encrypt(ctx context.Context, dst io.Writer, recipient age.Recipient, m *Manifest, capture func(*Writer) error) error {
	enc, err := age.Encrypt(dst, recipient)
	if err != nil {
		return err
	}
	w := Writer{ctx: ctx, tar: tar.NewWriter(enc), names: map[string]bool{}}
	if err = capture(&w); err != nil {
		return err
	}
	m.Format = 1
	m.Completed = time.Now().UTC()
	m.Entries = w.entries
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > maxManifest {
		return errors.New("backup manifest too large")
	}
	if err = w.Bytes("manifest.json", b); err != nil {
		return err
	}
	if err = w.tar.Close(); err != nil {
		return err
	}
	return enc.Close()
}

// Verify consumes the decrypted stream to EOF, including the final age
// authentication result. Never extract files while checking a backup.
func Verify(src io.Reader, id string) (Manifest, error) {
	var m Manifest
	tr := tar.NewReader(src)
	var entries []Entry
	seen := map[string]bool{}
	var coverage []byte
	nodeRecords := map[string]string{}
	for {
		h, err := tr.Next()
		if err != nil {
			return m, fmt.Errorf("incomplete backup: %w", err)
		}
		if !validName(h.Name) || seen[h.Name] || len(entries) >= maxEntries || h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
			return m, errors.New("unexpected backup member")
		}
		seen[h.Name] = true
		if h.Name == "manifest.json" {
			if h.Size > maxManifest || h.Typeflag != tar.TypeReg {
				return m, errors.New("invalid manifest")
			}
			b, err := io.ReadAll(tr)
			if err != nil {
				return m, err
			}
			if err = json.Unmarshal(b, &m); err != nil {
				return m, err
			}
			// tar.Reader tolerates a missing terminator. Require exactly the writer's
			// final padding and two zero blocks, and reject trailing data.
			padding := make([]byte, 1024+(512-h.Size%512)%512)
			if _, err = io.ReadFull(src, padding); err != nil || !bytes.Equal(padding, make([]byte, len(padding))) {
				return m, errors.New("invalid archive terminator")
			}
			if n, err := io.Copy(io.Discard, src); err != nil || n != 0 {
				return m, errors.New("invalid end of backup stream")
			}
			if m.Format != 1 || !ValidID(m.ID) || !ValidID(m.ServerID) || m.ID != id || m.Schema < 1 || m.KeyVersion < 1 || m.Started.IsZero() || m.Completed.Before(m.Started) || !slices.Equal(entries, m.Entries) {
				return m, errors.New("backup identity, format or member mismatch")
			}
			if m.Schema > inventory.FolderSchemaVersion {
				return m, fmt.Errorf("unsupported backup inventory schema %d", m.Schema)
			}
			if m.Scope == "host" {
				if !seen["host/inventory.db"] || !seen["host/keelstead.yaml"] {
					return m, errors.New("incomplete host set")
				}
			} else if len(m.Environments) != 1 || m.Scope != m.Environments[0].Site.ID || seen["host/inventory.db"] {
				return m, errors.New("invalid environment scope")
			}
			for _, env := range m.Environments {
				s := env.Site
				if s.Type == "node" && m.Schema < inventory.NodeSchemaVersion {
					return m, fmt.Errorf("invalid backup site specification: %w", inventory.ErrNodeSchema)
				}
				if err := s.Spec.Validate(); err != nil {
					return m, fmt.Errorf("invalid backup site specification: %w", err)
				}
				prefix := "sites/" + s.ID + "/"
				if !ValidID(s.ID) || s.ServerID != m.ServerID || !seen[prefix+"records.json"] || int64(len(env.Revisions)) != s.Revision || s.Uploads && !seen[prefix+"uploads"] || s.Database.ID != "" && !seen[prefix+"postgres.dump"] {
					return m, errors.New("incomplete site set")
				}
				if s.Type == "node" {
					if err := env.checkNode(nodeRecords[prefix+"node.json"]); err != nil {
						return m, err
					}
					delete(nodeRecords, prefix+"node.json")
				}
				for i, r := range env.Revisions {
					if s.Type != "node" && strings.HasPrefix(r.Release.Runtime, "Node.js ") {
						return m, errors.New("backup runtime and site type disagree")
					}
					digest := s.Bundle(r.Release)
					if int64(i+1) != r.Number || digest != "" && !seen[prefix+"static/"+digest+"/manifest.json"] {
						return m, errors.New("incomplete release history")
					}
				}
			}
			if len(nodeRecords) != 0 {
				return m, errors.New("unexpected Node.js inventory record")
			}
			if err = m.checkCoverage(coverage); err != nil {
				return m, err
			}
			return m, nil
		}
		if h.Name == coverageMember {
			if h.Size <= 0 || h.Size > maxManifest || h.Typeflag != tar.TypeReg {
				return m, errors.New("invalid coverage member")
			}
			coverage, err = io.ReadAll(tr)
			if err != nil {
				return m, err
			}
			entries = append(entries, Entry{h.Name, false, h.Uid, h.Gid, int(h.Mode), h.Size, fmt.Sprintf("%x", sha256.Sum256(coverage))})
			continue
		}
		hash := sha256.New()
		n, err := io.Copy(hash, tr)
		if err != nil {
			return m, err
		}
		digest := fmt.Sprintf("%x", hash.Sum(nil))
		if strings.HasSuffix(h.Name, "/node.json") && strings.Count(h.Name, "/") == 2 && strings.HasPrefix(h.Name, "sites/") {
			nodeRecords[h.Name] = digest
		}
		entries = append(entries, Entry{h.Name, h.Typeflag == tar.TypeDir, h.Uid, h.Gid, int(h.Mode), n, digest})
	}
}
