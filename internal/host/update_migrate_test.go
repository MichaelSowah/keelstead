// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const secondDigest = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

func migrating() management.Selection {
	return management.Selection{Digest: secondDigest, Label: "2.0", Backup: true, Migrate: true}
}

// migrationLab has an online Laravel site whose tables hold data.
func migrationLab(t *testing.T) (*setupHost, site.Site) {
	t.Helper()
	h := setupHostLab(t, 29)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	h.pg.tables, h.docker.migrations = true, 0
	return h, h.online(t, id)
}

func (h *setupHost) update(t *testing.T, s site.Site, in management.Selection) (agent.Job, agent.Result) {
	t.Helper()
	j, r := reviewDeployment(t, h.SiteManager, s, "update", in)
	out := h.Execute(t.Context(), j, r, func() bool { return true })
	if again := h.Recover(j); again != out {
		t.Fatal(out, again)
	}
	return j, out
}

func (h *setupHost) page(t *testing.T, id, state, code string) string {
	t.Helper()
	stages, next, _, e := h.ManagementUpdate(t.Context(), id, migrating(), state, code)
	must(t, e)
	return stageLine(stages) + " > " + next
}

// closed checks that nothing keeps the site from its next change.
func (h *setupHost) closed(t *testing.T, revision int64) site.Site {
	t.Helper()
	s, e := h.recorded("store.test")
	must(t, e)
	if s.Revision != revision || s.Candidate.Open() {
		t.Fatalf("%+v", s)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		c, e := db.OpenChange(s.ID)
		if c.ID != "" {
			t.Fatal("still open", c)
		}
		return errors.Join(e, requireSettled(db))
	}))
	return s
}

func TestUpdateMigrates(t *testing.T) {
	h, s := migrationLab(t)
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", migrating())
	must(t, e)
	if !p.Migrate || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	j, r := reviewDeployment(t, h.SiteManager, s, "update", migrating())
	if got := h.page(t, j.ID, "queued", ""); got != "backup pending, download pending, test pending, migrate pending, switch pending > " {
		t.Fatal(got)
	}
	h.docker.migrated = func() error {
		// Both the backup and the private check come first.
		now, e := h.recorded(s.Domain)
		must(t, e)
		if list := attemptsOf(t, h.SiteManager, j.ID); len(list) != 1 || list[0].State != "complete" || now.Revision != 1 || now.Candidate.Step != "ready" {
			t.Fatal(list, now.Revision, now.Candidate)
		}
		if got := h.page(t, j.ID, "background", ""); got != "backup done, download done, test done, migrate running, switch pending > " {
			t.Fatal(got)
		}
		return nil
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || h.Recover(j) != out {
		t.Fatal(out)
	}
	s = h.closed(t, 2)
	if h.docker.migrations != 1 || strings.Join(h.docker.args, " ") != "php artisan migrate --force" || s.Active.Label != "2.0" || !s.Active.Names || !strings.HasSuffix(s.Active.Image, secondDigest) {
		t.Fatal(h.docker.migrations, h.docker.args, s.Active)
	}
	if ddl := envValue(t, h.docker.command, "DB_USERNAME"); ddl != s.Database.Role(true) {
		t.Fatal("migration user", ddl)
	}
	if got := h.page(t, j.ID, agent.Success, ""); got != "backup done, download done, test done, migrate done, switch done > " {
		t.Fatal(got)
	}
	history, e := h.Migrations(s.Domain)
	must(t, e)
	if len(history) != 2 || !strings.HasSuffix(history[0].Image, secondDigest) || history[0].Step != "exit-0" {
		t.Fatal(history)
	}
	// Without the choice there is no migration, no password and no plan.
	if _, out := h.update(t, s, management.Selection{Digest: updateDigest, Label: "1.1"}); out.State != agent.Success || h.docker.migrations != 1 {
		t.Fatal(out)
	}
	if s = h.closed(t, 3); s.Active.Label != "1.1" {
		t.Fatal(s.Active)
	}
	if _, out := h.update(t, s, management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	// An old label never stays on another version.
	if s = h.closed(t, 4); s.Active.Label != "" || !s.Active.Names {
		t.Fatal(s.Active)
	}
}

func TestUpdateMigrationRefusals(t *testing.T) {
	m, _, _, s := updateLab(t)
	for _, in := range []management.Selection{{Digest: updateDigest, Label: "2.0"}, {Digest: updateDigest, Backup: true, Migrate: true}} {
		if _, _, e := m.ManagementDeployment(t.Context(), s.ID, "update", in); !errors.Is(e, agent.Refusal("setup_upgrade")) {
			t.Fatal(in, e)
		}
	}
	// Only a site with its own finished database has something to migrate.
	h := setupHostLab(t, 29)
	form := laravelForm()
	form.Database, form.Migrate = false, false
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	if _, _, e := h.ManagementDeployment(t.Context(), id, "update", migrating()); !errors.Is(e, agent.Refusal("invalid")) {
		t.Fatal(e)
	}
}

// A failed migration never reaches visitors, and its release cannot be
// put online afterwards by mistake.
func TestUpdateMigrationFails(t *testing.T) {
	h, s := migrationLab(t)
	h.docker.migrated = func() error { return errors.New("syntax error") }
	j, out := h.update(t, s, migrating())
	if out != (agent.Result{State: agent.Failed, Info: "migration_failed"}) {
		t.Fatal(out)
	}
	s = h.closed(t, 1)
	if got := h.page(t, j.ID, out.State, out.Info); got != "backup done, download done, test done, migrate failed migration_failed, switch skipped > deploy" {
		t.Fatal(got)
	}
	receipt, e := h.ManagementSafety(t.Context(), j.ID)
	must(t, e)
	if list := attemptsOf(t, h.SiteManager, j.ID); len(list) != 1 || receipt == "" || receipt != list[0].Archive {
		t.Fatal(receipt, list)
	}
	h.docker.migrated = nil
	if _, out = h.update(t, s, migrating()); out.State != agent.Success {
		t.Fatal(out)
	}
	h.closed(t, 2)
}

// After a finished migration only the switch is left to repeat.
func TestUpdateMigratedNotSwitched(t *testing.T) {
	h, s := migrationLab(t)
	routes := &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true}
	h.router = routes
	j, out := h.update(t, s, migrating())
	if out.Info != "ready_to_continue" || out.State != agent.Failed {
		t.Fatal(out)
	}
	if got := h.page(t, j.ID, out.State, out.Info); got != "backup done, download done, test done, migrate done, switch failed ready_to_continue > continue" {
		t.Fatal(got)
	}
	routes.broken = false
	s, e := h.recorded(s.Domain)
	must(t, e)
	applyDeployment(t, h.SiteManager, s, "activate", management.Selection{Candidate: s.Candidate.ID, Visibility: s.Mode})
	if s = h.closed(t, 2); h.docker.migrations != 1 || s.Active.Label != "2.0" {
		t.Fatal(h.docker.migrations, s.Active)
	}
}

func TestUpdateMigrationCrash(t *testing.T) {
	die := func() error { panic("killed") }
	for name, tc := range map[string]struct {
		arm        func(*setupHost)
		info, page string
	}{
		"during the backup":    {func(h *setupHost) { h.pg.dump = die }, inventory.UpdateNotSwitched, "backup failed ready_to_continue"},
		"during the check":     {func(h *setupHost) { h.docker.pull = die }, inventory.UpdateNotSwitched, "backup done"},
		"during the question":  {func(h *setupHost) { h.docker.say = func(string) (string, int) { panic("killed") } }, "migration_failed", "backup done, download done, test done, migrate failed migration_failed, switch skipped > deploy"},
		"during the migration": {func(h *setupHost) { h.docker.migrated = die }, "migration_failed", "backup done, download done, test done, migrate failed migration_failed, switch skipped > deploy"},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := migrationLab(t)
			tc.arm(h)
			j, r := reviewDeployment(t, h.SiteManager, s, "update", migrating())
			func() {
				defer func() {
					if recover() != "killed" {
						t.Fatal("not killed")
					}
				}()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			h.pg.dump, h.docker.pull, h.docker.say, h.docker.migrated = nil, nil, nil, nil
			out := h.Recover(j)
			if out != (agent.Result{State: agent.Failed, Info: tc.info}) || h.Recover(j) != out {
				t.Fatal(out)
			}
			if got := h.page(t, j.ID, out.State, out.Info); strings.Contains(tc.page, ">") && got != tc.page || !strings.HasSuffix(got, "> deploy") {
				t.Fatal(got)
			}
			if _, out = h.update(t, h.closed(t, 1), migrating()); out.State != agent.Success {
				t.Fatal(out)
			}
			h.closed(t, 2)
		})
	}
}

func labSQL(t *testing.T, m SiteManager, query string) {
	t.Helper()
	db, e := sql.Open("sqlite", m.host.database())
	must(t, e)
	defer db.Close()
	_, e = db.Exec(query)
	must(t, e)
}

// An existing site keeps the variables it has.
func TestUpdateKeepsVariables(t *testing.T) {
	h, s := migrationLab(t)
	labSQL(t, h.SiteManager, "DELETE FROM release_details")
	if _, out := h.update(t, s, management.Selection{Digest: secondDigest}); out.State != agent.Success || envValue(t, h.docker.env, "DB_HOST") != "" {
		t.Fatal(out)
	}
	if s = h.closed(t, 2); s.Active.Names {
		t.Fatal("new names without a decision")
	}
}

// A rollback of the same site asks for the host after the private check. The
// release never saw its migration, so it must not wait for someone to use it.
func TestUpdateYieldsBeforeMigration(t *testing.T) {
	h, s := migrationLab(t)
	h.docker.pull = func() error {
		live, e := filepath.Glob(filepath.Join(h.host.data, ".admission", "*.active"))
		if e != nil || len(live) != 1 {
			t.Fatal(live, e)
		}
		f, e := os.OpenFile(live[0], os.O_WRONLY, 0)
		must(t, e)
		_, e = f.WriteAt([]byte{1}, 0)
		return errors.Join(e, f.Close())
	}
	_, out := h.update(t, s, migrating())
	if out.State != agent.Cancelled || h.docker.migrations != 0 {
		t.Fatal(out, h.docker.migrations)
	}
	h.closed(t, 1)
}

// One site has one plan at a time, so the review says so before the password.
func TestUpdateMigrationDuringSetup(t *testing.T) {
	h := setupHostLab(t, 29)
	h.docker.process = func() error { return errors.New("no worker") }
	id := uuid.NewString()
	h.run(t, id, "setup", laravelForm())
	h.docker.process, h.pg.tables = nil, true
	s, e := h.recorded("store.test")
	must(t, e)
	if _, _, e = h.ManagementDeployment(t.Context(), id, "update", migrating()); !errors.Is(e, agent.Refusal("setup_pending")) {
		t.Fatal(e)
	}
	// An update without migrations can still replace the image that stopped it.
	if _, out := h.update(t, s, management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if _, out := h.run(t, id, "setup-continue", nil); out.State != agent.Success {
		t.Fatal(out)
	}
	if _, _, e = h.ManagementDeployment(t.Context(), id, "update", migrating()); e != nil {
		t.Fatal(e)
	}
}
