// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// A small archive cannot make its reader take gigabytes of memory.
func TestForgedManifestInMemory(t *testing.T) {
	list := func(entry string) string { return strings.Repeat(entry+",", (maxManifest-200)/(len(entry)+1)) + entry }
	for what, text := range map[string]string{
		"sites":            `{"Environments":[` + list("null") + `]}`,
		"versions":         `{"Environments":[{"Revisions":[` + list("{}") + `]}]}`,
		"kept folders":     `{"Environments":[{"Kept":[` + list("{}") + `]}]}`,
		"left-out folders": `{"Environments":[{"Kept":[{"LeaveOut":[` + list(`""`) + `]}]}]}`,
		"members":          `{"Entries":[` + list("{}") + `]}`,
	} {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		if err := errors.Join(w.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(text)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}), func() error { _, err := io.WriteString(w, text); return err }(), w.Close()); err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Verify(&b, uuid.NewString())
		runtime.ReadMemStats(&after)
		// All of it together, so the peak was lower.
		if got := (after.TotalAlloc - before.TotalAlloc) >> 20; err == nil || got > 500 {
			t.Error(what, got, "MiB", err)
		}
	}
}
