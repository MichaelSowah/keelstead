// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

type testRuntime struct {
	domain  string
	v       site.Serving
	restart bool
	rev     int64
	err     error
}

func (r *testRuntime) ChangeRuntime(_ context.Context, domain string, v site.Serving, restart bool, rev int64) error {
	r.domain, r.v, r.restart, r.rev = domain, v, restart, rev
	return r.err
}

func TestRuntimeCommand(t *testing.T) {
	m := new(testRuntime)
	call := func(args string) (int, string) {
		var out bytes.Buffer
		code := runtimeCommand(strings.Fields(args), &out, &out, m)
		return code, out.String()
	}
	if code, out := call("a.test --port=3000 --health=/up --memory=512 --grace=40 --restart --expected-revision=3"); code != 0 || !strings.Contains(out, "online") ||
		*m != (testRuntime{"a.test", site.Serving{Port: 3000, Health: "/up", MemoryMiB: 512, GraceSeconds: 40}, true, 3, nil}) {
		t.Fatal(code, out, m)
	}
	if code, out := call("a.test --grace=5"); code != 0 || !strings.Contains(out, "next restart") || m.restart || m.v != (site.Serving{GraceSeconds: 5}) {
		t.Fatal(code, out, m)
	}
	// Before the first version the host saves these too, and otherwise refuses.
	if code, _ := call("a.test --port=3000 --health=/up"); code != 0 || m.restart || m.v != (site.Serving{Port: 3000, Health: "/up"}) {
		t.Fatal(code, m)
	}
	m.err = host.ErrPending
	if code, _ := call("a.test --grace=5"); code != 3 {
		t.Fatal(code)
	}
	m.err = errors.New("no answer on port 3000")
	if code, out := call("a.test --port=3000 --restart"); code != 1 || !strings.Contains(out, "no answer") {
		t.Fatal(code, out)
	}
	*m = testRuntime{}
	for _, args := range []string{
		"", "a.test", "a.test --restart", "a.test --port=0 --restart", "a.test --port=70000 --restart",
		"a.test --health= --restart", "a.test --memory=0", "a.test --grace=0", "a.test --grace=x", "a.test --grace=5 extra", "a.test --grace=5 --expected-revision=0", "bad --grace=5", "a.test --private-input",
	} {
		if code, out := call(args); code != 2 || m.domain != "" || strings.Contains(out, "private-input") {
			t.Error(args, code)
		}
	}
}

func TestPromotedServing(t *testing.T) {
	plan := host.PromotionPlan{Production: site.Site{Spec: site.Spec{Port: 8080, Health: "/"}}}
	var out bytes.Buffer
	showPromotedServing(&out, plan)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	plan.Target.Serving = site.Serving{Port: 3000, Health: "/"}
	showPromotedServing(&out, plan)
	if out.String() != "Port: 3000 (now 8080)\n" {
		t.Fatal(out.String())
	}
}
