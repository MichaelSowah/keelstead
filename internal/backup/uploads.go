// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"io"
	"os"
	"strings"
)

// Uploads adds the uploads of a site, whose name in the archive is name. Like a
// kept folder they can change at any time, so f gets what could not be saved.
// Later arrivals can wait for the next backup.
func (w *Writer) Uploads(name string, f *KeptFolder, dir, tmp string) error {
	scratch, err := os.CreateTemp(tmp, "upload-*")
	if err != nil {
		return err
	}
	defer scratch.Close()
	if err = os.Remove(scratch.Name()); err != nil {
		return err
	}
	return w.uploads(name, f, dir, struct {
		io.ReadSeeker
		io.Writer
	}{scratch, GuardWrites(w.ctx, tmp, scratch)})
}

func (w *Writer) uploads(name string, f *KeptFolder, dir string, scratch io.ReadWriteSeeker) error {
	*f = KeptFolder{}
	id := ""
	if parts := strings.Split(name, "/"); len(parts) == 3 && parts[0] == "sites" {
		id = parts[1]
	}
	walk := keptWalk{ctx: w.ctx, f: f, sizes: &w.sizes, site: id, out: w, prefix: name, scratch: scratch, holes: uploadHoles, levels: uploadLevels}
	return walk.open(dir)
}

const (
	uploadAttempts = 3
	// uploadLevels is more than in a kept folder, because uploads never had a
	// limit. A path that is too long is named before.
	uploadLevels = 512
)
