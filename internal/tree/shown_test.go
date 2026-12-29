// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package tree

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// Somebody else can write the names in an archive. An error shows enough of one
// to find it, and nothing that changes the text around it.
func TestErrorsCutNames(t *testing.T) {
	huge := strings.Repeat("x", 32<<20)
	long := strings.Repeat("\u202e", 300)
	valid := "vendor/" + strings.Repeat(strings.Repeat("\u202e", 80)+"/", 3) + "a"
	d, err := Begin(filepath.Join(t.TempDir(), "trees"))
	check(t, err)
	defer d.Discard()
	file := func(name string) error { return d.File(name, false, 1, strings.NewReader("")) }
	errs := map[string]error{
		"huge": SafePath(huge), "folder": ValidName(huge + "/a"), "back": ValidName("../" + huge), "signs": ValidName(long),
		"deep": ValidName(strings.Repeat("deep/", 200) + "a"), "link": validTarget(huge, "/etc"),
		"size": file(valid), "list": List{Entries: []Entry{{Path: valid}}}.check(), "changed": changed(huge, nil),
	}
	l := List{Entries: []Entry{{Path: huge}}}
	_, errs["stream"] = Check(t.Context(), bytes.NewReader(append(l.encode(), '\n')), l.Digest())
	for name, err := range errs {
		if err == nil || len(err.Error()) > 1000 || strings.Contains(err.Error(), `\u202e`) {
			text := ""
			if err != nil {
				text = err.Error()[:min(len(err.Error()), 200)]
			}
			t.Error(name, text)
		}
	}
}
