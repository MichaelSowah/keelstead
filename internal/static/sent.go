// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Refused names the file that keeps a whole folder back.
type Refused struct {
	Path string
	Err  error
}

func (r *Refused) Error() string { return fmt.Sprintf("%v: %q", r.Err, r.Path) }
func (r *Refused) Unwrap() error { return r.Err }

// Sent returns what Publish makes of one folder of checked files, from their
// list alone. A folder with a refused name gives an error.
func Sent(list tree.List, folder string) (m Manifest, err error) {
	verdict, err := ruleOf(site.UploadRule)
	if err != nil {
		return m, err
	}
	type entry struct {
		tree.Entry
		parts []string
	}
	var all []entry
	for _, e := range list.Entries {
		name, ok := e.Path, true
		if folder != "" && folder != "." {
			name, ok = strings.CutPrefix(e.Path, folder+"/")
		}
		if ok {
			e.Path = name
			all = append(all, entry{e, strings.Split(name, "/")})
		}
	}
	// Publish reads folder by folder, so "a/b" comes before "a.txt".
	slices.SortFunc(all, func(a, b entry) int { return slices.Compare(a.parts, b.parts) })
	left := ""
	for _, e := range all {
		if left != "" && strings.HasPrefix(e.Path, left+"/") {
			continue
		}
		kind := fs.FileMode(0)
		switch e.Kind {
		case tree.Folder:
			kind = fs.ModeDir
		case tree.Link:
			kind = fs.ModeSymlink
		}
		keep, err := verdict(e.parts[len(e.parts)-1], kind)
		if err != nil {
			return m, &Refused{e.Path, err}
		}
		switch {
		case !keep:
			left = e.Path
			m.left = append(m.left, e.Path)
		case e.Kind == "":
			m.Bytes += e.Bytes
			m.Files = append(m.Files, Entry{e.Path, e.Bytes, e.SHA256})
		}
	}
	return m, nil
}
