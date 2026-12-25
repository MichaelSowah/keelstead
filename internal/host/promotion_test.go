// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func promotionFixture(t *testing.T, kind, runtime string) (SiteManager, *stageDocker, PromotionRequest) {
	t.Helper()
	m, d, b := stagingFixture(t, kind, runtime)
	must(t, m.Authorize(stageTarget, stageRepo))
	_, err := m.ChangeSettings(stageTarget, map[string]site.Setting{"STAGE_ONLY": {Value: "isolated"}})
	must(t, err)
	c, err := m.Launch(t.Context(), stageTarget, stageRepo+"@sha256:"+strings.Repeat("b", 64), 0)
	must(t, err)
	must(t, m.Activate(t.Context(), stageTarget, c.ID, "local", 0))
	return m, d, PromotionRequest{Stage: stageTarget, Production: stageSource, Baseline: b.ID, StageRevision: 1, Version: "test"}
}

func previewPromotion(t *testing.T, m SiteManager, o PromotionRequest) PromotionRequest {
	t.Helper()
	p, err := m.Promote(t.Context(), o, io.Discard)
	must(t, err)
	if len(p.Confirmation) != 64 {
		t.Fatal("missing preview")
	}
	o.Confirm = p.Confirmation
	if !p.Stage.Direct() {
		o.Schema = "unchanged"
	}
	return o
}

func TestPromoteContainers(t *testing.T) {
	for kind, runtime := range map[string]string{"php": "FrankenPHP v1.0.0 PHP 8.5.1 extensions Core,json,pdo_pgsql", "go": "go1.26.0", "docker": ""} {
		t.Run(kind, func(t *testing.T) {
			m, d, req := promotionFixture(t, kind, runtime)
			routes := m.router.(*testRoutes)
			routes.checks, routes.reloads = 0, 0
			o := previewPromotion(t, m, req)
			if routes.checks != 2 || routes.reloads != 0 {
				t.Fatalf("preview checked %d routes and reloaded %d times", routes.checks, routes.reloads)
			}
			routes.checks = 0
			if _, err := os.Stat(m.host.backups()); !os.IsNotExist(err) {
				t.Fatal("preview created a backup")
			}
			var out bytes.Buffer
			plan, err := m.Promote(t.Context(), o, &out)
			must(t, err)
			if routes.checks != 4 || routes.reloads != 0 {
				t.Fatalf("promotion checked %d routes and reloaded %d times", routes.checks, routes.reloads)
			}
			receipt, err := m.VerifyBackup(strings.TrimSpace(strings.TrimPrefix(out.String(), "Production backup: ")))
			must(t, err)
			live, err := m.recorded(stageSource)
			must(t, err)
			stage, err := m.recorded(stageTarget)
			must(t, err)
			if receipt.Scope != live.ID || live.Revision != 2 || live.Active.Image != stage.Active.Image || live.Active.ReleaseID != stage.Active.ReleaseID || live.Active.ID == stage.Active.ID || live.Active.Config != plan.Production.Config || !stage.Equal(plan.Stage) {
				t.Fatal("wrong release or environment")
			}
			if d.last.ID != live.ID || !slices.Contains(d.env.Values, "LIVE_ONLY=production-test") || slices.Contains(d.env.Values, "STAGE_ONLY=isolated") {
				t.Fatal("staging values crossed into production")
			}
			if _, err = m.Promote(t.Context(), o, io.Discard); err == nil {
				t.Fatal("replayed stale promotion")
			}
			must(t, m.Rollback(t.Context(), stageSource, 2))
			live, err = m.recorded(stageSource)
			must(t, err)
			if live.Active.Image != sourceImage || live.Revision != 3 {
				t.Fatal("rollback")
			}
			_, err = m.Backup(t.Context(), stageSource, "test")
			must(t, err)
		})
	}
}

func TestPromotionGuards(t *testing.T) {
	for _, test := range []string{"production hotfix", "staging change", "production settings", "staging settings", "wrong approval", "incompatible", "candidate", "backup failure", "runtime mismatch", "wrong baseline"} {
		t.Run(test, func(t *testing.T) {
			m, d, req := promotionFixture(t, "go", "go1.26.0")
			ctx := t.Context()
			o := previewPromotion(t, m, req)
			switch test {
			case "production hotfix", "staging change":
				target := stageSource
				if test == "staging change" {
					target = stageTarget
				}
				must(t, m.Lifecycle(ctx, target, "restart", 1))
			case "production settings", "staging settings":
				target := stageSource
				if test == "staging settings" {
					target = stageTarget
				}
				_, err := m.ChangeSettings(target, map[string]site.Setting{"EXTRA": {Value: "new"}})
				must(t, err)
			case "candidate":
				_, err := m.Launch(ctx, stageSource, sourceImage, 1)
				must(t, err)
			case "wrong approval":
				o.Confirm = strings.Repeat("0", 64)
			case "wrong baseline":
				o.Baseline = "unrelated"
			case "incompatible":
				o.Schema = "contract"
			case "backup failure":
				must(t, os.WriteFile(m.host.backups(), []byte("occupied"), 0600))
			case "runtime mismatch":
				d.runtime = "go1.26.1"
			}
			before := m.router.(*testRoutes).file
			pulls := d.pulls
			if _, err := m.Promote(ctx, o, io.Discard); err == nil {
				t.Fatal("promotion succeeded")
			}
			if !equal(before, m.router.(*testRoutes).file) {
				t.Fatal("changed live route")
			}
			if test != "runtime mismatch" {
				if d.pulls != pulls {
					t.Fatal("launched despite refusal")
				}
				if _, err := os.Stat(m.host.backups()); test != "backup failure" && !os.IsNotExist(err) {
					t.Fatal("backup before rejection")
				}
			}
		})
	}
}

type brokenSwitch struct {
	*testRoutes
	cancel context.CancelFunc
}

func (r *brokenSwitch) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	err := r.testRoutes.Install(ctx, from, to, recovering)
	if !recovering && r.cancel != nil {
		r.reject = r.cancel
		r.cancel = nil
	}
	return err
}

func TestPromoteStaticRecovery(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	_, err := m.Create(site.Spec{Domain: stageSource, Type: "static", Health: "/", SPA: true})
	must(t, err)
	src, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	deploy := func(name, body string, n int64) {
		must(t, os.WriteFile(src+"/index.html", []byte(body), 0600))
		c, err := m.Prepare(ctx, name, "static", src, n, false)
		must(t, err)
		must(t, m.Activate(ctx, name, c.ID, "local", n))
	}
	deploy(stageSource, "one", 0)
	b, err := m.CloneBaseline(stageSource, stageTarget, 1, "")
	must(t, err)
	st, err := m.AllocateStaging(ctx, stageSource, stageTarget, b.ID)
	must(t, err)
	must(t, m.Activate(ctx, stageTarget, st.Candidate.ID, "local", 0))
	deploy(stageTarget, "two", 1)
	req := PromotionRequest{Stage: stageTarget, Production: stageSource, Baseline: b.ID, StageRevision: 2, Version: "test"}
	o := previewPromotion(t, m, req)
	failed, cancel := context.WithCancel(ctx)
	defer cancel()
	r := &brokenSwitch{m.router.(*testRoutes), cancel}
	m.router = r
	before := r.file
	r.failRestore = true
	if _, err = m.Promote(failed, o, io.Discard); err == nil || equal(before, r.file) {
		t.Fatal("did not interrupt the switch", err)
	}
	r.failRestore = false
	must(t, m.Reconcile(ctx))
	prod, err := m.recorded(stageSource)
	must(t, err)
	if prod.Revision != 1 || !equal(before, r.file) {
		t.Fatal("failed to restore route")
	}
	if err = m.Activate(ctx, stageSource, prod.Candidate.ID, "local", 1); err == nil || !strings.Contains(err.Error(), "interrupted promotion") {
		t.Fatal("bypassed promotion", err)
	}
	must(t, m.Reconcile(ctx))
	r.reloads = 0
	o = previewPromotion(t, m, req)
	plan, err := m.Promote(ctx, o, io.Discard)
	must(t, err)
	prod, err = m.recorded(stageSource)
	must(t, err)
	if prod.Revision != 2 || prod.Active.Digest != plan.Stage.Active.Digest || !prod.SPA {
		t.Fatal("wrong snapshot")
	}
	stat := func(id string) os.FileInfo {
		f, err := os.Stat(filepath.Join(m.host.publicRoot(), id, prod.Active.Digest, "public/index.html"))
		must(t, err)
		return f
	}
	if os.SameFile(stat(st.ID), stat(prod.ID)) {
		t.Fatal("shared artifact")
	}
	must(t, m.Rollback(ctx, stageSource, 2))
	if r.reloads != 0 {
		t.Fatal("static promotion or rollback reloaded", r.reloads)
	}
}

func TestPromoteApprovedProxy(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	var status, hits atomic.Int32
	status.Store(200)
	old := testUpstream(t, &hits, &status, false)
	target := testUpstream(t, &hits, &status, false)
	preview := testUpstream(t, &hits, &status, true)
	const live = "production.example.org"
	_, err := m.Create(site.Spec{Domain: live, Type: "proxy", Health: "/ready"})
	must(t, err)
	deploy := func(name, url, mode string) {
		_, err := m.AuthorizeOrigin(ctx, name, url, name == stageTarget)
		must(t, err)
		c, err := m.Prepare(ctx, name, "proxy", url, 0, false)
		must(t, err)
		must(t, m.Activate(ctx, name, c.ID, mode, 0))
	}
	deploy(live, old, "public")
	b, err := m.CloneBaseline(live, stageTarget, 1, "")
	must(t, err)
	_, err = m.AllocateStaging(ctx, live, stageTarget, b.ID)
	must(t, err)
	deploy(stageTarget, preview, "local")
	req := PromotionRequest{Stage: stageTarget, Production: live, Baseline: b.ID, StageRevision: 1, Version: "test"}
	for _, url := range []string{"", preview, target} {
		req.Upstream = url
		if _, err = m.Promote(ctx, req, io.Discard); err == nil {
			t.Fatal("unapproved production target")
		}
	}
	routes := m.router.(*testRoutes)
	routes.reloads = 0
	_, err = m.AuthorizeOrigin(ctx, live, target, false)
	must(t, err)
	o := previewPromotion(t, m, req)
	_, err = m.Promote(ctx, o, io.Discard)
	must(t, err)
	prod, err := m.recorded(live)
	must(t, err)
	if prod.Active.Origin.URL != target || prod.Mode != "public" {
		t.Fatal("lost approved target or visibility")
	}
	must(t, m.Rollback(ctx, live, 2))
	if routes.reloads != 0 {
		t.Fatal("proxy promotion or rollback reloaded", routes.reloads)
	}
}

func TestPromotionRequiresTestedCommands(t *testing.T) {
	m, _, req := promotionFixture(t, "docker", "")
	ctx := t.Context()
	o := previewPromotion(t, m, req)
	o.Commands = [][]string{{"unapproved"}}
	if _, err := m.Promote(ctx, o, io.Discard); err == nil {
		t.Fatal("unapproved commands")
	}
}

type promotionLockCheck struct {
	*testRoutes
	data   string
	checks int
}

func (r *promotionLockCheck) Verify(ctx context.Context, s site.Site) error {
	f, err := lock(r.data)
	if err == nil {
		f.Close()
		return errors.New("writer unlocked during verification")
	}
	r.checks++
	return r.testRoutes.Verify(ctx, s)
}

func TestPromotionLockAndRecheck(t *testing.T) {
	m, _, req := promotionFixture(t, "go", "go1.26.0")
	r := &promotionLockCheck{testRoutes: m.router.(*testRoutes), data: m.host.data}
	m.router = r
	reviewed := previewPromotion(t, m, req)
	ctx := t.Context()
	// A different ready candidate, even if then discarded, invalidates approval.
	pending, err := m.Launch(ctx, stageTarget, sourceImage, 1)
	must(t, err)
	must(t, m.Discard(stageTarget, pending.ID))
	if _, err = m.Promote(ctx, reviewed, io.Discard); err == nil || !strings.Contains(err.Error(), "plan changed") {
		t.Fatal(err)
	}
	reviewed = previewPromotion(t, m, req)
	r.checks = 0
	_, err = m.Promote(ctx, reviewed, io.Discard)
	must(t, err)
	if r.checks != 5 {
		t.Fatal("did not check both routes before and after preparation and verify the final route", r.checks)
	}
}

func TestPromotionJournalAtomicity(t *testing.T) {
	m, _, req := promotionFixture(t, "docker", "")
	ctx := t.Context()
	plan, err := m.Promote(ctx, req, io.Discard)
	must(t, err)
	must(t, m.writeSite(stageSource, func(db *inventory.Store, prod site.Site) error {
		binding := inventory.Promotion{Stage: plan.Stage, BackupID: uuid.NewString(), Confirmation: plan.Confirmation, Schema: "unchanged"}
		binding.Stage.Active.ID = uuid.NewString()
		if _, err := db.BeginPromotion(prod, plan.Target, binding); err == nil {
			t.Fatal("accepted unrelated staging deployment")
		}
		current, err := db.Site(prod.Domain)
		if err != nil {
			return err
		}
		version, err := db.BackupSchema()
		if err != nil {
			return err
		}
		if !current.Equal(prod) || version != 18 {
			t.Fatal("failed promotion changed the schema or candidate")
		}
		return nil
	}))
	req.Confirm, req.Schema = plan.Confirmation, "unchanged"
	var out bytes.Buffer
	_, err = m.Promote(ctx, req, &out)
	must(t, err)
	backupID := strings.TrimSpace(strings.TrimPrefix(out.String(), "Production backup: "))
	must(t, m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		prod, err := db.Site(stageSource)
		if err != nil {
			return err
		}
		records, err := db.BackupRecords(ctx, prod)
		if err != nil {
			return err
		}
		if len(records["promotions"]) != 1 {
			t.Fatal("lost promotion history")
		}
		record := records["promotions"][0]
		if record["candidate_id"] != prod.Active.ID || record["stage_deployment"] != plan.Stage.Active.ID || record["baseline_id"] != req.Baseline || record["confirmation"] != req.Confirm || record["backup_id"] != backupID {
			t.Fatal("wrong promotion evidence")
		}
		return nil
	}))
}
