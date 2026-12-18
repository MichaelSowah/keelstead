// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// Replace only the one-off container with a SQL effect. No unique key
// or upsert can hide a second invocation of the migration.
type nodeSQL struct{ *nodeDocker }

func (d nodeSQL) Command(ctx context.Context, s site.Site, env site.Environment, args []string, _ io.Writer) (int, error) {
	if !env.Postgres || !slices.Contains(env.Values, "PGDATABASE="+s.Database.Physical()) || !slices.Contains(env.Values, "PGUSER="+s.Database.Role(true)) || s.Candidate.Image != nextNodeImage || !slices.Equal(args, []string{"node", "migrate.js"}) {
		return -1, errors.New("wrong migration binding")
	}
	if s.Isolated() {
		if err := s.VerifyIntegrations(env.Values); err != nil {
			return -1, err
		}
	}
	_, err := probeSQL(ctx, s, "CREATE TABLE IF NOT EXISTS changes(n integer); INSERT INTO changes VALUES(1)")
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func TestNodePostgresUpgrade(t *testing.T) {
	requireBackupLab(t)
	if _, err := os.Stat(postgres.HBAPath); os.IsNotExist(err) {
		t.Skip("requires disposable Ubuntu HBA layout")
	}
	ctx := t.Context()
	m, d, key := nodeHost(t)
	m.connect = func() (candidateEngine, error) { return nodeSQL{d}, nil }
	upgradeForNode(t, m, key)
	registerNode(t, m, stageSource)
	_, err := m.Database(ctx, stageSource, "orders", true)
	must(t, err)
	must(t, m.EnableUploads(stageSource))
	src := startNode(t, m, stageSource, "local")
	sql := func(s site.Site, query string) string {
		t.Helper()
		out, e := probeSQL(ctx, s, query)
		if e != nil {
			t.Fatal(e, out)
		}
		return out
	}
	dir, err := m.host.uploadDir(src, false, 65532)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "first"), []byte("1"), 0600))
	req := nodeStage(t, m, d)
	st, err := m.recorded(stageTarget)
	must(t, err)
	stageDir, err := m.host.uploadDir(st, false, 65532)
	must(t, err)
	if st.Database.ID == src.Database.ID || st.Database.Role(true) == src.Database.Role(true) || stageDir == dir || !st.Isolated() || !d.last.Isolated() {
		t.Fatal("shared staging resources")
	}
	if _, err = os.Stat(filepath.Join(stageDir, "first")); !os.IsNotExist(err) {
		t.Fatal("production file in staging", err)
	}
	if _, err = m.ChangeSettings(stageTarget, map[string]site.Setting{"PAYMENTS_ENABLED": {Value: "true"}}); err == nil {
		t.Fatal("staging accepted live payments")
	}
	commands := [][]string{{"node", "migrate.js"}}
	a, stop := labAgent(t, m)
	migration := agent.Request{Operation: "migrate", Domain: stageTarget, ExpectedRevision: 2, MigrationID: "add-changes", BackupConfirmed: true, Commands: commands}
	a.success(migration)
	a.success(migration)
	stop()
	if sql(st, "SELECT count(*) FROM changes") != "1" || sql(src, "SELECT to_regclass('changes') IS NULL") != "t" {
		t.Fatal("migration replayed or leaked into production")
	}
	r := queuedPromotion(previewPromotion(t, m, req))
	r.Schema, r.Commands = "expand", commands
	a, stop = labAgent(t, m)
	a.success(r)
	stop()
	checkNodeWorkers(t, m, d, 2, node26)
	if sql(src, "SELECT count(*) FROM changes") != "1" {
		t.Fatal("production migration count")
	}
	sql(src, "INSERT INTO changes VALUES(2)")
	must(t, os.WriteFile(filepath.Join(dir, "later"), []byte("2"), 0600))
	must(t, m.Rollback(ctx, stageSource, 2))
	checkNodeWorkers(t, m, d, 3, node24)
	const rows = "SELECT string_agg(n::text,',' ORDER BY n) FROM changes"
	if sql(src, rows) != "1,2" || sql(st, rows) != "1" || string(read(t, filepath.Join(dir, "later"))) != "2" {
		t.Fatal("lost post-promotion writes")
	}
	receipt, _, data := openBackup(t, m, key, stageSource)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	dst, _, identity := nodeHost(t)
	upgradeForNode(t, dst, identity)
	run := func(token string) (ImportPlan, error) {
		return dst.restoreSite(ctx, receipt.ID, path, "copy.test", token, bytes.NewReader(read(t, m.host.key())), site.Spec.ValidateRuntime)
	}
	p, err := run("")
	must(t, err)
	_, err = run(p.Confirmation)
	must(t, err)
	copySite, err := dst.recorded("copy.test")
	must(t, err)
	copyDir, err := dst.host.uploadDir(copySite, false, 65532)
	must(t, err)
	if copySite.Database.ID == src.Database.ID || copyDir == dir || !copySite.Isolated() || sql(copySite, rows) != "1,2" || string(read(t, filepath.Join(copyDir, "later"))) != "2" {
		t.Fatal("bad imported copy")
	}
	sql(copySite, "INSERT INTO changes VALUES(3)")
	must(t, os.WriteFile(filepath.Join(copyDir, "later"), []byte("3"), 0600))
	if sql(src, rows) != "1,2" || string(read(t, filepath.Join(dir, "later"))) != "2" {
		t.Fatal("copy modified original")
	}

	history, err := dst.Migrations("copy.test")
	must(t, err)
	if len(history) != 1 || history[0].Name != "add-changes" || history[0].Database != copySite.Database.ID || history[0].Image != nextNodeImage {
		t.Fatal("lost migration provenance", history)
	}

	// Vacate only the two databases and roles created in this disposable
	// cluster. Restore the production and staging copies into a fresh host.
	full, _, data := openBackup(t, m, key, "")
	must(t, os.WriteFile(path, data, 0600))
	for _, s := range []site.Site{src, st} {
		for _, args := range [][]string{{"dropdb", s.Database.Physical()}, {"dropuser", s.Database.Role(false)}, {"dropuser", s.Database.Role(true)}} {
			if out, e := exec.CommandContext(ctx, "/usr/sbin/runuser", append([]string{"-u", "postgres", "--"}, args...)...).CombinedOutput(); e != nil {
				t.Fatal(e, string(out))
			}
		}
	}
	restored, engine, _ := nodeHost(t)
	restore := func(token string) (RestorePlan, error) {
		return restored.restoreHost(ctx, full.ID, path, token, bytes.NewReader(read(t, m.host.key())), site.Spec.ValidateRuntime)
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, restored, 26)
	prod, err := restored.recorded(stageSource)
	must(t, err)
	preview, err := restored.recorded(stageTarget)
	must(t, err)
	prodDir, err := restored.host.uploadDir(prod, false, 65532)
	must(t, err)
	if !prod.Recovery || !preview.Recovery || prod.Active.Runtime != node24 || preview.Active.Runtime != node26 || len(engine.starts) != 0 || sql(prod, rows) != "1,2" || sql(preview, rows) != "1" || string(read(t, filepath.Join(prodDir, "later"))) != "2" {
		t.Fatal("whole-host restore lost isolation or data")
	}
}
