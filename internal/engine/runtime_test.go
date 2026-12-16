// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import "testing"

func TestPHPRuntime(t *testing.T) {
	info := []byte("FrankenPHP v1.14.1 PHP 8.4.28 Caddy v2.11")
	good := []byte(`["8.4.28",["Core","json","pdo_pgsql"]]`)
	missing := []byte(`["8.4.28",["Core","json"]]`)
	if _, err := phpRuntime(info, good, good, true); err != nil {
		t.Fatal(err)
	}
	for _, b := range [][]byte{missing, []byte(`["8.5.1",["Core","json","pdo_pgsql"]]`), nil} {
		if _, err := phpRuntime(info, good, b, true); err == nil {
			t.Fatal("invalid PHP runtime accepted")
		}
	}
	if _, err := phpRuntime([]byte("FrankenPHP v1.1.0 PHP 8.3.0"), good, good, false); err == nil {
		t.Fatal("unsupported PHP version")
	}
}
