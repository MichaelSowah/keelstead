// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

func TestManagementWordPressLogin(t *testing.T) {
	x, _, s := wordpressSite(t, wordpress.Standard)
	refused := func(id, browser string, want error) {
		t.Helper()
		if pass, err := x.ManagementWordPressLogin(t.Context(), id, "", browser); pass != "" || !errors.Is(err, want) {
			t.Fatal(pass, err)
		}
	}
	pass := func(user, browser string) (v struct{ Address, User, Browser string }) {
		t.Helper()
		text, err := x.ManagementWordPressLogin(t.Context(), s.ID, user, browser)
		must(t, err)
		l := x.pg.wpLogin
		if len(text) != 43 || l.Name != fmt.Sprintf("%s%x", wordpress.LoginOption, sha256.Sum256([]byte(text))) || strings.Contains(l.Value, text) {
			t.Fatalf("%d %+v", len(text), l)
		}
		must(t, json.Unmarshal([]byte(l.Value[10:]), &v))
		return
	}
	if v := pass("", "digest"); v.Address != "https://shop.test:8443" || v.User != "ama" || v.Browser != "digest" {
		t.Fatalf("%+v", v)
	}
	if v := pass("kofi", "digest"); v.User != "kofi" {
		t.Fatalf("%+v", v)
	}
	refused(uuid.NewString(), "digest", site.ErrMissing)
	// Everybody can open a public site, so the pass must be for one browser.
	refused(s.ID, "", agent.Refusal("invalid"))
	// A pass that the site does not know of would only confuse.
	x.pg.down = errors.New("down")
	if pass, err := x.ManagementWordPressLogin(t.Context(), s.ID, "", "digest"); pass != "" || err == nil {
		t.Fatal(pass, err)
	}
	x.pg.down = nil
	must(t, x.Lifecycle(t.Context(), s.Domain, "stop", s.Revision))
	refused(s.ID, "digest", agent.Refusal("site_stopped"))
}

// Code from a project brings its own WordPress, which has no page for this.
func TestNoLoginToAProject(t *testing.T) {
	x := newDeployLab(t)
	if pass, err := x.ManagementWordPressLogin(t.Context(), x.now().ID, "", "digest"); pass != "" || !errors.Is(err, agent.Refusal("invalid")) {
		t.Fatal(pass, err)
	}
}
