// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package static publishes verified file trees outside the private host state.
package static

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"golang.org/x/sys/unix"
)

const Root = "/srv/keelstead-public"
const maxBytes = 1 << 30

type Entry struct {
	Path   string
	Bytes  int64
	SHA256 string
}

type Manifest struct {
	Files []Entry
	Bytes int64
}

func (m Manifest) encode() []byte {
	b, _ := json.Marshal(m)
	return b
}

func (m Manifest) Digest() string { return fmt.Sprintf("%x", sha256.Sum256(m.encode())) }
func (m Manifest) Index() string  { return m.IndexAt(".") }

// IndexAt returns the digest of the nonempty index file a folder serves.
func (m Manifest) IndexAt(folder string) string {
	name := path.Join(folder, "index.html")
	for _, e := range m.Files {
		if e.Path == name && e.Bytes > 0 {
			return e.SHA256
		}
	}
	return ""
}

// CheckFolder explains why a folder of this bundle cannot be served.
func (m Manifest) CheckFolder(folder string) error {
	if m.IndexAt(folder) != "" {
		return nil
	}
	if folder == "" || folder == "." {
		return errors.New("a nonempty index.html is required")
	}
	if m.Serves(folder).Files > 0 {
		return site.FolderIndex
	}
	return site.FolderMissing
}

// Served counts what visitors can download from the selected folder.
type Served struct {
	Files int
	Bytes int64
}

func (m Manifest) Serves(folder string) (n Served) {
	for _, e := range m.Files {
		if folder == "" || folder == "." || strings.HasPrefix(e.Path, folder+"/") {
			n.Files++
			n.Bytes += e.Bytes
		}
	}
	return
}

// CheckFiles applies to files in front of a proxy. They need no index. A
// file at the health path would answer for an application that is down.
func (m Manifest) CheckFiles(folder, health string) error {
	if m.Serves(folder).Files == 0 {
		if folder == "" || folder == "." {
			return errors.New("there are no files to publish")
		}
		return site.FolderMissing
	}
	name := strings.TrimPrefix(health, "/")
	if folder != "" && folder != "." {
		name = folder + "/" + name
	}
	if slices.ContainsFunc(m.Files, func(e Entry) bool { return e.Path == name }) {
		return site.FolderHealth
	}
	return nil
}

func Directory(root, id, digest string) (string, error) {
	parsed, err := uuid.Parse(id)
	b, e := hex.DecodeString(digest)
	if err != nil || parsed.String() != id || e != nil || len(b) != 32 || strings.ToLower(digest) != digest {
		return "", errors.New("invalid static release identity")
	}
	return filepath.Join(root, id, digest), nil
}

func allowed(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	name = strings.ToLower(name)
	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, "\\\r\n\t") {
		return false
	}
	switch name {
	case "dockerfile", "compose.yaml", "docker-compose.yml", "id_rsa", "id_ed25519", "credentials", "wp-config.php", "node_modules", "web.config", "composer.json", "composer.lock":
		return false
	}
	switch filepath.Ext(name) {
	case ".pem", ".key", ".p12", ".pfx", ".env", ".sql", ".sqlite", ".db", ".php", ".bak", ".age":
		return false
	}
	return true
}

// Traverse by directory descriptor and open each entry without following links.
// Only regular single-link files enter a release. Empty directories are omitted.
func scan(ctx context.Context, src, dest string) (Manifest, error) {
	var m Manifest
	path, err := filepath.Abs(src)
	if err != nil || src == "" || path == "/" {
		return m, errors.New("expected a build directory")
	}
	root, err := os.Open("/")
	if err != nil {
		return m, err
	}
	for _, name := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		child, e := open(root, name, unix.O_DIRECTORY)
		root.Close()
		if e != nil {
			return m, e
		}
		root = child
	}
	defer root.Close()
	count := 0
	var walk func(*os.File, string, int) error
	walk = func(dir *os.File, rel string, depth int) error {
		if depth > 64 {
			return errors.New("static tree too deep")
		}
		entries, err := dir.ReadDir(50001 - count)
		if err != nil && err != io.EOF {
			return err
		}
		count += len(entries)
		if count > 50000 {
			return errors.New("static tree exceeds 50000 entries")
		}
		// ReadDir on a descriptor returns filesystem order.
		slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			child := filepath.Join(rel, name)
			if !allowed(name) || (!entry.IsDir() && !entry.Type().IsRegular()) {
				return fmt.Errorf("unsupported static entry %q", child)
			}
			f, err := open(dir, name, 0)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				err = walk(f, child, depth+1)
			} else {
				err = m.copyFile(f, child, dest)
			}
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	return m, walk(root, "", 0)
}

func open(parent *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC|flags, 0)
	if err != nil {
		return nil, fmt.Errorf("open static entry %q: %w", name, err)
	}
	return os.NewFile(uintptr(fd), filepath.Join(parent.Name(), name)), nil
}

func (m *Manifest) copyFile(f *os.File, name, dest string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > maxBytes-m.Bytes {
		return errors.New("expected regular files with a single link totaling at most 1 GiB")
	}
	hash := sha256.New()
	var w io.Writer = hash
	var out *os.File
	if dest != "" {
		path := filepath.Join(dest, name)
		if err = os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		out, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer out.Close()
		w = io.MultiWriter(hash, out)
	}
	n, err := io.Copy(w, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return err
	}
	if n != info.Size() {
		return errors.New("file changed during copy")
	}
	if out != nil {
		if err = out.Chmod(0444); err != nil {
			return err
		}
		if err = out.Sync(); err != nil {
			return err
		}
	}
	m.Bytes += n
	m.Files = append(m.Files, Entry{name, n, hex.EncodeToString(hash.Sum(nil))})
	return nil
}

func ownedDir(path string) error {
	if err := os.Mkdir(path, 0755); err == nil {
		return os.Chmod(path, 0755)
	} else if !os.IsExist(err) {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode().Perm() != 0755 || int(i.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("unexpected static directory owner or mode")
	}
	return nil
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func Verify(ctx context.Context, root, id, digest string) (Manifest, error) {
	dir, err := Directory(root, id, digest)
	if err != nil {
		return Manifest{}, err
	}
	return verifyTree(ctx, dir, digest)
}

func verifyTree(ctx context.Context, dir, digest string) (Manifest, error) {
	m, err := scan(ctx, filepath.Join(dir, "public"), "")
	if err != nil {
		return m, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil || digest != m.Digest() || !bytes.Equal(data, m.encode()) {
		return m, errors.New("static manifest mismatch")
	}
	return m, nil
}

// Read returns a published manifest without rereading its files.
func Read(root, id, digest string) (m Manifest, err error) {
	dir, err := Directory(root, id, digest)
	if err != nil {
		return m, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return m, err
	}
	if json.Unmarshal(data, &m) != nil || m.Digest() != digest || !bytes.Equal(data, m.encode()) {
		return m, errors.New("static manifest mismatch")
	}
	return m, nil
}

// Publish snapshots the source and re-reads the copy. A digest is never
// replaced, even when an operator reuses the original source directory.
// The check sees the scanned files before anything is written.
func Publish(ctx context.Context, root, id, src string, check func(Manifest) error, preview bool) (Manifest, error) {
	m, err := scan(ctx, src, "")
	if err == nil {
		err = check(m)
	}
	if err != nil || preview {
		return m, err
	}
	dir, err := Directory(root, id, m.Digest())
	if err != nil {
		return m, err
	}
	parent := filepath.Dir(dir)
	for _, d := range []string{root, parent} {
		if err = ownedDir(d); err != nil {
			return m, err
		}
	}
	if _, err = os.Lstat(dir); err == nil {
		return Verify(ctx, root, id, m.Digest())
	} else if !os.IsNotExist(err) {
		return m, err
	}
	tmp, err := os.MkdirTemp(parent, ".publish-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(tmp)
	copy, err := scan(ctx, src, filepath.Join(tmp, "public"))
	if err != nil {
		return m, err
	}
	if copy.Digest() != m.Digest() {
		return m, errors.New("static source changed during publication")
	}
	if err = os.WriteFile(filepath.Join(tmp, "manifest.json"), m.encode(), 0600); err != nil {
		return m, err
	}
	if err = filepath.WalkDir(tmp, func(path string, entry os.DirEntry, e error) error {
		if e != nil || !entry.IsDir() {
			return e
		}
		if e = os.Chmod(path, 0755); e != nil {
			return e
		}
		return syncPath(path)
	}); err != nil {
		return m, err
	}
	if err = syncPath(filepath.Join(tmp, "manifest.json")); err != nil {
		return m, err
	}
	if _, err = verifyTree(ctx, tmp, m.Digest()); err != nil {
		return m, err
	}
	if err = os.Rename(tmp, dir); err != nil {
		return m, err
	}
	for _, path := range []string{parent, root, filepath.Dir(root)} {
		if err = syncPath(path); err != nil {
			return m, err
		}
	}
	return m, nil
}
