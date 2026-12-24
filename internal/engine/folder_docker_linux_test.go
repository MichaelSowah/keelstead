// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// TestFolderDocker is opt-in and runs through
// scripts/acceptance/folder/check.sh in a disposable guest.
func TestFolderDocker(t *testing.T) {
	program := os.Getenv("KEELSTEAD_TEST_FOLDER")
	if program == "" {
		t.Skip("requires a disposable Docker guest")
	}
	docker := func(in io.Reader, args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", args...)
		cmd.Stdin = in
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	body, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	image := func(tag, config string, change ...string) string {
		var data bytes.Buffer
		w := tar.NewWriter(&data)
		add := func(h tar.Header, body string) {
			h.Size = int64(len(body))
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			_, _ = io.WriteString(w, body)
		}
		add(tar.Header{Name: "service", Mode: 0755}, string(body))
		add(tar.Header{Name: "etc/", Typeflag: tar.TypeDir, Mode: 0755}, "")
		add(tar.Header{Name: "etc/page.html", Mode: 0644}, "etc")
		add(tar.Header{Name: "etc/frankenphp/", Typeflag: tar.TypeDir, Mode: 0755}, "")
		add(tar.Header{Name: "etc/frankenphp/Caddyfile", Mode: 0644}, config)
		add(tar.Header{Name: "app/", Typeflag: tar.TypeDir, Mode: 0755}, "")
		add(tar.Header{Name: "app/web/", Typeflag: tar.TypeDir, Mode: 0755}, "")
		add(tar.Header{Name: "app/web/page.html", Mode: 0644}, "web")
		add(tar.Header{Name: "app/file", Mode: 0644}, "x")
		add(tar.Header{Name: "app/closed/", Typeflag: tar.TypeDir, Mode: 0700}, "")
		add(tar.Header{Name: "app/group/", Typeflag: tar.TypeDir, Mode: 0750, Gid: 65532}, "")
		add(tar.Header{Name: "app/in", Typeflag: tar.TypeSymlink, Linkname: "web"}, "")
		add(tar.Header{Name: "app/out", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, "")
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		args := []string{"import"}
		for _, c := range change {
			args = append(args, "--change", c)
		}
		docker(&data, append(args, "-", tag)...)
		return docker(nil, "image", "inspect", "--format", "{{.Id}}", tag)
	}
	const entry = `ENTRYPOINT ["docker-php-entrypoint"]`
	const run = `CMD ["--config","/etc/frankenphp/Caddyfile","--adapter","caddyfile"]`
	ids := map[string]string{
		"new:1":   image("new:1", "", "WORKDIR /app", `ENTRYPOINT ["/service"]`),
		"old:1":   image("old:1", "", `ENTRYPOINT ["/service"]`),
		"link:1":  image("link:1", "", "WORKDIR /app/in"),
		"php:1":   image("php:1", phpConfig, "WORKDIR /app", entry, run),
		"php:own": image("php:own", ":8080 {\n\troot public/\n}\n", "WORKDIR /app", entry, run),
	}
	d, err := Local()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	item := func(kind, tag, folder string) site.Site {
		s := folderSite(kind, folder)
		s.Candidate.Image, s.Candidate.ImageID = tag, ids[tag]
		return s
	}
	for _, tc := range []struct {
		kind, tag, folder, want string
		refused                 error
	}{
		{"go", "new:1", "web", "/app/web", nil},
		{"docker", "new:1", ".", "/app", nil},
		{"docker", "new:1", "group", "/app/group", nil},
		{"docker", "new:1", "missing", "", site.FolderMissing},
		{"docker", "new:1", "WEB", "", site.FolderMissing},
		{"docker", "new:1", "file", "", site.FolderMissing},
		{"docker", "new:1", "in", "", site.FolderLink},
		{"docker", "new:1", "out", "", site.FolderLink},
		{"docker", "new:1", "out/frankenphp", "", site.FolderLink},
		{"docker", "new:1", "closed", "", site.FolderUnreadable},
		{"go", "old:1", "app", "", site.FolderUnsupported},
		{"docker", "link:1", ".", "", site.FolderUnsupported},
		{"php", "php:1", "web", "/app/web", nil},
		{"php", "php:own", "web", "", site.FolderUnsupported},
	} {
		got, err := d.CheckFolder(t.Context(), item(tc.kind, tc.tag, tc.folder))
		if got != tc.want || tc.refused == nil && err != nil || !errors.Is(err, tc.refused) {
			t.Errorf("%s %s %s: %q %v", tc.kind, tc.tag, tc.folder, got, err)
		}
		if left := docker(nil, "ps", "-aq"); left != "" {
			t.Fatal("left a container behind", left)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = d.CheckFolder(cancelled, item("go", "new:1", "web")); err == nil {
		t.Error("ignored cancellation")
	}
	// A kill leaves the stopped container for the next check or a sweep.
	docker(nil, "create", "--name", "keelstead-check-site", "--label", "dev.keelstead.server=host", "--label", "dev.keelstead.site=site", "--label", "dev.keelstead.role=folder-check", "new:1")
	docker(nil, "create", "--name", "unrelated", "new:1")
	if err = d.SweepFolderChecks(t.Context(), "host", func(string) bool { return false }); err != nil {
		t.Error(err)
	}
	if left := docker(nil, "ps", "-a", "--format", "{{.Names}}"); left != "unrelated" {
		t.Error("sweep left", left)
	}
	docker(nil, "rm", "unrelated")
	for _, tc := range []struct{ kind, tag, folder, want string }{
		{"go", "old:1", "", "/|"},
		{"go", "new:1", "", "/app|"},
		{"go", "new:1", "web", "/app/web|web"},
		{"php", "php:1", "web", "/app|"},
	} {
		s := item(tc.kind, tc.tag, tc.folder)
		s.Candidate.ID = "job"
		// Local images have no repository digest, so start the same options
		// without the approval step of Command.
		dir, err := d.folderPath(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		opts := commandOptions(s, site.Environment{}, []string{"/service"})
		applyCommandFolder(s, &opts, dir)
		r, err := d.api.ContainerCreate(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.verifyCommandFolder(t.Context(), r.ID, opts.Config.WorkingDir); err != nil {
			t.Error(err)
		}
		if out := docker(nil, "start", "-a", r.ID); out != tc.want {
			t.Errorf("%s %s %q: %q", tc.kind, tc.tag, tc.folder, out)
		}
		docker(nil, "rm", r.ID)
	}
	if left := docker(nil, "ps", "-aq"); left != "" {
		t.Fatal("left a container behind", left)
	}
}
