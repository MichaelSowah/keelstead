// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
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
