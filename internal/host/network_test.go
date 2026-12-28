// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagePolicyUpgrade(t *testing.T) {
	path := t.TempDir() + "/policy"
	old := strings.Replace(bridgeRules, stageRule, "", 1)
	must(t, managedFile(path, []byte(old)))
	must(t, installBridgeRules(path))
	must(t, installBridgeRules(path))
	if string(read(t, path)) != bridgeRules {
		t.Fatal("upgrade missing")
	}
	custom := old + "# local change\n"
	must(t, os.WriteFile(path, []byte(custom), 0644))
	if installBridgeRules(path) == nil || string(read(t, path)) != custom {
		t.Fatal("replaced customized policy")
	}
	_, live, _ := strings.Cut(bridgeRules, "\n")
	must(t, verifyBridgeRules(strings.ReplaceAll(live, "  ", "\t")))
	for _, bad := range []string{"", strings.Replace(live, stageRule, "", 1), strings.Replace(live, stageRule, "  accept\n"+stageRule, 1)} {
		if verifyBridgeRules(bad) == nil {
			t.Fatal("accepted changed staging protection")
		}
	}
}

func TestReloadSetting(t *testing.T) {
	dir := t.TempDir()
	path, live := dir+"/sysctl.d/60-keelstead.conf", dir+"/live"
	must(t, os.WriteFile(live, []byte("0\n"), 0644))
	// An upgraded server that has not applied it yet is a warning.
	err := reloadReady(path, live)
	if !errors.Is(err, ErrReloadWarning) || !strings.Contains(err.Error(), "keelstead network protect --apply") {
		t.Fatal(err)
	}
	must(t, protectReloads(path, live))
	must(t, protectReloads(path, live))
	must(t, reloadReady(path, live))
	// The file survives a restart. The live value can be changed under it.
	must(t, os.WriteFile(live, []byte("0\n"), 0644))
	if err := reloadReady(path, live); !errors.Is(err, ErrReloadWarning) {
		t.Fatal(err)
	}
	must(t, os.WriteFile(live, []byte("1\n"), 0644))
	must(t, os.Remove(path))
	if err := reloadReady(path, live); !errors.Is(err, ErrReloadWarning) {
		t.Fatal("a value that is lost at the next restart passed", err)
	}
	// Never replace an operator's own file.
	custom := reloadSetting + "# local change\n"
	must(t, os.WriteFile(path, []byte(custom), 0644))
	if protectReloads(path, live) == nil || string(read(t, path)) != custom {
		t.Fatal("replaced a changed setting")
	}
}

// A server that runs without the setting can still deploy.
func TestReloadSettingNeverBlocksServices(t *testing.T) {
	for _, c := range Services() {
		if errors.Is(c.Err, ErrReloadWarning) {
			t.Fatal("a warning became a requirement")
		}
	}
}

func labNetwork(t *testing.T) networkFiles {
	dir := t.TempDir()
	f := networkFiles{policy: dir + "/policy.nft", unit: dir + "/policy.service", reload: dir + "/sysctl.d/60-keelstead.conf", live: dir + "/live", packages: dir + "/composer.nft", packagesUnit: dir + "/composer.service"}
	must(t, os.WriteFile(f.live, []byte("0\n"), 0644))
	return f
}

func TestNetworkConflicts(t *testing.T) {
	previous := strings.Replace(bridgeRules, stageRule, "", 1)
	for _, c := range []struct {
		name          string
		change        func(networkFiles) error
		fresh, resume bool
	}{
		{"new server", func(networkFiles) error { return nil }, true, true},
		{"interrupted installation", func(f networkFiles) error {
			return errors.Join(managedFile(f.policy, []byte(bridgeRules)), managedFile(f.unit, []byte(bridgeUnit)), managedFile(f.reload, []byte(reloadSetting)))
		}, false, true},
		{"rules of an earlier version", func(f networkFiles) error { return managedFile(f.policy, []byte(previous)) }, false, true},
		{"changed rules", func(f networkFiles) error { return managedFile(f.policy, []byte(bridgeRules+"# mine\n")) }, false, false},
		{"changed unit", func(f networkFiles) error { return managedFile(f.unit, []byte(bridgeUnit+"# mine\n")) }, false, false},
		{"changed rules of Composer", func(f networkFiles) error { return managedFile(f.packages, []byte(packageRules+"# mine\n")) }, false, false},
		{"changed unit of Composer", func(f networkFiles) error { return managedFile(f.packagesUnit, []byte(packageUnit+"# mine\n")) }, false, false},
		{"changed setting", func(f networkFiles) error { return managedFile(f.reload, []byte(reloadSetting+"# mine\n")) }, false, false},
		{"setting is a link", func(f networkFiles) error {
			return errors.Join(os.Mkdir(filepath.Dir(f.reload), 0755), os.Symlink(f.live, f.reload))
		}, false, false},
		{"Linux without the setting", func(f networkFiles) error { return os.Remove(f.live) }, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := labNetwork(t)
			must(t, c.change(f))
			if e := f.conflicts(true); (e == nil) != c.fresh {
				t.Error("before an installation:", e)
			}
			if e := f.conflicts(false); (e == nil) != c.resume {
				t.Error("on an existing installation:", e)
			}
		})
	}
}

// A file somebody changed stops the command before the first change.
func TestNetworkConflictChangesNothing(t *testing.T) {
	f := labNetwork(t)
	custom := reloadSetting + "# mine\n"
	must(t, managedFile(f.reload, []byte(custom)))
	ran := func(_ io.Writer, name string, args ...string) error { t.Error("ran", name, args); return nil }
	if e := f.protect(io.Discard, ran); e == nil || !strings.Contains(e.Error(), f.reload) {
		t.Fatal(e)
	}
	for _, path := range []string{f.policy, f.unit, f.packages, f.packagesUnit} {
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			t.Error("wrote", path)
		}
	}
	if string(read(t, f.reload)) != custom || string(read(t, f.live)) != "0\n" {
		t.Error("changed the setting")
	}
}
