// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

func (l usersLab) export(d site.Database) string {
	l.Helper()
	f, e := os.Create(filepath.Join(l.TempDir(), "export"))
	l.must(e)
	defer f.Close()
	l.must(Export(l.ctx, d, f, f))
	z, e := gzip.NewReader(f)
	l.must(e)
	b, e := io.ReadAll(z)
	l.must(e)
	return string(b)
}

// Whoever has the file can import it: it names no login of this server.
func TestExport(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	maker := l.add(d, "maker", site.UserMigration, "migration-password")
	l.allowed(d, maker.Name, "migration-password", `CREATE TABLE notes(id serial PRIMARY KEY, body text, total int GENERATED ALWAYS AS (2) STORED);
INSERT INTO notes(body) VALUES (E'line one\nOWNER TO shop_owner;\\. ; 😀'),(NULL);
CREATE VIEW seen AS SELECT id FROM notes;
CREATE FUNCTION twice(a int) RETURNS int LANGUAGE sql AS 'SELECT a*2';
GRANT SELECT ON notes TO shop_app`, "")
	text := l.export(d)
	for _, want := range []string{"CREATE TABLE public.notes", "CREATE VIEW public.seen", "CREATE FUNCTION public.twice", "OWNER TO shop_owner;", "pg_catalog.setval("} {
		if !strings.Contains(text, want) {
			t.Error("missing: ", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "GRANT") || strings.HasPrefix(line, "REVOKE") || strings.HasPrefix(line, "ALTER ") && strings.Contains(line, "OWNER TO") ||
			strings.HasPrefix(line, "SET SESSION AUTHORIZATION") || strings.HasPrefix(line, "CREATE DATABASE") || strings.HasPrefix(line, `\connect`) {
			t.Error("names a login or the database: ", line)
		}
	}
	l.healthy(d)
	l.quiet()
}

func (l usersLab) quiet() {
	l.Helper()
	if n, e := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_stat_activity WHERE application_name LIKE 'keelstead-dump-%'"); e != nil || n != "0" {
		l.Error("the copy still waits in the server:", n, e)
	}
}

func TestExportStops(t *testing.T) {
	l := labUsers(t)
	d := l.database(named("shop"))
	f, e := os.Create(filepath.Join(t.TempDir(), "export"))
	l.must(e)
	defer f.Close()
	if e = Export(l.ctx, d, f, full{}); !errors.Is(e, errFull) {
		t.Error("lost the reason", e)
	}
	// A table that is being changed keeps the copy waiting until it is stopped.
	const pause = "BEGIN; LOCK public.facts; SELECT pg_sleep(20)"
	go sql(l.ctx, d.Physical(), "postgres", "", pause)
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out, e := sql(l.ctx, "postgres", "postgres", "", "SELECT count(*) FROM pg_stat_activity WHERE wait_event='PgSleep'")
		l.must(e)
		if out == "1" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the table is not locked")
		}
	}
	ctx, cancel := context.WithTimeout(l.ctx, time.Second)
	defer cancel()
	if e = Export(ctx, d, f, f); !errors.Is(e, context.DeadlineExceeded) || errors.Is(e, database.ErrDumpCleanup) {
		t.Error(e)
	}
	l.quiet()
}

var errFull = errors.New("full")

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errFull }

func TestReadExport(t *testing.T) {
	whole := "--\n-- PostgreSQL database dump\n--\n\n\\restrict abc\n\n" + strings.Repeat("INSERT;\n", 100000) + "--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict abc\n\n"
	pack := func(s string) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		io.WriteString(z, s)
		z.Close()
		return b.Bytes()
	}
	if e := readExport(t.Context(), bytes.NewReader(pack(whole))); e != nil {
		t.Error(e)
	}
	if e := readExport(t.Context(), bytes.NewReader(pack(strings.ReplaceAll(strings.ReplaceAll(whole, "\\restrict abc\n\n", ""), "\\unrestrict abc\n\n", "")))); e != nil {
		t.Error("an older pg_dump:", e)
	}
	good := pack(whole)
	for name, b := range map[string][]byte{
		"empty": nil, "not gzip": []byte(whole), "cut": good[:len(good)-20], "cut text": pack(whole[:len(whole)-60]), "other file": pack("SELECT 1;\n-- PostgreSQL database dump complete\n"),
		"more behind the end": pack(whole + strings.Repeat("INSERT;\n", 100)),
	} {
		if readExport(t.Context(), bytes.NewReader(b)) == nil {
			t.Error("accepted: ", name)
		}
	}
}
