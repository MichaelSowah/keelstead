// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"testing"

	"github.com/moby/moby/api/types/network"
)

func TestWildcardPortReservation(t *testing.T) {
	port := network.MustParsePort("80/tcp")
	for _, host := range []string{"", "x", "0", "18000", "18001"} {
		held, e := reserves(network.PortMap{port: {{HostPort: host}}}, 18000)
		if held != (host == "18000") || (e != nil) != (host == "" || host == "x" || host == "0") {
			t.Fatal(host, held, e)
		}
	}
}
