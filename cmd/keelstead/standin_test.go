// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
)

// The stand-in for inventory schema 33 lets v0.4.6 be built before v0.4.5 is
// released. A server that got it could never get the real schema 33.
func TestStandInStaysBehind(t *testing.T) {
	released := regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$`)
	for _, v := range []string{"v0.4.6", "v0.4.6-rc.1"} {
		if !released.MatchString(v) {
			t.Fatal(v)
		}
	}
	script, err := os.ReadFile("../../scripts/package_release.py")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "\nVERSION = \""+agent.Version+"\"\n") {
		t.Fatal("the packages have another version than the programs")
	}
	if strings.Contains(string(script), "standin33") {
		t.Fatal("a package may not contain the stand-in")
	}
	_, err = os.Stat("../../internal/inventory/schema33_standin.go")
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || released.MatchString(agent.Version) {
		t.Fatalf("version %s with the stand-in for schema 33: join v0.4.5 and delete the stand-in first %v", agent.Version, err)
	}
}
