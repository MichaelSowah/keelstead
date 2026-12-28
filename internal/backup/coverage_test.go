// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

func TestCoverageV1(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	prefix := "sites/" + id + "/"
	m := Manifest{ID: "00000000-0000-4000-8000-000000000002", ServerID: "00000000-0000-4000-8000-000000000003", Scope: "host", Schema: 27, Started: time.Unix(1797609600, 0).UTC(),
		Environments: []Environment{{Retired: true, Site: site.Site{ID: id, ApplicationID: id, EnvironmentName: "production", Uploads: true, Spec: site.Spec{Type: "docker", Domain: "example.test"}}}},
		Entries: []Entry{
			{Name: "host/inventory.db", Size: 1024, SHA256: strings.Repeat("1", 64)},
			{Name: prefix + "records.json", Size: 512, SHA256: strings.Repeat("2", 64)},
			{Name: prefix + "uploads", Directory: true, Mode: 0700, UID: 65532, SHA256: strings.Repeat("3", 64)},
			{Name: prefix + "uploads/a\\b", Mode: 0600, Size: 8, UID: 65532, SHA256: strings.Repeat("4", 64)},
		}}
	c := CoverageV1{Format: 1, Schema: 27, Archive: m.ID, Server: m.ServerID, Inventory: "00000000-0000-4000-8000-000000000004", Started: m.Started.Format(time.RFC3339Nano), Targets: []TargetV1{{Environment: id, Retirement: "00000000-0000-4000-8000-000000000005", Archived: "2026-12-17 00:00:00"}}}
	if err := c.project(&m, m.Entries); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/coverage-v1.json")
	if err != nil || !bytes.Equal(got, bytes.TrimSpace(want)) {
		t.Fatalf("format 1 changed: %s", got)
	}
	slices.Reverse(m.Entries)
	if err = m.checkCoverage(got); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Entry){
		func(e *Entry) { e.Mode++ }, func(e *Entry) { e.UID++ }, func(e *Entry) { e.GID++ },
		func(e *Entry) { e.Name = prefix + "uploads/a/b" }, func(e *Entry) { e.SHA256 = strings.Repeat("0", 64) }, func(e *Entry) { e.Size++ }, func(e *Entry) { e.Directory = true },
	} {
		old := m.Entries[0]
		edit(&m.Entries[0])
		if m.checkCoverage(got) == nil {
			t.Fatal("accepted changed member")
		}
		m.Entries[0] = old
	}
	if m.checkCoverage(nil) == nil || m.checkCoverage(append(got, ' ')) == nil {
		t.Fatal("missing or noncanonical coverage")
	}
	m.Environments[0].Site.Type = "static"
	c.Targets[0].Static = []string{strings.Repeat("a", 64)}
	if err = c.project(&m, m.Entries); err != nil || !c.Targets[0].Incomplete {
		t.Fatal("uncovered static digest", err)
	}
	m.Environments[0].Site.Type, c.Targets[0].Static, c.Targets[0].Incomplete = "php", nil, false
	if err = c.project(&m, m.Entries); err != nil || c.Targets[0].Incomplete {
		t.Fatal(err)
	}
	m.Environments[0].Files = strings.Repeat("a", 64)
	if err = c.project(&m, m.Entries); err != nil || !c.Targets[0].Incomplete {
		t.Fatal("proof for files that the record does not name", err)
	}
}
