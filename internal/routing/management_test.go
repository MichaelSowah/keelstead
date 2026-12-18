// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const apiID = "388c207f-cc9b-4f8b-8ed4-b724185e6612"

func managementFixture(t *testing.T) (Caddy, Config, *int) {
	dir := t.TempDir()
	n := 0
	c := Caddy{path: filepath.Join(dir, "Caddyfile"), policy: filepath.Join(dir, "policy"), backup: filepath.Join(dir, "previous"),
		validate: func(context.Context, string) error { return nil }, checkPort: func() error { return nil },
		applyManagement: func(context.Context) error { n++; return nil }}
	c.reload = c.applyManagement
	cfg, err := Render(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(c.path, cfg.File, 0644); err != nil {
		t.Fatal(err)
	}
	return c, cfg, &n
}
func socketOK(context.Context) error { return nil }
func TestManagementRoundTrip(t *testing.T) {
	c, base, n := managementFixture(t)
	ctx := t.Context()
	for range 2 {
		if err := c.Toggle(ctx, base, apiID, true, socketOK); err != nil {
			t.Fatal(err)
		}
	}
	if *n != 1 {
		t.Fatal(*n)
	}
	s := route("apple.test", 32000)
	next, err := Render([]site.Site{s})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Install(ctx, base, next, false); err != nil {
		t.Fatal(err)
	}
	if err = c.Check(ctx, next, s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(c.path)
	if err != nil || !bytes.Contains(raw, []byte("ks-"+apiID+".localhost:9443")) || bytes.Contains(next.File, []byte("9443")) {
		t.Fatal("overlay lost or leaked into backup", err)
	}
	if err = c.Install(ctx, next, base, false); err != nil {
		t.Fatal(err)
	}
	if *n != 3 {
		t.Fatal(*n)
	}
	for range 2 {
		if err = c.Toggle(ctx, base, apiID, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	raw, err = os.ReadFile(c.path)
	if err != nil || *n != 4 || !bytes.Equal(raw, base.File) {
		t.Fatal(err, *n)
	}
}
func TestManagementRefusal(t *testing.T) {
	c, cfg, n := managementFixture(t)
	busy := errors.New("port occupied")
	c.checkPort = func() error { return busy }
	if err := c.Toggle(t.Context(), cfg, apiID, true, nil); !errors.Is(err, busy) {
		t.Fatal(err)
	}
	c.checkPort = func() error { return nil }
	if err := os.WriteFile(c.path, append(bytes.Clone(cfg.File), '#'), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.Toggle(t.Context(), cfg, apiID, true, nil); err == nil {
		t.Fatal("overwrote manual edits")
	}
	if _, err := os.Stat(c.policy); !os.IsNotExist(err) || *n != 0 {
		t.Fatal("unexpected write or reload", err)
	}
}
func TestManagementRecovery(t *testing.T) {
	for _, step := range []string{"activation", "validation", "reload", "disable"} {
		t.Run(step, func(t *testing.T) {
			c, cfg, _ := managementFixture(t)
			ctx := t.Context()
			original := c
			errStop := errors.New("interrupted")
			start := socketOK
			if step == "disable" {
				if e := c.Toggle(ctx, cfg, apiID, true, start); e != nil {
					t.Fatal(e)
				}
			}
			switch step {
			case "activation":
				start = func(context.Context) error { return errStop }
			case "validation":
				c.validate = func(context.Context, string) error { return errStop }
			default:
				c.applyManagement = func(context.Context) error { return errStop }
			}
			if e := c.Toggle(ctx, cfg, apiID, step != "disable", start); !errors.Is(e, errStop) {
				t.Fatal(e)
			}
			state, e := readManagement(c.policy)
			if e != nil || state.Enabled() || !state.Pending {
				t.Fatal(state, e)
			}
			if e = original.Toggle(ctx, cfg, apiID, false, nil); e != nil {
				t.Fatal(e)
			}
			data, e := os.ReadFile(c.path)
			if e != nil || !bytes.Equal(data, cfg.File) {
				t.Fatal(e, string(data))
			}
			s := route("restored.test", 32768)
			next, e := Render([]site.Site{s})
			if e != nil {
				t.Fatal(e)
			}
			if e = original.Install(ctx, cfg, next, false); e != nil {
				t.Fatal(e)
			}
			if e = original.Confirm(ctx, next, s); e != nil {
				t.Fatal(e)
			}
			if e = original.Install(ctx, next, cfg, false); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestDisablePreservesPendingCustomerFile(t *testing.T) {
	for _, policy := range []string{apiID, "", "corrupt", string(bytes.Repeat([]byte("x"), 65)), "off", "pending " + apiID} {
		for _, side := range []string{"original", "pending"} {
			c, base, n := managementFixture(t)
			next, err := Render([]site.Site{route("other.test", 32111)})
			if err != nil {
				t.Fatal(err)
			}
			expected := base
			if side == "pending" {
				expected = next
			}
			raw := (Management{ID: apiID}).render(expected).File
			if err = os.WriteFile(c.path, raw, 0644); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(c.policy, []byte(policy), 0600); err != nil {
				t.Fatal(err)
			}
			if policy == "" || policy == "corrupt" || len(policy) > 64 {
				if err = c.Toggle(t.Context(), base, apiID, true, socketOK); !errors.Is(err, errInvalidManagement) {
					t.Fatal(err)
				}
			}
			if err = c.Toggle(t.Context(), base, apiID, false, nil, next); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(c.path)
			if err != nil || !bytes.Equal(got, expected.File) || *n != 1 {
				t.Fatalf("%q %s: changed customer routes: %v", policy, side, err)
			}
			if state, e := readManagement(c.policy); e != nil || state != (Management{}) {
				t.Fatal(state, e)
			}
		}
	}
}

func TestDisableRefusesUnknownFileOrUnsafePolicy(t *testing.T) {
	c, base, n := managementFixture(t)
	if err := os.WriteFile(c.policy, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.path, append(bytes.Clone(base.File), '#'), 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.Toggle(t.Context(), base, apiID, false, nil); err == nil || *n != 0 {
		t.Fatal("overwrote unknown file")
	}
	if err := os.WriteFile(c.path, base.File, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(c.policy, 0644); err != nil {
		t.Fatal(err)
	}
	if err := c.Toggle(t.Context(), base, apiID, false, nil); err == nil || *n != 0 {
		t.Fatal("accepted unsafe policy")
	}
}

func TestUpgradeManagementFallback(t *testing.T) {
	c, base, n := managementFixture(t)
	m := Management{ID: apiID}
	old := m.overlay(base, "")
	if err := os.WriteFile(c.path, old.File, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.policy, []byte(apiID), 0600); err != nil {
		t.Fatal(err)
	}
	c.checkPort = func() error { return errors.New("existing listener") }
	for range 2 {
		if err := c.Toggle(t.Context(), base, apiID, true, socketOK); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(c.path)
	if err != nil || *n != 1 || !bytes.Contains(got, []byte("https://:9443 {")) {
		t.Fatal(*n, err)
	}
	if err = c.Toggle(t.Context(), base, apiID, false, nil); err != nil {
		t.Fatal(err)
	}
}

func TestStartLimitAndPolicyDiagnostics(t *testing.T) {
	for _, active := range []bool{true, false} {
		var calls []string
		err := reloadManagement(func(args ...string) error {
			calls = append(calls, args[0])
			if args[0] == "is-active" && !active {
				return errors.New("failed")
			}
			return nil
		})
		want := "is-active,reload-or-restart"
		if !active {
			want = "is-active,reset-failed,reload-or-restart"
		}
		if err != nil || strings.Join(calls, ",") != want {
			t.Fatal(err, calls)
		}
	}
	path := filepath.Join(t.TempDir(), "api.state")
	if e := os.WriteFile(path, nil, 0644); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	_, e := readManagement(path)
	for _, word := range []string{path, "root", "0600"} {
		if e == nil || !strings.Contains(e.Error(), word) {
			t.Fatal(e)
		}
	}
}
