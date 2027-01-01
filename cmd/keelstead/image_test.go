// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type testImage struct {
	did   string
	state host.ImageState
	err   error
}

func (m *testImage) ImageSettings(_ context.Context, domain string, c host.ImageChoice) (host.ImageState, error) {
	overlap := "same"
	if c.Overlap != nil {
		overlap = fmt.Sprint(*c.Overlap)
	}
	m.did = fmt.Sprintf("%s %q %v %s", domain, c.Folders, c.Folders == nil, overlap)
	return m.state, m.err
}

func (m *testImage) ChangeStart(_ context.Context, domain, line string, revision int64) error {
	m.did = fmt.Sprintf("%s start %q %d", domain, line, revision)
	return m.err
}

func TestSiteImageCommand(t *testing.T) {
	m := &testImage{state: host.ImageState{ImageModel: management.ImageModel{StopsFirst: true}, Folders: []string{"/data", "/etc/app"}}}
	call := func(args ...string) (int, string) {
		var out bytes.Buffer
		return siteImageCommand(args, &out, &out, m), out.String()
	}
	for _, c := range []struct {
		args      []string
		did, says string
	}{
		{nil, `a.test [] true same`, "Kept folders: /data, /etc/app\nStart command: the one of the image\nA new version starts after"},
		{[]string{"--keep=/data", "--keep=/etc/app"}, `a.test ["/data" "/etc/app"] false same`, "Saved for the next version"},
		{[]string{"--no-folders"}, `a.test [] false same`, "Saved for the next version"},
		{[]string{"--overlap=yes"}, `a.test [] true true`, "Saved for the next version"},
		{[]string{"--start=node server.js", "--expected-revision=3"}, `a.test start "node server.js" 3`, "saved and online"},
		{[]string{"--default-start"}, `a.test start "" 0`, "saved and online"},
	} {
		if code, out := call(append([]string{"a.test"}, c.args...)...); code != 0 || m.did != c.did || !strings.Contains(out, c.says) {
			t.Error(c.args, code, m.did, out)
		}
	}
	for _, args := range [][]string{{}, {"bad"}, {"a.test", "extra"}, {"a.test", "--keep=/a", "--no-folders"}, {"a.test", "--start="}, {"a.test", "--start=x", "--default-start"},
		{"a.test", "--start=x", "--keep=/a"}, {"a.test", "--overlap=maybe"}, {"a.test", "--expected-revision=2"}} {
		if code, out := call(args...); code != 2 {
			t.Error(args, code, out)
		}
	}
	m.err = errors.New("no")
	if code, _ := call("a.test"); code != 1 {
		t.Error(code)
	}
}

func TestDockerVersionsInTerminal(t *testing.T) {
	c := site.Candidate{Image: "ghcr.io/a/b@sha256:1", Tree: site.Tree{Folders: site.EncodeFolders([]site.Folder{{Path: "/data", Kept: true}}), Start: site.EncodeStart([]string{"node", "x.js"})}}
	var out bytes.Buffer
	showCandidate(&out, c)
	if !strings.Contains(out.String(), "Kept folders: /data\nStart command: node x.js\n") {
		t.Fatal(out.String())
	}
	s := site.Site{Spec: site.Spec{Type: "docker"}, OwnImage: site.OwnImage{Managed: true}}
	if !strings.Contains(retained(s), "kept folders") {
		t.Fatal(retained(s))
	}
	m := &testSites{}
	image := "ghcr.io/a/b@sha256:" + strings.Repeat("a", 64)
	out.Reset()
	if code := siteCommand([]string{"deploy", "a.test", "--image=" + image, "--online", "--expected-revision=2"}, &out, &out, m); code != 0 || m.online != "a.test "+image+" false 2" || !strings.Contains(out.String(), "at revision 3") {
		t.Fatal(code, m.online, out.String())
	}
	for _, more := range []string{"--private", "--dry-run", "--expected-revision=0"} {
		if code := siteCommand([]string{"deploy", "a.test", "--image=" + image, "--online", "--expected-revision=2", more}, &out, &out, m); code != 2 {
			t.Error(more, code)
		}
	}
}
