// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNewLogin(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	pass, l, err := NewLogin("https://shop.test:8443/", "ama <a@b>", "digest", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := `1800000060{"address":"https://shop.test:8443","user":"ama \u003ca@b\u003e","browser":"digest"}`; l.Value != want || l.Name != fmt.Sprintf("keelstead_login_%x", sha256.Sum256([]byte(pass))) {
		t.Fatalf("%+v", l)
	}
	if again, _, _ := NewLogin("https://shop.test:8443/", "ama", "digest", now); len(pass) != 43 || again == pass || strings.Contains(l.Name+l.Value, pass) {
		t.Fatal("not a random pass")
	}
	for _, wrong := range [][2]string{{"", "ama"}, {"https://shop.test", ""}} {
		if pass, _, err := NewLogin(wrong[0], wrong[1], "digest", now); err == nil || pass != "" {
			t.Error("made", wrong)
		}
	}
}
