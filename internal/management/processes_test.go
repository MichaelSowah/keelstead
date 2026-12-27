// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCatalogueSelection(t *testing.T) {
	for _, q := range []string{"five,b,c,d,e", ",", "one,", ",a", "a,b c", "-a", "b-", "A", "a;", "a=b", "a,,b", strings.Repeat("x", 33)} {
		if ResolveDefinition("worker", "laravel-queue-v1", "imports", q) != nil {
			t.Fatal(q)
		}
	}
	for _, id := range []string{"laravel-queue-v1", "app-worker-v1", "app-scheduler-v1", "laravel-scheduler-v1", "unknown"} {
		body := fmt.Sprintf(`{"definitionId":%q,"group":"abc","replicas":1,"drainSeconds":30,"queues":""}`, id)
		if _, ok := ParseDeployment("worker-enable_preview", []byte(body)); ok != (id == "laravel-queue-v1") {
			t.Fatal(body)
		}
	}
}

func TestSettingBytes(t *testing.T) {
	for _, v := range []struct {
		input string
		ok    bool
	}{{"", true}, {strings.Repeat("é", 8192), true}, {strings.Repeat("é", 8193), false}, {strings.Repeat("<", 16384), true}, {strings.Repeat("\\", 16384), true}, {strings.Repeat("x", 16385), false}, {"\r", false}, {"\n", false}, {"\x00", false}, {" x ", true}} {
		b, _ := json.Marshal(map[string]string{"name": "V", "mode": "add", "kind": "secret", "value": v.input})
		in, ok := ParseDeployment("env-set_preview", b)
		if ok != v.ok || ok && (in.Value == nil || *in.Value != v.input) {
			t.Fatal(len(b), ok)
		}
		if _, ok := ParseDeployment("env-set", b); ok {
			t.Fatal("value in confirm")
		}
	}
}

func TestParseSaveWorker(t *testing.T) {
	for body, want := range map[string]bool{
		`{"group":"mail","replicas":2,"definitionId":"own","command":"php glueful queue:work","drainSeconds":15}`:   true,
		`{"group":"mail","replicas":2,"definitionId":"own","command":"php 'open","drainSeconds":15}`:                true, // The review says why.
		`{"group":"mail","replicas":2,"definitionId":"app-worker-v1","drainSeconds":15}`:                            true,
		`{"group":"mail","replicas":2,"definitionId":"laravel-queue-v1","queues":"high,default","drainSeconds":15}`: true,
		`{"group":"mail","replicas":2,"definitionId":"laravel-queue-v1","queues":"high default","drainSeconds":15}`: false,
		`{"group":"mail","replicas":2,"definitionId":"own","drainSeconds":15}`:                                      false,
		`{"group":"mail","replicas":2,"definitionId":"own","command":"","drainSeconds":15}`:                         false,
		`{"group":"mail","replicas":2,"definitionId":"own","command":"php a","queues":"high","drainSeconds":15}`:    false,
		`{"group":"mail","replicas":2,"definitionId":"app-worker-v1","command":"php a","drainSeconds":15}`:          false,
		`{"group":"mail","replicas":2,"definitionId":"laravel-scheduler-v1","drainSeconds":15}`:                     false,
		`{"group":"Mail","replicas":2,"definitionId":"app-worker-v1","drainSeconds":15}`:                            false,
		`{"group":"mail","replicas":33,"definitionId":"app-worker-v1","drainSeconds":15}`:                           false,
		`{"group":"mail","replicas":2,"definitionId":"app-worker-v1","drainSeconds":61}`:                            false,
		`{"group":"mail","replicas":2,"definitionId":"app-worker-v1"}`:                                              false,
	} {
		if _, ok := ParseDeployment(SaveWorker+"_preview", []byte(body)); ok != want {
			t.Error(ok, body)
		}
	}
	// The other actions stay without commands.
	if _, ok := ParseDeployment("worker-enable_preview", []byte(`{"group":"mail","replicas":2,"definitionId":"own","command":"php a","drainSeconds":15}`)); ok {
		t.Error("enable took a command")
	}
}
