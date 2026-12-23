// SPDX-License-Identifier: AGPL-3.0-only
package management

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCataloguePaths(t *testing.T) {
	for _, path := range []string{"server/retention?keep=2", "server/retention?keep=999&cursor=a", "server/catalogue?cursor=a", "server/backup-capacity", "environments/65a007df-14cd-426b-961b-571ecee94a70/catalogue"} {
		var req Request
		parseRead(httptest.NewRequest("GET", "/api/v1/"+path, nil), &req)
		if _, ok := req.CatalogueInput(); !ok {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"server/retention", "server/retention?keep=1", "server/retention?keep=1000", "server/retention?keep=02", "server/retention?keep=2&", "server/retention?keep=2&confirm=true", "server/catalogue?cursor=", "server/catalogue?cursor=a&cursor=b", "server/catalogue?cursor=" + strings.Repeat("x", 65), "server/backup-capacity?cursor=a", "environments/host/catalogue", "environments/../catalogue"} {
		var req Request
		parseRead(httptest.NewRequest("GET", "/api/v1/"+path, nil), &req)
		if req.Action != "" {
			t.Fatal(path)
		}
	}
}
