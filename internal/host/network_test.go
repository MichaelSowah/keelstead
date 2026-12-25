// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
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
