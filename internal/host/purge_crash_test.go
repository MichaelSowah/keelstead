// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"modernc.org/sqlite"
)

func crashPurger(m SiteManager) purgeRunner {
	etc := filepath.Join(filepath.Dir(m.host.data), "etc")
	return purgeRunner{manager: m, readers: retirementReaders{etc, os.Geteuid(), func(context.Context, string, []string, []string) ([]string, error) { return nil, nil }, func(context.Context, string, bool) error { return nil }}, reload: func(context.Context) error { return nil }}
}

// A killed writer may leave an inventory rollback journal. Follow the
// operator procedure once, without advancing or repairing the purge.
func purgeStatusAfterKill(t *testing.T, m SiteManager, id string) inventory.PurgeState {
	t.Helper()
	ctx := t.Context()
	status, err := m.PurgeStatus(ctx, id)
	if err != nil && strings.Contains(err.Error(), "keelstead.db: database sidecar present") {
		t.Log("recovering interrupted write with inventory recover")
		var report strings.Builder
		must(t, m.RecoverInventory(ctx, &report))
		t.Log(report.String())
		status, err = m.PurgeStatus(ctx, id)
	}
	must(t, err)
	return status
}

// Reuse the same interrupted journal across independent processes.
func TestPurgeKilled(t *testing.T) {
	ctx := t.Context()
	crashChild(t, os.Geteuid())
	x, _ := purgeLab(t)
	s := retiredStatic(t, x)
	p, err := x.check(ctx, s.ID, "waive")
	must(t, err)
	dir := filepath.Join(x.readers.etc, "systemd/system")
	stem := "keelstead-backup-" + s.ID
	must(t, os.WriteFile(dir+"/"+stem+".service", serviceFile(p.State.Server, s.ID, false), 0644))
	must(t, os.WriteFile(dir+"/"+stem+".timer", timerFile("03:04"), 0644))
	must(t, os.Symlink("../"+stem+".timer", dir+"/timers.target.wants/"+stem+".timer"))
	sibling := dir + "/keelstead-backup-host.timer"
	must(t, os.WriteFile(sibling, []byte("other"), 0644))
	if _, err = x.confirm(ctx, s.ID, p.Token, nilSafe(t)); err == nil {
		t.Fatal("accepted old plan")
	}
	var op string
	// Four schedule actions precede isolation and the held entries.
	// Cleanup and inventory commit are always the last two steps.
	for _, point := range []struct {
		at   string
		next int // negative ordinals count from the end
	}{
		{"intent:", 0},
		{"before:unlink stopped", 0}, {"after:unlink stopped", 0},
		{"after:remove timer", 1}, {"after:remove service", 2},
		{"after:reload managed", 3},
		{"before:isolate", 4}, {"after:isolate", 4},
		{"before:remove held entry", 5}, {"after:remove held entry", 5},
		{"after:remove empty holding", -2},
		{"before:finalize inventory", -1}, {"verified:finalize inventory", -1},
	} {
		at := point.at
		t.Log(at)
		p, err = x.check(ctx, s.ID, "waive")
		must(t, err)
		if op == "" {
			op = p.State.ID
		} else if op != p.State.ID {
			t.Fatal("operation changed")
		}
		killAt(t, x, s.ID, p, at)
		st := purgeStatusAfterKill(t, x.manager, s.ID)
		done := strings.HasPrefix(at, "verified:")
		if st.ID != op || st.Count != p.State.Count || (st.Finished != "") != done {
			t.Fatal(st)
		}
		next := point.next
		if next < 0 {
			next += p.State.Count
		}
		if !done && (st.Next != next || st.Started != (at != "intent:") || st.Steps[next] != p.State.Steps[next]) {
			t.Fatalf("%s: expected checkpoint %d, got %d (started=%t)", at, next, st.Next, st.Started)
		}
		if _, err = x.confirm(ctx, s.ID, p.Token, nilSafe(t)); err == nil && st.Finished == "" {
			t.Fatal("accepted consumed token")
		}
		if string(read(t, sibling)) != "other" {
			t.Fatal("unrelated timer changed")
		}
	}
}

const crashEnv = "KEELSTEAD_PURGE_CRASH_FIXTURE"

func crashChild(t *testing.T, uid int) {
	ctx := t.Context()
	if input := os.Getenv(crashEnv); input != "" {
		v := strings.Split(input, "|")
		if len(v) != 4 || !strings.Contains(v[0], t.Name()) {
			t.Fatal("invalid test fixture")
		}
		root := v[0]
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		x := crashPurger(SiteManager{host: l, supported: func() error { return nil }})
		x.readers.uploadUID = uid
		if os.Getenv("KEELSTEAD_TEST_PHP") != "" {
			x.readers.docker = engine.InspectRetired // A lab has a real Docker.
		}
		if v[3] == "sqlite:commit" {
			// This hook exists only in the disposable child. Force dirty
			// pages out before SQLite enters the intent commit hook.
			sqlite.RegisterConnectionHook(func(c sqlite.ExecQuerierContext, dsn string) error {
				if !strings.Contains(dsn, l.database()+"?mode=rw") {
					return nil
				}
				if _, err := c.ExecContext(ctx, "PRAGMA cache_size=2", nil); err != nil {
					return err
				}
				c.(sqlite.HookRegisterer).RegisterCommitHook(func() int32 {
					killCrashChild()
					return 1
				})
				return nil
			})
		}
		if strings.HasPrefix(v[3], "partly") {
			purgeSlice = time.Millisecond
		}
		x.checkpoint = func(s string) error {
			if strings.HasPrefix(s, strings.Split(v[3], ":")[0]) && strings.Contains(s, strings.Split(v[3], ":")[1]) {
				// Signal delivery can lag the syscall on macOS. Never let
				// the child start another write after the chosen checkpoint.
				if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
					return err
				}
				select {}
			}
			return nil
		}
		_, err := x.confirm(ctx, v[1], v[2], approvePurge)
		t.Fatalf("missed kill at %q: %v", v[3], err)
	}
}
func killAt(t *testing.T, x purgeRunner, id string, p PurgeCheck, at string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), crashEnv+"="+strings.Join([]string{filepath.Dir(x.manager.host.data), id, p.Token, at}, "|"))
	b, e := cmd.CombinedOutput()
	if e == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("%s: %v %s", at, e, b)
	}
}

// Even after SIGKILL inside SQLite, read-only commands must not perform
// recovery, advance the purge or trust partially written inventory pages.
func TestPurgeHotJournal(t *testing.T) {
	crashChild(t, os.Geteuid())
	ctx := t.Context()
	x, _ := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	p, err := x.check(ctx, s.ID, "waive")
	must(t, err)
	killAt(t, x, s.ID, p, "sqlite:commit")
	path := m.host.database()
	journal := string(read(t, path+"-journal"))
	if db, e := inventory.Open(path, true); !inventory.NeedsRollback(e) {
		if db != nil {
			db.Close()
		}
		t.Fatal("expected hot rollback journal", e)
	}
	if _, err = m.PurgeStatus(ctx, s.ID); err == nil || !strings.Contains(err.Error(), "sidecar") {
		t.Fatal("status trusted dirty inventory", err)
	}
	if _, err = x.check(ctx, s.ID, "waive"); err == nil || !strings.Contains(err.Error(), "sidecar") {
		t.Fatal("check trusted dirty inventory", err)
	}
	if _, err = m.PreviewPurge(ctx, s.ID); err == nil || !strings.Contains(err.Error(), "sidecar") {
		t.Fatal("plain preview trusted dirty inventory", err)
	}
	if string(read(t, path+"-journal")) != journal {
		t.Fatal("inspection modified hot journal")
	}
	status := purgeStatusAfterKill(t, m, s.ID)
	if status.ID != "" {
		t.Fatal(status)
	}
	_, err = x.check(ctx, s.ID, "waive")
	must(t, err)
}
