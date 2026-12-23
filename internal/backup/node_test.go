// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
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
