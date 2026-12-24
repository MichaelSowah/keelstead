// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestImageReference(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	for in, want := range map[string]ImageReference{
		"ghcr.io/team/shop:1.0":                                {"ghcr.io/team/shop", "1.0", ""},
		"nginx:alpine":                                         {"docker.io/library/nginx", "alpine", ""},
		"team/shop:1.0":                                        {"docker.io/team/shop", "1.0", ""},
		"localhost:5000/shop:1.0":                              {"localhost:5000/shop", "1.0", ""},
		"ghcr.io/team/shop@" + d:                               {"ghcr.io/team/shop", "", d},
		"ghcr.io/team/shop:1.0@" + d:                           {"ghcr.io/team/shop", "1.0", d},
		"ghcr.io/team/shop":                                    {},
		"ghcr.io/Team/shop:1.0":                                {},
		"ghcr.io/team/shop:":                                   {},
		"https://ghcr.io/team/shop:1.0":                        {},
		"user:word@ghcr.io/team/shop:1.0":                      {},
		" ghcr.io/team/shop:1.0":                               {},
		"ghcr.io/team/shop@sha512:" + strings.Repeat("a", 128): {},
		strings.Repeat("a/", 200) + "b:1":                      {},
	} {
		got, err := ParseImage(in)
		if got != want || (err == nil) != (want.Repository != "") {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
}
