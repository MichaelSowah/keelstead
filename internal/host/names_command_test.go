// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
)

// The command line reviews and confirms like the dashboard, without the agent.
func TestNamesFromTheCommandLine(t *testing.T) {
	m, _, s := newNamesLab(t)
	ctx := t.Context()
	in := named("serve", "www.shop.test")
	p, err := m.ReviewNames(ctx, s.Domain, management.AddNames, in)
	must(t, err)
	var code agent.Refusal
	for _, plan := range []string{"", "wrong"} {
		if err = m.ConfirmNames(ctx, s.Domain, management.AddNames, in, plan); !errors.As(err, &code) || code != "stale_plan" {
			t.Fatal(err)
		}
	}
	other := named("redirect", "www.shop.test")
	if err = m.ConfirmNames(ctx, s.Domain, management.AddNames, other, p.Plan); !errors.As(err, &code) || code != "stale_plan" {
		t.Fatal(err)
	}
	must(t, m.ConfirmNames(ctx, s.Domain, management.AddNames, in, p.Plan))
	if err = m.ConfirmNames(ctx, s.Domain, management.AddNames, in, p.Plan); !errors.As(err, &code) || code != "name_taken" {
		t.Fatal(err)
	}
	cert := entered(t, "shop.test", "www.shop.test")
	p, err = m.ReviewNames(ctx, s.Domain, management.InstallCertificate, cert)
	must(t, err)
	// Another key than the reviewed one.
	if err = m.ConfirmNames(ctx, s.Domain, management.InstallCertificate, entered(t, "shop.test", "www.shop.test"), p.Plan); !errors.As(err, &code) || code != "stale_plan" {
		t.Fatal(err)
	}
	must(t, m.ConfirmNames(ctx, s.Domain, management.InstallCertificate, cert, p.Plan))
	move := named("", "www.shop.test")
	p, err = m.ReviewNames(ctx, s.Domain, management.ChangeMainName, move)
	must(t, err)
	must(t, m.ConfirmNames(ctx, s.Domain, management.ChangeMainName, move, p.Plan))
	rows, err := m.Names(ctx, "www.shop.test")
	must(t, err)
	if len(rows) != 2 || !rows[0].Main || rows[0].Name != "www.shop.test" || rows[1].Mode != "redirect" || rows[1].Source != "imported" {
		t.Fatalf("%+v", rows)
	}
}
