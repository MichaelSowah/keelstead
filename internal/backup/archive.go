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

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/vault"
)

const maxManifest = 96 << 20
const maxEntries = 250000

// maxValues is what the lists of a manifest can have beside its members, such
// as sites, versions and left-out folders.
const maxValues = 100000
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
	// Databases lists all of them, the main one first. Older archives have
	// one at most and leave this out.
	Databases []DatabaseCopy `json:",omitempty"`
	// Files names the files that the active version of this site runs. They are
	// in this archive, see Writer.Files. A finished image has none.
	Files string `json:",omitempty"`
	// Kept are the kept folders with data of this site. They are in this
	// archive too, see Writer.Kept.
	Kept []KeptFolder `json:",omitempty"`
	// Named is there if the archive lacks some of the uploads, or has them only
	// as they were while they changed. It has no path.
	Named *KeptFolder `json:",omitempty"`
	// Removed names the files of earlier static versions that Keelstead removed
	// on purpose, in order. Any other version without its files is an error.
	Removed []string `json:",omitempty"`
}

// WithoutFiles reports whether the files of a version were removed on purpose.
func (e Environment) WithoutFiles(digest string) bool { return slices.Contains(e.Removed, digest) }

// checkRemoved accepts only the files of earlier versions, and only if they are
// not in the archive after all.
func (e Environment) checkRemoved(schema int, seen map[string]bool) error {
	if len(e.Removed) == 0 {
		return nil
	}
	history := map[string]bool{}
	for _, r := range e.Revisions {
		history[r.Release.Digest] = true
	}
	for i, digest := range e.Removed {
		if schema < inventory.StaticFilesSchemaVersion || e.Site.Type != "static" || !history[digest] || digest == e.Site.Active.Digest ||
			i > 0 && e.Removed[i-1] >= digest || seen["sites/"+e.Site.ID+"/static/"+digest] || seen["sites/"+e.Site.ID+"/static/"+digest+"/manifest.json"] {
			return errors.New("invalid list of removed files")
		}
	}
	return nil
}

// DatabaseCopy describes one database in an archive. Each is consistent by
// itself. Two of them are not copied at the same instant.
type DatabaseCopy struct {
	ID, Name, Engine, Version, Database, Owner, App string
	Snapshot                                        time.Time
	// Users are the ones a developer added. A copy does not get them.
	Users []site.DatabaseUser `json:",omitempty"`
	// Logins holds, sealed with the server's key, what the database server
	// kept in place of each password. Only a backup of a whole server has them.
	Logins *vault.Record `json:",omitempty"`
}

// DumpName is the file of a database in the folder of its site. The old name
// stays for what older versions wrote, a first database on PostgreSQL.
func DumpName(s site.Site, d site.Database) string {
	if d.ID == s.Database.ID && !d.MySQL() {
		return "postgres.dump"
	}
	return "databases/" + d.ID + ".dump"
}

func furtherDump(name string) bool {
	id, ok := strings.CutSuffix(name, ".dump")
	return ok && ValidID(id)
}

// checkDatabases compares the list with the site. The files themselves are
// counted by the caller.
func (e Environment) checkDatabases(seen map[string]bool) error {
	bad := errors.New("incomplete databases of a site")
	all := e.Site.Databases()
	if len(e.Databases) == 0 && len(all) < 2 && !e.Site.Database.MySQL() {
		all = nil
	}
	if len(e.Databases) != len(all) {
		return bad
	}
	for i, d := range all {
		c, engine := e.Databases[i], site.PostgreSQL
		if d.MySQL() {
			engine = site.MySQL
		}
		if c.ID != d.ID || c.Name != d.Name || c.Database != d.Physical() || c.Owner != d.Role(true) || c.App != d.Role(false) || c.Version == "" || c.Snapshot.IsZero() ||
			c.Engine != engine || !seen["sites/"+e.Site.ID+"/"+DumpName(e.Site, d)] {
			return bad
		}
	}
	return nil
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
	// Holes says that the member has only the data of the file, see saveParts.
	Holes bool  `json:",omitempty"`
	disk  int64 // See Takes.
}

type Writer struct {
	ctx     context.Context
	tar     *tar.Writer
	entries []Entry
	names   map[string]bool
	// text is what the entries take in the manifest.
	text  int
	sizes Sizes
}

// errMany stops at the entry that does not fit, not after the last one.
var errMany = errors.New("too many files, or very long names, for one backup")

func ValidID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func validName(s string) bool {
	return fs.ValidPath(s) && s != "." && !strings.ContainsRune(s, 0) && utf8.ValidString(s)
}

func (w *Writer) add(e Entry, r io.Reader) error {
	return w.write(e, func(dst io.Writer) error {
		_, err := io.CopyN(dst, r, e.Size)
		return err
	})
}

// write adds an entry whose content comes from fill, exactly e.Size bytes. The
// tar writer refuses more, and fewer with the next entry.
func (w *Writer) write(e Entry, fill func(io.Writer) error) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if !validName(e.Name) || w.names[e.Name] {
		return errors.New("invalid or duplicate backup entries")
	}
	// The manifest also has the records of the sites, and a member of its own.
	if w.text += entryText(e.Name); w.text > maxManifest-8<<20 || len(w.entries) >= maxEntries-1 {
		return errMany
	}
	w.names[e.Name] = true
	h := &tar.Header{Name: e.Name, Typeflag: tar.TypeReg, Size: e.Size, Mode: int64(e.Mode), Uid: e.UID, Gid: e.GID, Format: tar.FormatPAX}
	if e.Directory {
		h.Typeflag = tar.TypeDir
	} else if e.Holes {
		h.Typeflag = typeHoles
	}
	if err := w.tar.WriteHeader(h); err != nil {
		return err
	}
	hash := sha256.New()
	if err := fill(io.MultiWriter(w.tar, hash)); err != nil {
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
		return w.sizes.Blame(err)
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
	disk := map[int]int64{} // Of members with holes.
	seen := map[string]bool{}
	var coverage []byte
	nodeRecords := map[string]string{}
	for {
		h, err := tr.Next()
		if err != nil {
			return m, fmt.Errorf("incomplete backup: %w", err)
		}
		if !validName(h.Name) || seen[h.Name] || len(entries) >= maxEntries || h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir && (h.Typeflag != typeHoles || !mayHaveHoles(h.Name)) {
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
			if err = inspect.FewValues(b, len(entries)+maxValues); err != nil {
				return m, fmt.Errorf("invalid manifest: %w", err)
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
			for i, n := range disk {
				m.Entries[i].disk = n
			}
			if m.Schema > inventory.NewestVersion {
				return m, fmt.Errorf("unsupported backup inventory schema %d", m.Schema)
			}
			if m.Scope == "host" {
				if !seen["host/inventory.db"] || !seen["host/keelstead.yaml"] {
					return m, errors.New("incomplete host set")
				}
			} else if len(m.Environments) != 1 || m.Scope != m.Environments[0].Site.ID || seen["host/inventory.db"] {
				return m, errors.New("invalid environment scope")
			}
			if err := errors.Join(m.checkFiles(seen), m.checkKept(entries)); err != nil {
				return m, err
			}
			further := 0
			for name := range seen {
				if parts := strings.Split(name, "/"); len(parts) > 3 && parts[0] == "sites" && parts[2] == "databases" {
					further++
				}
			}
			for _, env := range m.Environments {
				s := env.Site
				further -= len(s.Further)
				if s.Database.MySQL() {
					further--
				}
				if s.Type == "node" && m.Schema < inventory.NodeSchemaVersion {
					return m, fmt.Errorf("invalid backup site specification: %w", inventory.ErrNodeSchema)
				}
				if s.Type == "python" && m.Schema < inventory.TypesSchemaVersion {
					return m, fmt.Errorf("invalid backup site specification: %w", site.PythonUpgrade)
				}
				if err := s.WordPress.Validate(); err != nil {
					return m, err
				}
				if s.WordPress.Mode != "" && m.Schema < inventory.AppsSchemaVersion {
					return m, fmt.Errorf("invalid backup site specification: %w", site.AppsUpgrade)
				}
				if err := s.Spec.Validate(); err != nil {
					return m, fmt.Errorf("invalid backup site specification: %w", err)
				}
				prefix := "sites/" + s.ID + "/"
				if !ValidID(s.ID) || s.ServerID != m.ServerID || !seen[prefix+"records.json"] || int64(len(env.Revisions)) != s.Revision || s.Uploads && !seen[prefix+"uploads"] || s.Database.ID != "" && !seen[prefix+DumpName(s, s.Database)] {
					return m, errors.New("incomplete site set")
				}
				if err := env.checkDatabases(seen); err != nil {
					return m, err
				}
				if s.Type == "node" {
					if err := env.checkNode(nodeRecords[prefix+"node.json"]); err != nil {
						return m, err
					}
					delete(nodeRecords, prefix+"node.json")
				}
				if err := env.checkRemoved(m.Schema, seen); err != nil {
					return m, err
				}
				for i, r := range env.Revisions {
					if s.Type != "node" && strings.HasPrefix(r.Release.Runtime, "Node.js ") || !s.ValidRuntime(r.Release.Runtime) && s.Type == "python" {
						return m, errors.New("backup runtime and site type disagree")
					}
					digest := s.Bundle(r.Release)
					if int64(i+1) != r.Number || digest != "" && !env.WithoutFiles(digest) && !seen[prefix+"static/"+digest+"/manifest.json"] {
						return m, errors.New("incomplete release history")
					}
				}
			}
			if further != 0 {
				return m, errors.New("unexpected database in a backup")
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
			entries = append(entries, Entry{Name: h.Name, UID: h.Uid, GID: h.Gid, Mode: int(h.Mode), Size: h.Size, SHA256: fmt.Sprintf("%x", sha256.Sum256(coverage))})
			continue
		}
		hash := sha256.New()
		var n int64
		if name, ok := strings.CutPrefix(h.Name, filesFolder); ok {
			var list tree.List
			list, err = tree.Check(context.Background(), io.TeeReader(tr, hash), name)
			n = list.StreamSize()
		} else if h.Typeflag == typeHoles {
			n = h.Size
			disk[len(entries)], err = checkParts(io.TeeReader(tr, hash))
		} else {
			n, err = io.Copy(hash, tr)
		}
		if err != nil {
			return m, err
		}
		digest := fmt.Sprintf("%x", hash.Sum(nil))
		if strings.HasSuffix(h.Name, "/node.json") && strings.Count(h.Name, "/") == 2 && strings.HasPrefix(h.Name, "sites/") {
			nodeRecords[h.Name] = digest
		}
		entries = append(entries, Entry{h.Name, h.Typeflag == tar.TypeDir, h.Uid, h.Gid, int(h.Mode), n, digest, h.Typeflag == typeHoles, 0})
	}
}
