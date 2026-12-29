// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/tree"
)

// The files of a version are one member, files/<digest>, whichever sites run
// them: staging and production often have the same. The member is a stream of
// package tree, so nothing here unpacks a path of the archive, and the digest
// covers all of it.
const filesFolder = "files/"

// FilesPath is where Unpack puts that member, still as a stream.
func FilesPath(dir, digest string) string { return filepath.Join(dir, "files", digest) }

// Files adds the files of a version, unless they are there already.
func (w *Writer) Files(root, digest string) error {
	name := filesFolder + digest
	if w.names[name] {
		return nil
	}
	release, err := tree.Hold(w.ctx, root, digest)
	if err != nil {
		return err
	}
	defer release()
	list, err := tree.Read(root, digest)
	if err != nil {
		return err
	}
	return w.write(Entry{Name: name, Size: list.StreamSize(), Mode: 0600}, func(dst io.Writer) error {
		return tree.Save(w.ctx, root, digest, dst)
	})
}

// checkFiles compares the files with the versions that run them. What a stream
// holds was checked when it was read.
func (m *Manifest) checkFiles(seen map[string]bool) error {
	bad := errors.New("the files of a version do not belong to this backup")
	used := map[string]bool{}
	for _, e := range m.Environments {
		if e.Files != e.Site.Active.Tree.Files || e.Files != "" && !seen[filesFolder+e.Files] {
			return bad
		}
		used[filesFolder+e.Files] = true
	}
	for name := range seen {
		if strings.HasPrefix(name, filesFolder) && !used[name] {
			return bad
		}
	}
	return nil
}
