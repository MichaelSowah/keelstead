// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

func TestRunFolderOptions(t *testing.T) {
	image := "--image=ghcr.io/team/app@sha256:" + strings.Repeat("a", 64)
	parse := func(options ...string) (*string, bool) {
		o, ok := parseRun(append(append([]string{"app.test"}, options...), "--", "work", "--root=elsewhere"))
		if ok && len(o.Args) != 2 {
			t.Fatal(o.Args)
		}
		return o.Folder, ok
	}
	for _, tc := range []struct {
		options []string
		want    string
	}{
		{[]string{image, "--root=web/en"}, "web/en"},
		{[]string{image, "--root=."}, "."},
		{[]string{image, "--default-root"}, ""},
	} {
		if f, ok := parse(tc.options...); !ok || f == nil || *f != tc.want {
			t.Error(tc.options, f, ok)
		}
	}
	for _, options := range [][]string{nil, {image}, {image, "--default-root=false"}} {
		if f, ok := parse(options...); !ok || f != nil {
			t.Error(options, f, ok)
		}
	}
	for _, options := range [][]string{
		{"--root=web"}, {"--default-root"}, // The active release has its own folder.
		{image, "--root=web", "--default-root"}, {image, "--root="}, {image, "--root=a", "--root=b"}, {image, "--root=a", "--root=b", "--root=c"},
	} {
		if _, ok := parse(options...); ok {
			t.Error("accepted", options)
		}
	}
}
