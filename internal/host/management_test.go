// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func TestOffUnitStatus(t *testing.T) {
	for _, tc := range []struct {
		active, file string
		warn         bool
	}{
		{"active", "disabled", true}, {"active", "static", true}, {"inactive", "enabled", true},
		{"inactive", "enabled-runtime", true}, {"activating", "static", true}, {"inactive", "disabled", false},
		{"inactive", "static", false}, {"", "", true},
	} {
		err := offUnitStatus(socketUnit, "LoadState=loaded\nActiveState="+tc.active+"\nUnitFileState="+tc.file+"\n")
		if (err != nil) != tc.warn {
			t.Fatal(tc, err)
		}
	}
}

// Used at the interruption points of the route, lifecycle and one-off
// command tests. The caller then runs normal customer reconciliation.
func disableDuringRepair(t *testing.T, m SiteManager, file []byte, alternatives int) {
	t.Helper()
	must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
		if requireSettled(db) == nil {
			t.Fatal("expected pending operation")
		}
		err := disableRoutes(t.Context(), db, h, func(_ context.Context, base routing.Config, id string, on bool, _ func(context.Context) error, pending ...routing.Config) error {
			if id != h.ID || on || len(pending) != alternatives {
				t.Fatalf("wrong recovery options %v %d", on, len(pending))
			}
			for _, c := range append(pending, base) {
				if bytes.Equal(c.File, file) {
					return nil
				}
			}
			t.Fatal("did not recognize interrupted customer file")
			return nil
		})
		if requireSettled(db) == nil {
			t.Fatal("disable completed customer work")
		}
		return err
	}))
}

func TestRejectReservedDomainBeforeAdmission(t *testing.T) {
	const name = "KS-12345678-abcd-1234-9876-123456789012.Localhost."
	m := SiteManager{}
	_, create := m.Create(site.Spec{Domain: name})
	_, clone := m.CloneBaseline("source.test", name, 1, "")
	_, stage := m.AllocateStaging(t.Context(), "source.test", name, "")
	_, restore := m.RestoreSite(t.Context(), "", "", name, "", nil)
	for _, e := range []error{create, clone, stage, restore} {
		if e == nil || !strings.Contains(e.Error(), "reserved") {
			t.Fatal(e)
		}
	}
	for _, other := range []string{"ks-example.localhost", name + "example.com", "customer.test"} {
		must(t, site.CheckCustomerDomain(other))
	}
}

func TestWithdrawnDisableAdvice(t *testing.T) {
	e := checkEnabledSockets(func() error { return context.Canceled })
	if e == nil || !strings.Contains(e.Error(), "run keelstead api disable") {
		t.Fatal(e)
	}
	must(t, checkEnabledSockets(func() error { return nil }))
}

func TestLoginHealthAdvice(t *testing.T) {
	for _, test := range []struct {
		enabled, helper bool
		advice          string
	}{
		{false, true, "keelstead api enable"}, {true, false, "systemctl start keelstead-password.socket"}, {true, true, ""},
	} {
		path := t.TempDir() + "/queue.db"
		q, err := agent.Open(path, make([]byte, 32), nil)
		must(t, err)
		must(t, q.Close())
		db, err := sql.Open("sqlite", path)
		must(t, err)
		_, err = db.Exec("INSERT INTO accounts(id,role,all_sites,salt,verifier) VALUES('fixture','administrator',1,zeroblob(16),zeroblob(32)); UPDATE access SET enabled=?", test.enabled)
		must(t, err)
		must(t, db.Close())
		a, err := agent.OpenAdmin(path)
		must(t, err)
		var stopped error
		if !test.helper {
			stopped = context.Canceled
		}
		e := loginHealth(a, nil, stopped)
		if (e == nil) != (test.advice == "") || e != nil && !strings.Contains(e.Error(), test.advice) {
			t.Fatal(e)
		}
	}
}

// Caddy makes the certificate of a new address in the background after a
// reload. Until then it answers with a TLS internal error.
func TestEnableWaitsForCertificate(t *testing.T) {
	unready := errors.New("remote error: tls: internal error")
	synctest.Test(t, func(t *testing.T) {
		begun := time.Now()
		got, err := reachListener(t.Context(), func(context.Context) (string, error) {
			if time.Since(begun) < 3*time.Second {
				return "", unready
			}
			return "fingerprint", nil
		})
		must(t, err)
		if got != "fingerprint" || time.Since(begun) > 4*time.Second {
			t.Fatal(got, time.Since(begun))
		}
	})
	// A real conflict still ends, with its own reason.
	synctest.Test(t, func(t *testing.T) {
		begun := time.Now()
		_, err := reachListener(t.Context(), func(context.Context) (string, error) { return "", unready })
		if !errors.Is(err, unready) || time.Since(begun) < 9*time.Second || time.Since(begun) > 11*time.Second {
			t.Fatal(err, time.Since(begun))
		}
	})
	// Nobody waits for a command that was cancelled.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		begun := time.Now()
		_, err := reachListener(ctx, func(context.Context) (string, error) { return "", unready })
		if !errors.Is(err, unready) || time.Since(begun) != 0 {
			t.Fatal(err, time.Since(begun))
		}
	})
}
