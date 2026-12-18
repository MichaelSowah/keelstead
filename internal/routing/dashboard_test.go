// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestDashboardOverlayUpgrade(t *testing.T) {
	for _, action := range []string{"upgrade", "disable"} {
		c, base, n := managementFixture(t)
		m := Management{ID: apiID}
		rendered := m.render(base)
		old := rendered.priorAPI.File
		if !bytes.Contains(old, []byte("handle_errors")) || !bytes.Contains(old, []byte("startsWith")) {
			t.Fatal("missing rc.1 overlay")
		}
		if err := os.WriteFile(c.policy, []byte(apiID), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c.path, old, 0644); err != nil {
			t.Fatal(err)
		}
		if action == "upgrade" {
			for range 2 {
				if err := c.Toggle(t.Context(), base, apiID, true, socketOK); err != nil {
					t.Fatal(err)
				}
			}
			got, err := os.ReadFile(c.path)
			if err != nil || *n != 1 || !bytes.Equal(got, rendered.File) {
				t.Fatal(err, *n)
			}
			for _, s := range []string{"style-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "handle_errors", "http.request.tls.server_name", "http.request.hostport", "respond 421"} {
				if !strings.Contains(string(got), s) {
					t.Fatal(s)
				}
			}
		}
		if err := c.Toggle(t.Context(), base, apiID, false, nil); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(c.path); err != nil || !bytes.Equal(got, base.File) {
			t.Fatal(err, "customer configuration changed")
		}
	}
}
