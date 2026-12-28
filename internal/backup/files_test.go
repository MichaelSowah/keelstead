// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

func madeTree(t *testing.T, root, text string) string {
	t.Helper()
	d, err := tree.Begin(root)
	if err == nil {
		err = d.File("public/index.php", false, int64(len(text)), strings.NewReader(text))
	}
	if err != nil {
		t.Fatal(err)
	}
	name, err := d.Publish(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestFilesInArchive(t *testing.T) {
	const server, id = "11111111-1111-4111-8111-111111111111", "55555555-5555-4555-8555-555555555555"
	store := filepath.Join(t.TempDir(), "files")
	one, two := madeTree(t, store, "one"), madeTree(t, store, "two")
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	item := func(n, files string) Environment {
		s := site.Site{ID: strings.ReplaceAll("n2222222-2222-4222-8222-222222222222", "n", n), ServerID: server, Mode: "local", Revision: 1, Spec: site.Spec{Domain: "shop" + n + ".example.org", Type: "php", Port: 8080, Health: "/"}}
		s.Active = site.Candidate{Folder: "public", Tree: site.Tree{Files: files, Origin: "zip"}}
		return Environment{Site: s, Files: files, Revisions: []Revision{{1, "local", s.Active}}}
	}
	archive := func(scope string, fill func(*Writer) error, list ...Environment) []byte {
		t.Helper()
		m := Manifest{ID: id, ServerID: server, Scope: scope, Schema: 26, KeyVersion: 1, Started: time.Now(), Environments: list}
		var buf bytes.Buffer
		err := Encrypt(t.Context(), &buf, key.Recipient(), &m, func(w *Writer) error {
			if scope == "host" {
				for _, name := range []string{"host/inventory.db", "host/keelstead.yaml"} {
					if err := w.Bytes(name, []byte("x")); err != nil {
						return err
					}
				}
			}
			for _, e := range list {
				if err := w.Bytes("sites/"+e.Site.ID+"/records.json", []byte("{}")); err != nil {
					return err
				}
			}
			return fill(w)
		})
		if err != nil {
			t.Fatal(err)
		}
		r, err := age.Decrypt(&buf, key)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return plain
	}
	files := func(names ...string) func(*Writer) error {
		return func(w *Writer) error {
			for _, name := range names {
				if err := w.Files(store, name); err != nil {
					return err
				}
			}
			return nil
		}
	}
	raw := func(name, text string) func(*Writer) error {
		return func(w *Writer) error { return w.Bytes(name, []byte(text)) }
	}
	var stream bytes.Buffer
	if err = tree.Save(t.Context(), store, one, &stream); err != nil {
		t.Fatal(err)
	}
	a, b, c := item("2", one), item("3", one), item("4", two)
	image := item("5", "")
	image.Site.Active.Tree = site.Tree{}
	hidden, claimed := item("6", one), image
	hidden.Files, claimed.Files = "", one
	for name, x := range map[string]struct {
		data []byte
		good bool
		has  []string
	}{
		"one site":            {archive(a.Site.ID, files(one), a), true, []string{one}},
		"a server":            {archive("host", files(one, two), a, c, image), true, []string{one, two}},
		"same files, once":    {archive("host", files(one, one), a, b), true, []string{one}},
		"no files":            {archive(image.Site.ID, files(), image), true, nil},
		"missing":             {archive(a.Site.ID, files(), a), false, nil},
		"missing the second":  {archive("host", files(one), a, c), false, nil},
		"files of nobody":     {archive("host", files(one, two), a), false, nil},
		"an image with files": {archive(image.Site.ID, files(one), claimed), false, nil},
		"not said":            {archive(hidden.Site.ID, files(), hidden), false, nil},
		"not said, but there": {archive(hidden.Site.ID, files(one), hidden), false, nil},
		"other content":       {archive(a.Site.ID, raw("files/"+one, strings.Replace(stream.String(), "one", "two", 1)), a), false, nil},
		"more content":        {archive(a.Site.ID, raw("files/"+one, stream.String()+"x"), a), false, nil},
		"less content":        {archive(a.Site.ID, raw("files/"+one, stream.String()[:stream.Len()-1]), a), false, nil},
		"other name":          {archive("host", raw("files/"+two, stream.String()), c), false, nil},
		"a folder": {archive(a.Site.ID, func(w *Writer) error {
			return w.add(Entry{Name: "files/" + one, Directory: true, Mode: 0700}, nil)
		}, a), false, nil},
		"no name":      {archive("host", raw("files/x", stream.String()), image), false, nil},
		"below a name": {archive("host", raw("files/"+one+"/x", stream.String()), image), false, nil},
	} {
		m, err := Verify(bytes.NewReader(x.data), id)
		if (err == nil) != x.good {
			t.Error(name, err)
		}
		if err != nil {
			continue
		}
		dir := t.TempDir()
		unpack := Unpack
		if m.Scope != "host" {
			unpack = UnpackSite
		}
		if _, _, err = unpack(t.Context(), bytes.NewReader(x.data), id, dir); err != nil {
			t.Error(name, err)
		}
		got, _ := os.ReadDir(filepath.Join(dir, "files"))
		if len(got) != len(x.has) {
			t.Error(name, got)
		}
		for _, digest := range x.has {
			f, err := os.Open(filepath.Join(dir, "files", digest))
			if err != nil {
				t.Error(name, err)
				continue
			}
			if err = tree.Load(t.Context(), filepath.Join(t.TempDir(), "files"), f, digest); err != nil {
				t.Error(name, err)
			}
			f.Close()
		}
	}

	// A damaged tree never becomes a backup.
	if err = os.Remove(filepath.Join(store, one, "app/public/index.php")); err != nil {
		t.Fatal(err)
	}
	m := Manifest{ID: id, ServerID: server, Scope: a.Site.ID, Schema: 26, KeyVersion: 1, Started: time.Now(), Environments: []Environment{a}}
	if err = Encrypt(t.Context(), io.Discard, key.Recipient(), &m, files(one)); err == nil {
		t.Fatal("saved damaged files")
	}
}
