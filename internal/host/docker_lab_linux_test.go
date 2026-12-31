// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// dockerLab runs sites from files with the real Docker of a disposable guest.
type dockerLab struct{ *deployLab }

func dockerFor(t *testing.T) func(args ...string) string {
	return func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
}

func newDockerLab(t *testing.T, from *sourceLab, loaded loadedDocker) *dockerLab {
	x := &dockerLab{&deployLab{sourceLab: from}}
	x.tools = siteTools{}
	x.connectFiles(t, &x.SiteManager)
	x.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		if err != nil {
			return nil, err
		}
		return loadedDocker{d, loaded.images}, nil
	}
	return x
}

// ready checks these files, which must be fine.
func (x *dockerLab) ready(t *testing.T, id string, data []byte, in management.CheckInput) management.FileCheck {
	t.Helper()
	in.Source, in.Upload = "files", x.upload(t, data)
	c := x.checked(t, id, in)
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return c
}

// begin puts the first version of a new site online.
func (x *dockerLab) begin(t *testing.T, s site.Spec, repository string, memory int64, c func(id string) management.FileCheck, before func()) {
	t.Helper()
	x.domain = s.Domain
	_, err := x.Create(s)
	must(t, err)
	must(t, x.Authorize(s.Domain, repository))
	must(t, x.SetMemory(s.Domain, memory)) // As the form does.
	before()
	v, err := x.LaunchPrepared(t.Context(), s.Domain, c(x.now().ID).ID, nil, 0)
	must(t, err)
	must(t, x.Activate(t.Context(), s.Domain, v.ID, "local", 0))
}

func (x *dockerLab) get(t *testing.T, address string) (int, string, error) {
	r, err := http.NewRequestWithContext(t.Context(), "GET", fmt.Sprintf("http://127.0.0.1:%d%s", x.now().Active.Port, address), nil)
	must(t, err)
	r.Host = x.domain
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return res.StatusCode, string(data), err
}

func within(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	begin := time.Now()
	for !done() {
		if time.Since(begin) > limit {
			t.Fatal(what, "not after", limit)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("%s after %v", what, time.Since(begin).Round(100*time.Millisecond))
}

// zipOf packs a folder of this machine and more files.
func zipOf(t *testing.T, dir string, more map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	if dir != "" {
		must(t, w.AddFS(os.DirFS(dir)))
	}
	for name, text := range more {
		f, err := w.Create(name)
		must(t, err)
		_, err = io.WriteString(f, text)
		must(t, err)
	}
	must(t, w.Close())
	return b.Bytes()
}
