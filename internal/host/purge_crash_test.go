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
)

func crashPurger(m SiteManager) purgeRunner {
	etc := filepath.Join(filepath.Dir(m.host.data), "etc")
	return purgeRunner{manager: m, readers: retirementReaders{etc, os.Geteuid(), func(context.Context, string, []string, []string) ([]string, error) { return nil, nil }, func(context.Context, string, bool) error { return nil }}, reload: func(context.Context) error { return nil }}
}

// Reuse the same interrupted journal across independent processes. Never
// call an automatic repair command to clear stale coordinator state.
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
	for _, at := range []string{"intent:", "before:unlink stopped", "after:unlink stopped", "after:remove timer", "after:remove service", "after:reload managed", "before:isolate", "after:isolate", "before:remove held entry", "after:remove held entry", "after:remove empty holding", "before:finalize inventory", "verified:finalize inventory"} {
		t.Log(at)
		p, err = x.check(ctx, s.ID, "waive")
		must(t, err)
		if op == "" {
			op = p.State.ID
		} else if op != p.State.ID {
			t.Fatal("operation changed")
		}
		killAt(t, x, s.ID, p, at)
		st, e := x.manager.PurgeStatus(ctx, s.ID)
		must(t, e)
		if st.ID != op || (st.Finished != "") != strings.HasPrefix(at, "verified:") {
			t.Fatal(st)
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
		x.checkpoint = func(s string) error {
			if strings.HasPrefix(s, strings.Split(v[3], ":")[0]) && strings.Contains(s, strings.Split(v[3], ":")[1]) {
				return syscall.Kill(os.Getpid(), syscall.SIGKILL)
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
