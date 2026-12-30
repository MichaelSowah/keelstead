// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (h *setupHost) variables(t *testing.T, s site.Site) string {
	t.Helper()
	got, e := h.ManagementSettings(t.Context(), s.ID)
	must(t, e)
	var out []string
	for _, v := range got.Variables {
		text := v.Name
		if v.Value != nil {
			text += "=" + *v.Value
		}
		for word, is := range map[string]bool{" secret": v.Secret, " hidden": v.Hidden} {
			if is {
				text += word
			}
		}
		if v.Pending {
			text += " pending"
		}
		out = append(out, text)
	}
	return strings.Join(out, "\n")
}

func TestVisibleSettings(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	want := `APP_ENV=staging
APP_KEY secret
APP_URL=https://store.test:8443
LOG_CHANNEL=stderr
MAIL_PASSWORD secret
VIEW_COMPILED_PATH=/tmp/views`
	if got := h.variables(t, s); got != want {
		t.Fatal(got)
	}
	s = applyDeployment(t, h.SiteManager, s, "env-set", saving("EMPTY", "", false))
	in := saving("APP_ENV", "production", false)
	in.Mode = "replace"
	s = applyDeployment(t, h.SiteManager, s, "env-set", in)
	// A Setting can become a secret. Then nobody reads it any more.
	in = saving("LOG_CHANNEL", "private-channel", false)
	in.Mode, in.Kind = "replace", "secret"
	s = applyDeployment(t, h.SiteManager, s, "env-set", in)
	want = `APP_ENV=production pending
APP_KEY secret
APP_URL=https://store.test:8443
EMPTY= pending
LOG_CHANNEL secret pending
MAIL_PASSWORD secret
VIEW_COMPILED_PATH=/tmp/views`
	if got := h.variables(t, s); got != want {
		t.Fatal(got)
	}
	must(t, h.Lifecycle(t.Context(), s.Domain, "restart", 0))
	if got := h.variables(t, s); strings.Contains(got, "pending") {
		t.Fatal(got)
	}
	// Only this read shows it, never a list, a plan or the audit.
	list, e := h.ManagementList(t.Context(), "", 26)
	must(t, e)
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "env-unset", management.Selection{Name: "APP_ENV"})
	must(t, e)
	raw, e := json.Marshal([]any{list, p})
	must(t, e)
	if strings.Contains(string(raw), `"production"`) && strings.Contains(string(raw), "/tmp/views") {
		t.Fatal(string(raw))
	}
}

// Before this release the dashboard said that no saved value can be read.
func TestEarlierSettingsStayHidden(t *testing.T) {
	h := setupHostLab(t, 29)
	s := h.laravel(t)
	if got := h.variables(t, s); strings.Contains(got, "=") || !strings.Contains(got, "APP_ENV hidden") || !strings.Contains(got, "APP_KEY secret") || strings.Contains(got, "secret hidden") {
		t.Fatal(got)
	}
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.UpgradeDatabasesSchema(t.Context(), uuid.NewString())
	}))
	if got := h.variables(t, s); strings.Contains(got, "=") {
		t.Fatal(got)
	}
	in := saving("APP_ENV", "staging", false)
	in.Mode = "replace"
	s = applyDeployment(t, h.SiteManager, s, "env-set", in)
	if got := h.variables(t, s); !strings.Contains(got, "APP_ENV=staging") || strings.Count(got, "=") != 1 {
		t.Fatal(got)
	}
}

func TestVisibleSettingsPages(t *testing.T) {
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	batch := map[string]site.Setting{}
	for i := range 6 {
		batch[fmt.Sprintf("LONG_%d", i)] = site.Setting{Value: strings.Repeat("v", 16<<10), Visible: true}
	}
	_, e := h.ChangeSettings(s.Domain, batch)
	must(t, e)
	if got := h.variables(t, s); strings.Count(got, strings.Repeat("v", 16<<10)) != 6 {
		t.Fatal(len(got))
	}
}
