// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Read the on-disk version independently of the production Open guard.
func checkInventoryVersion(t *testing.T, m SiteManager, want int) {
	t.Helper()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	var got int
	must(t, db.QueryRow("PRAGMA user_version").Scan(&got))
	if got != want || got > inventory.SetupSchemaVersion {
		t.Fatalf("got inventory schema %d, expected %d", got, want)
	}
}

func TestProductionSchemaCeiling(t *testing.T) {
	ctx := t.Context()
	m, _, key, _ := workerSource(t)
	checkInventoryVersion(t, m, 16) // direct container deployment
	must(t, m.UpgradeWorkers(ctx))
	checkInventoryVersion(t, m, 25)
	a, stop := labAgent(t, m)
	a.success(agent.Request{Operation: "deploy", Domain: workerDomain, ExpectedRevision: 1, Image: stageRepo + "@sha256:" + strings.Repeat("c", 64), Mode: "public"})
	a.success(agent.Request{Operation: "backup"})
	stop()
	checkInventoryVersion(t, m, 25)

	r, _, data := openBackup(t, m, key, "")
	target, restore := restoreFixture(t, m, r.ID, data)
	checkInventoryVersion(t, target, inventory.SetupSchemaVersion) // new installation
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, target, 25)

	r, _, data = openBackup(t, m, key, workerDomain)
	dst, _, _ := workerHost(t)
	must(t, dst.UpgradeWorkers(ctx))
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	apply := func(token string) (ImportPlan, error) {
		return dst.RestoreSite(ctx, r.ID, path, "copy.test", token, bytes.NewReader(read(t, m.host.key())))
	}
	preview, err := apply("")
	must(t, err)
	_, err = apply(preview.Confirmation)
	must(t, err)
	checkInventoryVersion(t, dst, 25)
}

// Keep the inventory and member checksums intact. Only change the declared
// application type in the last tar member, after a successful verification.
func editManifest(t *testing.T, data []byte, edit func(*backup.Manifest)) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	r := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := r.Next()
		must(t, err)
		body, err := io.ReadAll(r)
		must(t, err)
		if h.Name == "manifest.json" {
			var manifest backup.Manifest
			must(t, json.Unmarshal(body, &manifest))
			edit(&manifest)
			body, err = json.Marshal(manifest)
			must(t, err)
			h.Size = int64(len(body))
		}
		must(t, w.WriteHeader(h))
		_, err = w.Write(body)
		must(t, err)
		if h.Name == "manifest.json" {
			break
		}
	}
	must(t, w.Close())
	return out.Bytes()
}

func TestNodeRefusedBelowSchema26(t *testing.T) {
	m, _, key, _ := workerSource(t)
	must(t, m.UpgradeWorkers(t.Context()))
	before := read(t, m.host.database())
	if _, err := m.Create(site.Spec{Type: "node", Domain: "app.test", Port: 8080, Health: "/"}); err == nil ||
		!strings.Contains(err.Error(), "keelstead inventory upgrade --to=26") || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("expected actionable refusal without inventory changes", err)
	}
	for _, scope := range []string{"", workerDomain} {
		r, _, plain := openBackup(t, m, key, scope)
		data := editManifest(t, plain, func(m *backup.Manifest) { m.Environments[0].Site.Type = "node" })
		dst, _, _ := workerHost(t)
		path := filepath.Join(t.TempDir(), "edited.tar")
		must(t, os.WriteFile(path, data, 0600))
		before := read(t, dst.host.database())
		for _, token := range []string{"", "untrusted"} {
			reader := bytes.NewReader(read(t, m.host.key()))
			var err error
			if scope == "" {
				_, err = dst.Restore(t.Context(), r.ID, path, token, reader)
			} else {
				_, err = dst.RestoreSite(t.Context(), r.ID, path, "copy.test", token, reader)
			}
			if err == nil || !strings.Contains(err.Error(), "invalid backup site specification") || !bytes.Equal(before, read(t, dst.host.database())) {
				t.Fatalf("scope %q unexpected refusal or modified destination: %v", scope, err)
			}
		}
	}
}
