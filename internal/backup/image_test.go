// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// The golden file is what v0.4.4 wrote for this site. Nothing about files may
// appear in the backup of a finished image.
func TestImageEnvironmentUnchanged(t *testing.T) {
	c := site.Candidate{ID: "33333333-3333-4333-8333-333333333333", Image: "registry.example.com/shop@sha256:aa", ImageID: "sha256:bb", ContainerID: "cc", Port: 40001, Config: 3, Runtime: "PHP 8.5", Folder: "public", Label: "1.4", Names: true,
		Serving: site.Serving{Port: 8080, Health: "/up", MemoryMiB: 512, GraceSeconds: 20}}
	d := site.Database{ID: "66666666-6666-4666-8666-666666666666", Name: "app", State: "complete"}
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	got, err := json.Marshal(Environment{Site: site.Site{ID: "22222222-2222-4222-8222-222222222222", ServerID: "11111111-1111-4111-8111-111111111111", ApplicationID: "22222222-2222-4222-8222-222222222222", EnvironmentName: "production", Mode: "public",
		Revision: 1, Config: 3, Uploads: true, Database: d, Active: c, Spec: site.Spec{Domain: "shop.example.org", Type: "php", Port: 8080, Health: "/up"}},
		Revisions: []Revision{{1, "public", c}}, Database: d.Physical(), AppRole: d.Role(false), MigrationRole: d.Role(true), PostgreSQLMajor: 16, DatabaseSnapshot: at,
		Databases: []DatabaseCopy{{ID: d.ID, Name: d.Name, Engine: site.PostgreSQL, Version: "16.10", Database: d.Physical(), Owner: d.Role(true), App: d.Role(false), Snapshot: at}}})
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/environment-v0.4.4.json")
	if err != nil || !bytes.Equal(got, bytes.TrimSpace(want)) {
		t.Fatalf("the backup of a finished image changed: %v\n%s", err, got)
	}
}
