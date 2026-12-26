// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"strings"
	"testing"
)

type labTerminal struct {
	io.Reader
	io.Writer
}

func (labTerminal) Close() error { return nil }

func TestConfirmInstall(t *testing.T) {
	for answer, want := range map[string]bool{"y\n": true, "Yes\n": true, "\n": false, "n\n": false, "yes": false, "yep\n": false} {
		var shown strings.Builder
		err := confirmInstall(func() (io.ReadWriteCloser, error) {
			return labTerminal{strings.NewReader(answer), &shown}, nil
		})
		if (err == nil) != want || !strings.Contains(shown.String(), "[y/N]") {
			t.Errorf("%q: %v %q", answer, err, shown.String())
		}
	}
	if confirmInstall(func() (io.ReadWriteCloser, error) { return nil, io.EOF }) == nil {
		t.Error("installed without a terminal")
	}
}
