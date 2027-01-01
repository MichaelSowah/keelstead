// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	panelName    = "panel.example.com"
	panelPreview = "site-3f9a1c20." + panelName
)

func TestPanelAddress(t *testing.T) {
	ctx := t.Context()
	s, _, _ := serverFixture(t)
	key := hostKey(t, s)
	if p, err := s.Panel(ctx); err != nil || p.Domain != "" {
		t.Fatal(p, err)
	}
	if err := s.OpenPanel(ctx, panelName); !errors.Is(err, PanelUpgrade) {
		t.Fatal(err)
	}
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	if s.SavePanel(ctx, key, Panel{Domain: panelName}, nil) == nil {
		t.Fatal("protected an address that is not on")
	}
	workerCheck(t, s.OpenPanel(ctx, panelName))
	if err := s.OpenPanel(ctx, panelName); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	saved := func(want Panel, hash string) {
		t.Helper()
		got, err := s.Panel(ctx)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v %v", got, err)
		}
		secret, err := s.Secret(key, PanelScope())
		if hash == "" && err == nil || string(secret) != hash {
			t.Fatal(len(secret), err)
		}
	}
	saved(Panel{Domain: panelName, Networks: []string{}}, "")
	p := Panel{Domain: panelName, Username: "team", Networks: []string{"203.0.113.0/24", "2001:db8::/32"}}
	if s.SavePanel(ctx, key, p, nil) == nil {
		t.Fatal("a name without a password")
	}
	saved(Panel{Domain: panelName, Networks: []string{}}, "")
	workerCheck(t, s.SavePanel(ctx, key, p, []byte("the-hash")))
	saved(p, "the-hash")
	if bytes.Contains(fmt.Appendf(nil, "%s", inventoryRows(t, s.db).tables), []byte("the-hash")) {
		t.Fatal("not sealed")
	}
	// The name can change without the password, and the networks alone.
	p.Username, p.Networks = "crew", []string{}
	workerCheck(t, s.SavePanel(ctx, key, p, nil))
	saved(p, "the-hash")
	p.Username = ""
	workerCheck(t, s.SavePanel(ctx, key, p, nil))
	saved(p, "")
	p.Username = "team"
	workerCheck(t, s.SavePanel(ctx, key, p, []byte("another")))
	for range 2 {
		workerCheck(t, s.ClosePanel(ctx))
		saved(Panel{}, "")
	}
	workerCheck(t, s.OpenPanel(ctx, "other.example.com"))
}

// No site gets the name of the dashboard or of its previews, by any way.
func TestPanelKeepsItsNames(t *testing.T) {
	ctx := t.Context()
	s, item, _ := runningShop(t)
	toNewest(t, s)
	r := rows{t, s}
	workerCheck(t, s.OpenPanel(ctx, panelName))
	for name, want := range map[string]bool{panelName: true, "PANEL.example.com": true, panelPreview: true, "copy-" + item.ID + "." + panelName: true,
		"shop." + panelName: false, "site-3f9a1c20.example.com": false, "example.com": false} {
		if taken, err := s.DomainTaken(ctx, name); err != nil || taken != want {
			t.Error(name, taken, err)
		}
	}
	for _, name := range []string{panelName, panelPreview} {
		if _, err := s.Register(item.ServerID, site.Spec{Type: "static", Domain: name, Health: "/"}); !errors.Is(err, site.ErrConflict) {
			t.Error("registered", name, err)
		}
		for _, serves := range []bool{true, false} {
			route := &site.Route{Names: []site.Name{{Name: name, Serves: serves}}, Code: 301}
			if _, err := s.BeginRouteEdit(item, "site.names", route, nil); !errors.Is(err, site.ErrConflict) {
				t.Error("another name of a site", name, serves, err)
			}
		}
		wrong, _ := pair(t, item.Domain, name)
		if other, err := s.CoversOther(item, wrong.Covers); err != nil || !other {
			t.Error("a certificate", name, err)
		}
	}
	// A wildcard holds no name, because the address has a certificate of its own.
	wide, _ := pair(t, item.Domain, "*.example.com")
	if other, err := s.CoversOther(item, wide.Covers); err != nil || other {
		t.Error("a wildcard", err)
	}
	workerCheck(t, s.ClosePanel(ctx))
	if _, err := s.Register(item.ServerID, site.Spec{Type: "static", Domain: panelName, Health: "/"}); err != nil {
		t.Error("the name is not free again", err)
	}
	if r.count("panel_address") != 0 {
		t.Error("still there")
	}
}

// The dashboard gets no name that a site has, wants or holds in a certificate.
func TestPanelRefusesTakenNames(t *testing.T) {
	ctx := t.Context()
	s, item, key := runningShop(t)
	p, _ := pair(t, item.Domain, "listed.example.com")
	_, e := rows{t, s}.certified(item, key, p, item.Domain)
	workerCheck(t, s.CommitRouteEdit(e, nil))
	toNewest(t, s)
	r := rows{t, s}
	r.must(addName, item.ID, "www.example.com")
	r.must(addName, item.ID, "site-3f9a1c20.deep.example.com")
	for _, name := range []string{item.Domain, "www.example.com", "listed.example.com", "deep.example.com"} {
		if err := s.OpenPanel(ctx, name); !errors.Is(err, site.ErrConflict) {
			t.Error(name, err)
		}
	}
	if r.count("panel_address") != 0 {
		t.Error("a refusal left the address")
	}
	workerCheck(t, s.OpenPanel(ctx, panelName))
}

// toNewest takes an inventory 32 to the newest one.
func toNewest(t *testing.T, s *Store) {
	t.Helper()
	for _, up := range []func(context.Context, string) error{s.UpgradeFilesSchema, s.UpgradeCISchema, s.UpgradeProtectionSchema, s.UpgradeNodeFilesSchema,
		s.UpgradeStaticFilesSchema, s.UpgradeTypesSchema, s.UpgradeAppsSchema, s.UpgradeServerSchema} {
		workerCheck(t, up(t.Context(), uuid.NewString()))
	}
}
