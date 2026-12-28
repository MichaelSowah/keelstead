// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/keelstead/keelstead/internal/archive"
)

// Unpack reads a verified private snapshot twice. Only regular files and
// directories can enter the new scratch directory. Apply no archive modes,
// ownership, links or saved host configuration to the running installation.
func Unpack(ctx context.Context, src io.Reader, id, dir string) (Manifest, string, error) {
	return unpack(ctx, src, id, dir, false)
}

func UnpackSite(ctx context.Context, src io.Reader, id, dir string) (Manifest, string, error) {
	return unpack(ctx, src, id, dir, true)
}

func unpack(ctx context.Context, src io.Reader, id, dir string, one bool) (Manifest, string, error) {
	var empty Manifest
	if file, ok := src.(*os.File); ok {
		// It is copied and then unpacked beside the copy.
		st, err := file.Stat()
		if err == nil {
			err = CheckSpace(ctx, SpaceNeed{Path: dir, Bytes: 2 * uint64(st.Size())})
		}
		if err != nil {
			return empty, "", err
		}
	}
	f, err := os.CreateTemp(dir, ".verified-*")
	if err != nil {
		return empty, "", err
	}
	defer f.Close()
	if err = os.Remove(f.Name()); err != nil {
		return empty, "", err
	}
	sum := sha256.New()
	m, err := Verify(io.TeeReader(src, io.MultiWriter(f, sum)), id)
	if err != nil {
		return empty, "", err
	}
	if one {
		if !ValidID(m.Scope) || len(m.Environments) != 1 {
			return empty, "", errors.New("expected one site backup")
		}
		for _, e := range m.Entries {
			// Verify has compared the files of a version with the site.
			if !strings.HasPrefix(e.Name, "sites/"+m.Scope+"/") && !strings.HasPrefix(e.Name, filesFolder) {
				return empty, "", errors.New("unexpected sibling or host payload")
			}
		}
	} else if m.Scope != "host" {
		return empty, "", errors.New("fresh-server restore requires a whole-host backup")
	}
	if err = m.roomFor(ctx, dir); err != nil {
		return empty, "", err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return empty, "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, "", err
	}
	defer root.Close()
	tr := tar.NewReader(f)
	for _, entry := range m.Entries {
		if err = ctx.Err(); err != nil {
			return empty, "", err
		}
		h, e := tr.Next()
		if e != nil || h.Name != entry.Name || h.Size != entry.Size || entry.Mode < 0 || entry.Mode > 0777 {
			return empty, "", errors.New("unexpected archive metadata")
		}
		name := entry.Name
		switch name {
		case coverageMember, "host/inventory.db", "host/keelstead.yaml", "host/Caddyfile", "host/targets.json", "host/pg_hba.conf":
			if entry.Directory {
				return empty, "", errors.New("invalid host member")
			}
		default:
			if strings.HasPrefix(name, filesFolder) {
				break // Verify has read this file, and only package tree unpacks it.
			}
			parts := strings.SplitN(name, "/", 4)
			if len(parts) == 4 && parts[0] == "sites" && ValidID(parts[1]) && parts[2] == "databases" && furtherDump(parts[3]) && !entry.Directory {
				break
			}
			if len(parts) < 3 || parts[0] != "sites" || !ValidID(parts[1]) || (parts[2] != "uploads" && parts[2] != "kept" && parts[2] != "static" && (len(parts) != 3 || entry.Directory || parts[2] != "records.json" && parts[2] != "postgres.dump" && parts[2] != "node.json")) {
				return empty, "", errors.New("unexpected restore member")
			}
		}
		if err = entry.unpack(root, tr); err != nil {
			return empty, "", entry.Failed(err)
		}
	}
	return m, fmt.Sprintf("%x", sum.Sum(nil)), nil
}

func (e Entry) unpack(root *os.Root, src io.Reader) error {
	if err := root.MkdirAll(path.Dir(e.Name), 0700); err != nil {
		return err
	}
	if e.Directory {
		return root.Mkdir(e.Name, 0700)
	}
	out, err := root.OpenFile(e.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(out, src, e.Size)
	return errors.Join(err, out.Close())
}

// Failed says at which member a restore stopped. The system repeats the whole
// name, which can be very long.
func (e Entry) Failed(err error) error {
	var at *fs.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	return fmt.Errorf("cannot restore %q: %w", archive.Shown(e.Name), err)
}

// roomFor checks once more when all members are known. Many small files take
// more than their bytes.
func (m Manifest) roomFor(ctx context.Context, dir string) error {
	var need uint64
	for _, e := range m.Entries {
		need += uint64(e.Size) + 4096
	}
	return CheckSpace(ctx, SpaceNeed{Path: dir, Bytes: need})
}
