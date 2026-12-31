// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"io"
	"io/fs"
)

// View reads single files of a tree. It opens them by their real path only,
// never through a link, because the list knows where the links lead.
type View struct {
	Files fs.FS
	List  List
	// Resolve follows links.
	Resolve func(name string, writable []string) (string, error)
	kinds   map[string]string // Plain, Folder or Link.
}

// Plain is what Kind says about an ordinary file.
const Plain = "file"

func NewView(files fs.FS, list List) *View {
	v := &View{Files: files, List: list, Resolve: list.Resolver(), kinds: make(map[string]string, len(list.Entries))}
	for _, e := range list.Entries {
		v.kinds[e.Path] = e.Kind
		if e.Kind == "" {
			v.kinds[e.Path] = Plain
		}
	}
	return v
}

// Kind is empty for a name that is not in the list.
func (v *View) Kind(name string) string { return v.kinds[name] }

// File returns the real path of a file, also through links.
func (v *View) File(name string) (string, bool) {
	real, err := v.Resolve(name, nil)
	return real, err == nil && v.kinds[real] == Plain
}

func (v *View) Has(name string) bool { _, ok := v.File(name); return ok }

func (v *View) HasFolder(name string) bool {
	real, err := v.Resolve(name, nil)
	return err == nil && (real == "." || v.kinds[real] == Folder)
}

// Read returns a text that is no longer than this, or nothing.
func (v *View) Read(name string, most int64) []byte {
	real, ok := v.File(name)
	if !ok {
		return nil
	}
	f, err := v.Files.Open(real)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, most+1))
	if err != nil || int64(len(data)) > most {
		return nil
	}
	return data
}
