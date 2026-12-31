// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/site"
)

func TestNodeRecordV1(t *testing.T) {
	const repo = "registry.example.org/team/app"
	const server = "11111111-1111-4111-8111-111111111111"
	s := site.Site{
		ID: "22222222-2222-4222-8222-222222222222", ServerID: server, Repository: repo,
		Spec:     site.Spec{Domain: "node.example.org", Type: "node", Port: 8080, Health: "/health"},
		Revision: 1, Config: 2, Mode: "public",
		Active: site.Candidate{
			ID: "33333333-3333-4333-8333-333333333333", ReleaseID: "44444444-4444-4444-8444-444444444444",
			Image: repo + "@sha256:" + strings.Repeat("a", 64), ImageID: "sha256:" + strings.Repeat("b", 64),
			Config: 2, Runtime: "Node.js v26.1.0", ContainerID: "container-1", Port: 20001,
		},
	}
	env := Environment{Site: s, Revisions: []Revision{{Number: 1, Mode: s.Mode, Release: s.Active}}}
	got, err := env.nodeRecord()
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/node-v1/node.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, golden) {
		t.Fatalf("format 1 node.json changed: %s", got)
	}

	// Verify the committed bytes through the same archive path as restore.
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	m := Manifest{ID: "55555555-5555-4555-8555-555555555555", ServerID: server, Scope: s.ID,
		Schema: 26, KeyVersion: 1, Started: time.Now(), Environments: []Environment{env}}
	var buf bytes.Buffer
	err = Encrypt(t.Context(), &buf, key.Recipient(), &m, func(w *Writer) error {
		prefix := "sites/" + s.ID + "/"
		if err := w.Bytes(prefix+"records.json", []byte("{}")); err != nil {
			return err
		}
		return w.Bytes(prefix+"node.json", golden)
	})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := age.Decrypt(&buf, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(plain, m.ID); err != nil {
		t.Fatal(err)
	}
}

// A saved folder needs a new record. Releases without one keep version 1.
func TestNodeRecordFolder(t *testing.T) {
	const repo = "registry.example.org/team/app"
	s := site.Site{ID: "22222222-2222-4222-8222-222222222222", Repository: repo,
		Spec: site.Spec{Domain: "node.example.org", Type: "node", Port: 8080, Health: "/"}, Mode: "local"}
	release := func(n int64, folder string) Revision {
		return Revision{Number: n, Mode: "local", Release: site.Candidate{
			ID: "33333333-3333-4333-8333-333333333333", ReleaseID: "44444444-4444-4444-8444-444444444444",
			Image: repo + "@sha256:" + strings.Repeat("a", 64), ImageID: "sha256:" + strings.Repeat("b", 64),
			Runtime: "Node.js v26.1.0", ContainerID: "container-1", Port: 20001, Folder: folder}}
	}
	record := func(folders ...string) string {
		t.Helper()
		env := Environment{Site: s}
		for i, folder := range folders {
			env.Revisions = append(env.Revisions, release(int64(i+1), folder))
		}
		env.Site.Revision, env.Site.Active = int64(len(folders)), env.Revisions[len(folders)-1].Release
		raw, err := env.nodeRecord()
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if v := record("", ""); strings.Contains(v, "Version") || strings.Contains(v, "Folder") {
		t.Fatal(v)
	}
	first := record("web", "")
	if !strings.HasPrefix(first, `{"Version":2,`) || strings.Count(first, `"Folder":"web"`) != 1 || strings.Count(first, `"Folder":""`) != 1 {
		t.Fatal(first)
	}
	if record("web", "") != first || record("api", "") == first || record("", "web") == first {
		t.Fatal("the record does not bind the folder")
	}
}

// Port, health path and limits need the third record. A site without them
// keeps the first or second one, byte for byte.
func TestNodeRecordServing(t *testing.T) {
	const repo = "registry.example.org/team/app"
	s := site.Site{ID: "22222222-2222-4222-8222-222222222222", Repository: repo,
		Spec: site.Spec{Domain: "node.example.org", Type: "node", Port: 8080, Health: "/"}, Mode: "local"}
	type version struct {
		folder  string
		serving site.Serving
	}
	record := func(site site.Site, versions ...version) (string, error) {
		env := Environment{Site: site}
		for i, v := range versions {
			env.Revisions = append(env.Revisions, Revision{Number: int64(i + 1), Mode: "local", Release: s.Active})
			c := &env.Revisions[i].Release
			c.ID, c.ReleaseID = "33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444"
			c.Image, c.ImageID = repo+"@sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
			c.Runtime, c.ContainerID, c.Port = "Node.js v26.1.0", "container-1", 20001
			c.Folder, c.Serving = v.folder, v.serving
		}
		env.Site.Revision, env.Site.Active = int64(len(versions)), env.Revisions[len(versions)-1].Release
		raw, err := env.nodeRecord()
		return string(raw), err
	}
	want := func(site site.Site, prefix string, versions ...version) string {
		t.Helper()
		raw, err := record(site, versions...)
		if err != nil || !strings.HasPrefix(raw, prefix) {
			t.Fatal(raw, err)
		}
		return raw
	}
	now := site.Serving{Port: 8080, Health: "/", MemoryMiB: 512, GraceSeconds: 30}
	before := site.Serving{Port: 3000, Health: "/up"}
	if v := want(s, `{"ID":`, version{}); strings.Contains(v, "Serving") || strings.Contains(v, "Version") {
		t.Fatal(v)
	}
	if v := want(s, `{"Version":2,`, version{folder: "web"}); strings.Contains(v, "Serving") || strings.Contains(v, "Grace") {
		t.Fatal(v)
	}
	first := want(s, `{"Version":3,`, version{"web", before}, version{"", now})
	for _, part := range []string{`"Folder":"web","Serving":{"Port":3000,"Health":"/up","MemoryMiB":0,"GraceSeconds":0}`, `"Folder":"","Serving":{"Port":8080,"Health":"/","MemoryMiB":512,"GraceSeconds":30}`} {
		if strings.Count(first, part) != 1 {
			t.Fatal(first)
		}
	}
	graceful := s
	graceful.GraceSeconds = 20
	other := before
	other.Port = 3001
	for name, v := range map[string]string{
		"grace period of the site": want(graceful, `{"Version":3,`, version{"web", before}, version{"", now}),
		"earlier port":             want(s, `{"Version":3,`, version{"web", other}, version{"", now}),
		"no earlier values":        want(s, `{"Version":3,`, version{"web", site.Serving{}}, version{"", now}),
	} {
		if v == first {
			t.Error("the record does not bind the", name)
		}
	}
	want(graceful, `{"Version":3,`, version{})
	if _, err := record(s, version{"", now}, version{"", before}); err == nil {
		t.Error("the active release is not where the site is")
	}
	if _, err := record(s, version{"", site.Serving{Port: 3000, Health: "up"}}, version{"", now}); err == nil {
		t.Error("accepted a bad path")
	}
}

// Before schema 38 no server had a Python site, so a backup that says so is not
// what it seems to be.
func TestPythonSchema(t *testing.T) {
	const repo, server = "registry.example.org/team/app", "11111111-1111-4111-8111-111111111111"
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	for schema, want := range map[int]error{37: site.PythonUpgrade, 38: nil} {
		s := site.Site{ID: "22222222-2222-4222-8222-222222222222", ServerID: server, Repository: repo,
			Spec: site.Spec{Domain: "python.example.org", Type: "python", Port: 8000, Health: "/"}, Revision: 1, Config: 1, Mode: "public",
			Active: site.Candidate{ID: "33333333-3333-4333-8333-333333333333", ReleaseID: "44444444-4444-4444-8444-444444444444", Image: repo + "@sha256:" + strings.Repeat("a", 64),
				ImageID: "sha256:" + strings.Repeat("b", 64), Config: 1, Runtime: "Python 3.14.11", ContainerID: "container-1", Port: 20001}}
		m := Manifest{ID: "55555555-5555-4555-8555-555555555555", ServerID: server, Scope: s.ID, Schema: schema, KeyVersion: 1, Started: time.Now(),
			Environments: []Environment{{Site: s, Revisions: []Revision{{Number: 1, Mode: s.Mode, Release: s.Active}}}}}
		var buf bytes.Buffer
		if err = Encrypt(t.Context(), &buf, key.Recipient(), &m, func(w *Writer) error { return w.Bytes("sites/"+s.ID+"/records.json", []byte("{}")) }); err != nil {
			t.Fatal(err)
		}
		plain, err := age.Decrypt(&buf, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = Verify(plain, m.ID); !errors.Is(err, want) {
			t.Errorf("schema %d: %v", schema, err)
		}
	}
}
