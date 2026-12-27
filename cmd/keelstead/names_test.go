// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/management"
)

type testNames struct {
	op, plan string
	in       management.Selection
	key      string
	review   management.DeploymentPlan
	err      error
}

func (m *testNames) Names(context.Context, string) ([]management.Domain, error) {
	at := "2027-01-01T00:00:00Z"
	return []management.Domain{{Name: "one.test", Main: true, Mode: "serve", Source: "automatic", Status: "issued", ExpiresAt: &at}, {Name: "www.one.test", Mode: "redirect", Source: "imported", Status: "renew_by_hand"}}, nil
}
func (m *testNames) keep(op string, in management.Selection) {
	if in.Certificate != nil {
		m.key = string(in.Certificate.Key)
		in.Certificate = nil
	}
	m.op, m.in = op, in
}
func (m *testNames) ReviewNames(_ context.Context, _, op string, in management.Selection) (management.DeploymentPlan, error) {
	m.keep(op, in)
	return m.review, m.err
}
func (m *testNames) ConfirmNames(_ context.Context, _, op string, in management.Selection, plan string) error {
	m.keep(op, in)
	m.plan = plan
	return m.err
}
func (m *testNames) ReturnNames(context.Context, string) (host.ReturnedNames, error) {
	return host.ReturnedNames{Names: []string{"www.one.test"}, Dropped: []string{"old.one.test"}}, m.err
}

func TestNamesCommand(t *testing.T) {
	dir := t.TempDir()
	key, leaf := filepath.Join(dir, "key.pem"), filepath.Join(dir, "cert.pem")
	const secret = "SECRET KEY TEXT"
	if os.WriteFile(key, []byte(secret), 0600) != nil || os.WriteFile(leaf, []byte("certificate"), 0600) != nil {
		t.Fatal("no files")
	}
	run := func(m *testNames, in string, args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := namesCommand(args, strings.NewReader(in), &out, &errs, m)
		text := out.String() + errs.String()
		if strings.Contains(text, "SECRET") {
			t.Error("printed the key")
		}
		return code, text
	}
	for line, want := range map[string]testNames{
		"domain one.test --add=a.one.test,b.one.test --serve --check":                                {op: "domain-add", in: management.Selection{Names: []string{"a.one.test", "b.one.test"}, Mode: "serve"}},
		"domain one.test --edit=a.one.test --redirect --confirm=x":                                   {op: "domain-edit", plan: "x", in: management.Selection{Names: []string{"a.one.test"}, Mode: "redirect"}},
		"domain one.test --remove=a.one.test --confirm=x":                                            {op: "domain-remove", plan: "x", in: management.Selection{Names: []string{"a.one.test"}}},
		"domain one.test --main=a.one.test --check":                                                  {op: "domain-main", in: management.Selection{Names: []string{"a.one.test"}}},
		"certificate one.test --all --automatic --confirm=x":                                         {op: "certificate-automatic", plan: "x", in: management.Selection{All: true}},
		"certificate one.test --names=one.test --key=" + key + " --certificate=" + leaf + " --check": {op: "certificate-install", key: secret, in: management.Selection{Names: []string{"one.test"}}},
		"certificate one.test --all --key=- --certificate=" + leaf + " --confirm=x":                  {op: "certificate-install", key: secret, plan: "x", in: management.Selection{All: true}},
	} {
		var m testNames
		if code, text := run(&m, secret, strings.Fields(line)...); code != 0 || !reflect.DeepEqual(m, want) {
			t.Errorf("%s: %d %s %+v", line, code, text, m)
		}
	}
	for _, line := range []string{
		"domain one.test", "domain one.test --add=a.one.test --check", "domain one.test --add=a.one.test --serve --redirect --check",
		"domain one.test --add=a.one.test --serve", "domain one.test --add=a.one.test --serve --check --confirm=x",
		"domain one.test --add=a.one.test --remove=b.one.test --serve --check", "domain one.test --main=a.one.test,b.one.test --check",
		"domain one.test --remove=a.one.test --serve --check", "domain one.test --add=*.one.test --serve --check", "domain one.test --list --check",
		"certificate one.test --check", "certificate one.test --all --check", "certificate one.test --all --key=x --check",
		"certificate one.test --all --automatic --key=x --check", "certificate one.test --all --names=one.test --automatic --check",
		"certificate one.test --key=" + key + " --certificate=" + leaf + " --check",
	} {
		var m testNames
		if code, _ := run(&m, "", strings.Fields(line)...); code != 2 || m.op != "" {
			t.Error("accepted", line, code)
		}
	}
	var m testNames
	for line, want := range map[string]string{
		// The key itself in place of its file must not come back in the error.
		"certificate one.test --all --key=SECRET --certificate=" + leaf + " --check": "cannot open the file of the private key",
		"certificate one.test --all --key=- --certificate=- --check":                 "only one file",
	} {
		if code, text := run(&m, "x", strings.Fields(line)...); code != 1 || !strings.Contains(text, want) {
			t.Error(line, code, text)
		}
	}
	if code, text := run(&m, strings.Repeat("x", 65<<10), "certificate", "one.test", "--all", "--key=-", "--certificate="+leaf, "--check"); code != 1 || !strings.Contains(text, "64 KiB") {
		t.Error(code, text)
	}
	m = testNames{review: management.DeploymentPlan{Domain: "one.test", Plan: "token", Restarts: true, Names: []management.NameReview{{Name: "a.one.test", DNS: "elsewhere"}}}}
	if code, text := run(&m, "", "domain", "one.test", "--add=a.one.test", "--serve", "--check"); code != 0 || !strings.Contains(text, "Confirmation: token") || !strings.Contains(text, "Cloudflare") {
		t.Error(code, text)
	}
	m.review.Names[0].Refused = "domain_taken"
	if code, text := run(&m, "", "domain", "one.test", "--add=a.one.test", "--serve", "--check"); code != 1 || strings.Contains(text, "token") || !strings.Contains(text, "another site") {
		t.Error(code, text)
	}
	m.review = management.DeploymentPlan{Domain: "one.test", Plan: "token", Reload: true, Names: []management.NameReview{{Name: "one.test"}}}
	if code, text := run(&m, "", "certificate", "one.test", "--all", "--automatic", "--check"); code != 0 || !strings.Contains(text, "loads its settings once") {
		t.Error(code, text)
	}
	m.review.Reloads = 2
	if code, text := run(&m, "", "certificate", "one.test", "--all", "--automatic", "--check"); code != 0 || !strings.Contains(text, "loads its settings twice") || !strings.Contains(text, "imported certificate until") || strings.Contains(text, "once") {
		t.Error(code, text)
	}
	m.review.Names[0].Refused, m.review.Together = "still_listed", []string{"www.one.test"}
	if code, text := run(&m, "", "certificate", "one.test", "--names=one.test", "--automatic", "--check"); code != 1 || !strings.Contains(text, "Choose these names too: www.one.test") || strings.Contains(text, "token") {
		t.Error(code, text)
	}
	m.err = agent.Refusal("key_mismatch")
	if code, text := run(&m, "", "certificate", "one.test", "--all", "--key="+key, "--certificate="+leaf, "--check"); code != 1 || !strings.Contains(text, "does not fit") {
		t.Error(code, text)
	}
	m.err = nil
	if code, text := run(&m, "", "domain", "one.test", "--return"); code != 0 || !strings.Contains(text, "On again: www.one.test") || !strings.Contains(text, "another site uses it: old.one.test") {
		t.Error(code, text)
	}
	if code, text := run(&m, "", "domain", "one.test", "--list"); code != 0 || !strings.Contains(text, "renew_by_hand") || !strings.Contains(text, "2027-01-01") {
		t.Error(code, text)
	}
}

// A refusal that brings its own words keeps them: only the server knows which
// upgrade comes next.
func TestNameProblem(t *testing.T) {
	step := fmt.Errorf("run the next upgrade (%w)", agent.Refusal("needs_32"))
	if err := nameProblem(step); err != step {
		t.Error(err)
	}
	if err := nameProblem(fmt.Errorf("wrapped: %w", agent.Refusal("site_stopped"))); err == nil || err.Error() != "start the site first" {
		t.Error(err)
	}
}
