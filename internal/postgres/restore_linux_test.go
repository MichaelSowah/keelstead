// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/site"
)

// Run in a disposable, socket-only PostgreSQL 16 container. Use a real
// lock wait during a single-transaction restore, not a corrupt input.
func TestRestoreDeadline(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_BACKUP_LAB") != "1" {
		t.Skip("requires disposable PostgreSQL lab")
	}
	interfaces, e := net.Interfaces()
	if e != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || os.Geteuid() != 0 {
		t.Fatal("requires isolated container")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	query := func(db, stmt string) string {
		t.Helper()
		out, err := sql(ctx, db, "postgres", "", stmt)
		must(err)
		return out
	}
	live := site.Database{ID: uuid.NewString(), Name: "app", State: "complete"}
	target := site.Database{ID: uuid.NewString(), Name: "app", State: "complete"}
	dest, role := target.Physical(), target.Role(true)
	query("postgres", "CREATE DATABASE "+live.Physical())
	defer query("postgres", "DROP DATABASE "+live.Physical()+" WITH (FORCE)")
	query(live.Physical(), "CREATE TABLE public.a_first(i int); INSERT INTO public.a_first VALUES (42); CREATE TABLE public.z_last(j int);")
	dump, e := os.CreateTemp(t.TempDir(), "test.dump")
	must(e)
	defer dump.Close()
	must(Dump(ctx, live, dump))
	e = CheckRestore(ctx, target, dump.Name(), database.Copy{})
	must(e)
	query("postgres", "CREATE ROLE "+role+" LOGIN")
	defer query("postgres", "DROP ROLE "+role)
	query("postgres", "CREATE DATABASE "+dest+" OWNER "+role)
	defer query("postgres", "DROP DATABASE "+dest+" WITH (FORCE)")
	query(dest, "CREATE TABLE public.original(i int);INSERT INTO public.original VALUES(7)")
	// The uncommitted name collision blocks the second CREATE TABLE.
	lock := exec.CommandContext(ctx, "/usr/sbin/runuser", "-u", "postgres", "--", "psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-d", dest)
	in, e := lock.StdinPipe()
	must(e)
	out, e := lock.StdoutPipe()
	must(e)
	must(lock.Start())
	defer in.Close()
	_, e = fmt.Fprintln(in, "BEGIN; CREATE TABLE z_last(j int); SELECT 'locked';")
	must(e)
	line, e := bufio.NewReader(out).ReadString('\n')
	must(e)
	if line != "locked\n" {
		t.Fatal(line)
	}
	short, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- restoreDump(short, target, dump.Name(), "lab", "") }()
	sessions := "SELECT count(*) FROM pg_stat_activity WHERE datname='" + dest + "' AND usename='" + role + "'"
	for query("postgres", sessions+" AND wait_event_type='Lock' AND query LIKE '%z_last%'") != "1" {
		if short.Err() != nil {
			t.Fatal("restore did not reach the second table", <-done)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Track the actual wrapper and pg_restore, including reparented children.
	var processes []string
	paths, e := filepath.Glob("/proc/[0-9]*/cmdline")
	must(e)
	for _, p := range paths {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), dest) && strings.Contains(string(b), "pg_restore") {
			processes = append(processes, filepath.Dir(p))
		}
	}
	if len(processes) < 2 {
		t.Fatal("missing restore process tree", processes)
	}
	e = <-done
	if !errors.Is(e, context.DeadlineExceeded) || !strings.Contains(e.Error(), "restore timed out (limit ") {
		t.Fatal(e)
	}
	t.Log(e)
	for _, p := range processes {
		for deadline := time.Now().Add(time.Second); ; {
			if _, e = os.Stat(p); os.IsNotExist(e) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("restore helper survived", p)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// Release the blocker so even a PostgreSQL backend waiting on the
	// lock can observe its client disconnect and roll back.
	must(in.Close())
	must(lock.Wait())
	for deadline := time.Now().Add(2 * time.Second); query("postgres", sessions) != "0"; {
		if time.Now().After(deadline) {
			t.Fatal("restore connection survived")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if query(dest, "SELECT i FROM public.original") != "7" || query(dest, "SELECT to_regclass('public.a_first') IS NULL AND to_regclass('public.z_last') IS NULL") != "t" || query(live.Physical(), "SELECT i FROM public.a_first") != "42" {
		t.Fatal("restore changed original data or left partial tables")
	}
	must(restoreDump(ctx, target, dump.Name(), "lab", ""))
	if query(dest, "SELECT i FROM public.a_first") != "42" {
		t.Fatal("valid dump failed on retry")
	}
	bad := filepath.Join(t.TempDir(), "bad.dump")
	must(os.WriteFile(bad, []byte("not a dump"), 0600))
	if e = restoreDump(ctx, target, bad, "", ""); e == nil || !strings.Contains(e.Error(), "unreadable") || errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}
