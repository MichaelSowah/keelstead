// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/vault"
)

// schemaHost knows the version of the inventory, as the real host does.
type schemaHost struct {
	*fake
	schema int
	failed error
	names  []string
	broken error
}

func (h *schemaHost) InventorySchema(context.Context) (int, error)      { return h.schema, h.failed }
func (h *schemaHost) CredentialNames(context.Context) ([]string, error) { return h.names, h.broken }

func queueVersion(t *testing.T, s *store) int {
	t.Helper()
	var v int
	must(t, s.db.QueryRow("PRAGMA user_version").Scan(&v))
	return v
}

func TestFactorLayout(t *testing.T) {
	q := testQueue(t, &schemaHost{fake: &fake{}, schema: 31})
	h, e := inspect.LayoutHash(t.Context(), inspect.Queries(q.store.db))
	must(t, e)
	if h != factorHash || queueVersion(t, q.store) != 7 {
		t.Fatal(h)
	}
}

// The queue moves only after the inventory did. Until then v0.4.2 can still
// open both.
func TestQueueFollowsInventory(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "queue.db"), vault.Generate()
	job := request("backup")
	for _, step := range []struct {
		name string
		host Backend
		want int
	}{
		{"a host that does not say", &fake{}, 6},
		{"inventory 30", &schemaHost{fake: &fake{}, schema: 30}, 6},
		{"an unreadable inventory", &schemaHost{fake: &fake{}, schema: 31, failed: errors.New("locked")}, 6},
		{"inventory 31", &schemaHost{fake: &fake{}, schema: 31}, 7},
		{"a restored inventory 30", &schemaHost{fake: &fake{}, schema: 30}, 7},
	} {
		q, err := Open(path, key, step.host)
		must(t, err)
		if step.name == "a host that does not say" {
			must(t, (&Admin{q.store.db}).password(t.Context(), false, []byte(testPassword), testHash))
			must(t, q.pause(true))
			submit(t, q, job)
		}
		if got := queueVersion(t, q.store); got != step.want {
			t.Fatalf("%s: queue %d", step.name, got)
		}
		assertCount(t, q.store.db, 1, "requests WHERE id=? AND state='queued'", job.ID)
		assertCount(t, q.store.db, 1, "operator")
		assertCount(t, q.store.db, 1, "control WHERE paused=1")
		must(t, q.Close())
	}
}

func TestQueueSevenCrash(t *testing.T) {
	if path := os.Getenv("KS_SEVEN_KILL"); path != "" {
		db, e := queueDB(path, false)
		must(t, e)
		tx, e := db.Begin()
		must(t, e)
		must(t, addFactor(t.Context(), tx))
		if os.Getenv("KS_SEVEN_COMMIT") == "yes" {
			must(t, tx.Commit())
		}
		must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
		// The signal can arrive a moment later.
		time.Sleep(time.Minute)
		return
	}
	path, key := filepath.Join(t.TempDir(), "queue.db"), vault.Generate()
	s, e := open(path, key)
	must(t, e)
	_, e = s.db.Exec("INSERT INTO sessions VALUES(zeroblob(32),1,2)")
	must(t, e)
	must(t, s.db.Close())
	for _, v := range []string{"no", "yes"} {
		c := exec.Command(os.Args[0], "-test.run=^TestQueueSevenCrash$")
		c.Env = append(os.Environ(), "KS_SEVEN_KILL="+path, "KS_SEVEN_COMMIT="+v)
		if out, e := c.CombinedOutput(); e == nil || c.ProcessState.ExitCode() != -1 {
			t.Fatal(e, string(out))
		}
		db, e := queueDB(path, false)
		must(t, e)
		want, version := currentHash, 6
		if v == "yes" {
			want, version = factorHash, 7
		}
		must(t, checkedLayout(t.Context(), inspect.Queries(db), want))
		assertCount(t, db, 1, "pragma_user_version WHERE user_version=?", version)
		assertCount(t, db, 1, "sessions")
		must(t, db.Close())
	}
}

// Every reader of the queue takes both versions and nothing newer.
func TestQueueVersionsAccepted(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	for _, schema := range []int{30, 31, 0} {
		dir, e := filepath.EvalSymlinks(t.TempDir())
		must(t, e)
		must(t, os.Chmod(dir, 0700))
		path, key := filepath.Join(dir, "queue.db"), vault.Generate()
		q, e := Open(path, key, &schemaHost{fake: &fake{}, schema: max(schema, 30)})
		must(t, e)
		version, hash := 6, currentHash
		if schema == 31 {
			version, hash = 7, factorHash
		}
		must(t, q.pause(true))
		must(t, q.Close())
		if schema == 0 {
			db, e := queueDB(path, false)
			must(t, e)
			_, e = db.Exec("PRAGMA user_version=8")
			must(t, e)
			must(t, db.Close())
			version = 8
		}
		admin, e := OpenAdmin(path)
		if e == nil {
			must(t, admin.Close())
		}
		out := filepath.Join(dir, "out")
		must(t, os.Mkdir(out, 0700))
		exported := ExportFive(ctx, path, out, "server", "inventory", key)
		if (exported == nil) != (version == 6) || version == 7 && !strings.Contains(exported.Error(), "inventory 31") {
			t.Errorf("queue %d exported: %v", version, exported)
		}
		_, _, inspected := InspectRetirement(ctx, path, uuid.NewString())
		for name, err := range map[string]error{
			"admin": e, "recovery": CheckRecoveryLayout(version, hash), "unused": CheckUnused(ctx, path), "inspect": inspected,
			"idle": WithIdleQueue(ctx, path, func() error { return nil }), "disable": DisableAccess(ctx, path),
		} {
			if (err == nil) != (version != 8) {
				t.Errorf("queue %d, %s: %v", version, name, err)
			}
		}
		q, e = Open(path, key, &fake{})
		if e == nil {
			must(t, q.Close())
		}
		if (e == nil) != (version != 8) || version == 8 && !strings.Contains(e.Error(), "supports up to 7") {
			t.Error(version, e)
		}
	}
	if CheckRecoveryLayout(7, currentHash) == nil || CheckRecoveryLayout(6, factorHash) == nil {
		t.Error("accepted a layout under another version")
	}
}

// An unknown layout is neither changed nor a reason to stop the whole agent.
func TestQueueSevenUnknownLayout(t *testing.T) {
	path, key := filepath.Join(t.TempDir(), "queue.db"), vault.Generate()
	s, e := open(path, key)
	must(t, e)
	_, e = s.db.Exec("CREATE TABLE unexpected(x)")
	must(t, e)
	must(t, s.db.Close())
	q, e := Open(path, key, &schemaHost{fake: &fake{}, schema: 31})
	must(t, e)
	defer q.Close()
	if queueVersion(t, q.store) != 6 || q.moveQueue(t.Context()) == nil {
		t.Fatal("moved an unknown layout")
	}
}
