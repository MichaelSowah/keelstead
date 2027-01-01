// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
)

func TestQueueExportOffline(t *testing.T) {
	ctx := t.Context()
	const child = "KS_TEST_QUEUE_EXPORT"
	if root := os.Getenv(child); root != "" {
		if !strings.Contains(root, t.Name()) {
			t.Fatal("expected test fixture")
		}
		m := SiteManager{host: layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, supported: func() error { return nil }}
		must(t, m.ExportQueue(ctx, root+"/returned"))
		return
	}
	x, _ := purgeLab(t)
	m := x.manager
	root := filepath.Dir(m.host.data)
	must(t, os.Chmod(root, 0700))
	must(t, os.MkdirAll(m.host.run, 0700))
	out := root + "/returned"
	path := m.host.data + "/queue.db"
	if m.ExportQueue(ctx, out) == nil {
		t.Fatal("exported before pause")
	}
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	active := m
	active.host.run = filepath.Dir(a.path)
	if e := active.ExportQueue(ctx, out); e == nil || !strings.Contains(e.Error(), "stop the agent") {
		t.Fatal(e)
	}
	stop()
	// Since v0.8.1 the queue has accounts, and no release with queue 5 knows them.
	if e := m.ExportQueue(ctx, out); e == nil || !strings.Contains(e.Error(), "accounts of a team") {
		t.Fatal(e)
	}
	// Before its first start the queue is still the one of an earlier release.
	old, e := os.ReadFile("../agent/testdata/queue-6.sql")
	must(t, e)
	must(t, os.Remove(path))
	must(t, os.WriteFile(path, nil, 0600))
	db, e := sql.Open("sqlite", path)
	must(t, e)
	_, e = db.Exec("BEGIN;" + string(old) + "COMMIT;")
	must(t, e)
	// Enough rows for the parent to observe a copy in progress.
	_, e = db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<5000)
 INSERT INTO audit(actor,event,outcome) SELECT 'local-root','fixture',i FROM n`)
	must(t, e)
	must(t, db.Close())
	before := read(t, path)
	limit, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(limit, os.Args[0], "-test.run=^TestQueueExportOffline$")
	cmd.Env = append(os.Environ(), child+"="+root)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	must(t, cmd.Start())
	for {
		matches, e := filepath.Glob(root + "/.queue-export-*/queue.db")
		must(t, e)
		if len(matches) > 0 {
			break
		}
		if limit.Err() != nil {
			_ = cmd.Wait()
			t.Fatal("missed staging directory")
		}
		time.Sleep(time.Millisecond)
	}
	must(t, cmd.Process.Kill())
	if cmd.Wait() == nil {
		t.Fatal("child completed")
	}
	if _, e = os.Lstat(out); !os.IsNotExist(e) || !bytes.Equal(before, read(t, path)) {
		t.Fatal("partial export or changed source")
	}
	if small := os.Getenv("KS_TEST_QUEUE_TMPFS"); small != "" {
		if small != "/queue-export-lab" || os.Getenv("KEELSTEAD_TEST_BACKUP_LAB") != "1" {
			t.Fatal("expected isolated tmpfs")
		}
		e = m.ExportQueue(ctx, small+"/trial")
		if e == nil || !strings.Contains(e.Error(), "full") {
			t.Fatalf("expected full disk, got %v", e)
		}
		if _, e = os.Lstat(small + "/trial"); !os.IsNotExist(e) {
			t.Fatal("partial export")
		}
	}
	abandoned, e := filepath.Glob(root + "/.queue-export-*")
	must(t, e)
	if len(abandoned) != 1 {
		t.Fatal(abandoned)
	}
	unknown := abandoned[0][:strings.LastIndex(abandoned[0], "-")+1] + "0123456789"
	must(t, os.Mkdir(unknown, 0700))
	must(t, os.WriteFile(unknown+"/keep", []byte("safe"), 0600))
	must(t, m.ExportQueue(ctx, out))
	if _, e = os.Lstat(abandoned[0]); !os.IsNotExist(e) {
		t.Fatal("left interrupted export", e)
	}
	if string(read(t, unknown+"/keep")) != "safe" {
		t.Fatal("removed unrelated directory")
	}
	if m.ExportQueue(ctx, out) == nil || !bytes.Equal(before, read(t, path)) {
		t.Fatal("overwrote previous output or changed source")
	}
	for _, name := range []string{"SHA256SUMS", "queue.db", "api_actions.jsonl"} {
		if e = private(out+"/"+name, false); e != nil {
			t.Fatal(name, e)
		}
	}
	q, e := agent.Open(out+"/queue.db", read(t, m.host.key()), m)
	must(t, e)
	must(t, q.Close())
}
