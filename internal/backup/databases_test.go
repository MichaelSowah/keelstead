// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/site"
)

func TestSeveralDatabaseArchive(t *testing.T) {
	const server = "11111111-1111-4111-8111-111111111111"
	main := site.Database{ID: "66666666-6666-4666-8666-666666666666", Name: "app", State: "complete"}
	more := site.Database{ID: "77777777-7777-4777-8777-777777777777", Name: "analytics", Real: "analytics", Owner: "boss", App: "analytics_app", State: "complete"}
	s := site.Site{ID: "22222222-2222-4222-8222-222222222222", ServerID: server, Mode: "local", Database: main,
		Spec: site.Spec{Domain: "shop.example.org", Type: "docker", Port: 8080, Health: "/"}}
	describe := func(d site.Database) DatabaseCopy {
		engine, version := site.PostgreSQL, "16.10"
		if d.MySQL() {
			engine, version = site.MySQL, "8.0.46"
		}
		return DatabaseCopy{ID: d.ID, Name: d.Name, Engine: engine, Version: version, Database: d.Physical(), Owner: d.Role(true), App: d.Role(false), Snapshot: time.Now()}
	}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	const id = "55555555-5555-4555-8555-555555555555"
	const second = "databases/77777777-7777-4777-8777-777777777777.dump"
	archive := func(s site.Site, copies []DatabaseCopy, files ...string) []byte {
		t.Helper()
		env := Environment{Site: s, PostgreSQLMajor: 16, Database: main.Physical(), AppRole: main.Role(false), MigrationRole: main.Role(true), Databases: copies}
		if s.Database.MySQL() {
			env = Environment{Site: s, Databases: copies}
		}
		m := Manifest{ID: id, ServerID: server, Scope: s.ID, Schema: 30, KeyVersion: 1, Started: time.Now(), Environments: []Environment{env}}
		var buf bytes.Buffer
		err := Encrypt(t.Context(), &buf, key.Recipient(), &m, func(w *Writer) error {
			for _, name := range append([]string{"records.json"}, files...) {
				if err := w.Bytes("sites/"+s.ID+"/"+name, []byte("{}")); err != nil {
					return err
				}
			}
			return nil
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
	both := s
	both.Further = []site.Database{more}
	list := []DatabaseCopy{describe(main), describe(more)}
	other := describe(more)
	other.App = "someone"
	unknown := describe(more)
	unknown.Version = ""
	// A first database on MySQL has the file of a further one.
	onMySQL, mixed := s, both
	onMySQL.Database = more
	onMySQL.Database.Engine = site.MySQL
	mixed.Further = []site.Database{onMySQL.Database}
	wrong := describe(onMySQL.Database)
	wrong.Engine = site.PostgreSQL
	for name, c := range map[string]struct {
		data []byte
		good bool
	}{
		"older archive":        {archive(s, nil, "postgres.dump"), true},
		"one database":         {archive(s, list[:1], "postgres.dump"), true},
		"two databases":        {archive(both, list, "postgres.dump", second), true},
		"two on MySQL":         {archive(onMySQL, []DatabaseCopy{describe(onMySQL.Database)}, second), true},
		"two kinds":            {archive(mixed, []DatabaseCopy{list[0], describe(onMySQL.Database)}, "postgres.dump", second), true},
		"MySQL without a list": {archive(onMySQL, nil, second), false},
		"MySQL, old file name": {archive(onMySQL, []DatabaseCopy{describe(onMySQL.Database)}, "postgres.dump"), false},
		"MySQL without a file": {archive(onMySQL, []DatabaseCopy{describe(onMySQL.Database)}), false},
		"wrong server":         {archive(onMySQL, []DatabaseCopy{wrong}, second), false},
		"no list":              {archive(both, nil, "postgres.dump", second), false},
		"short list":           {archive(both, list[:1], "postgres.dump", second), false},
		"other login":          {archive(both, []DatabaseCopy{list[0], other}, "postgres.dump", second), false},
		"no version":           {archive(both, []DatabaseCopy{list[0], unknown}, "postgres.dump", second), false},
		"missing file":         {archive(both, list, "postgres.dump"), false},
		"missing main file":    {archive(both, list, second), false},
		"file without a place": {archive(s, list[:1], "postgres.dump", second), false},
	} {
		if _, err := Verify(bytes.NewReader(c.data), id); (err == nil) != c.good {
			t.Error(name, err)
		}
		if !c.good {
			continue
		}
		dir := t.TempDir()
		if _, _, err := UnpackSite(t.Context(), bytes.NewReader(c.data), id, dir); err != nil {
			t.Error(name, err)
		}
		if _, err := os.Stat(dir + "/sites/" + s.ID + "/" + second); (err == nil) != strings.HasPrefix(name, "two") {
			t.Error(name, err)
		}
	}
	for _, stray := range []string{"databases/notes.txt", "databases/deep/77777777-7777-4777-8777-777777777777.dump"} {
		if _, _, err := UnpackSite(t.Context(), bytes.NewReader(archive(both, list, "postgres.dump", second, stray)), id, t.TempDir()); err == nil {
			t.Error("unpacked", stray)
		}
	}
}
