// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (h *setupHost) export(t *testing.T, ctx context.Context, s site.Site, name string) (agent.Job, agent.Result) {
	t.Helper()
	j, r := reviewDeployment(t, h.SiteManager, s, management.ExportDatabase, management.Selection{Database: name})
	return j, h.Execute(ctx, j, r, func() bool { return true })
}

func exportLab(t *testing.T) (*setupHost, site.Site, site.Database) {
	t.Helper()
	h := setupHostLab(t, 30)
	s := h.laravel(t)
	d := s.Databases()[0]
	h.pg.write(d, "a row")
	return h, s, d
}

func (h *setupHost) transfers(t *testing.T) (names []string) {
	t.Helper()
	list, e := os.ReadDir(h.host.transfers())
	must(t, e)
	for _, f := range list {
		names = append(names, f.Name())
	}
	return
}

func TestExportDatabase(t *testing.T) {
	h, s, d := exportLab(t)
	backups := h.archives(t)
	starts := len(h.docker.starts)
	j, out := h.export(t, t.Context(), s, d.Name)
	if out != (agent.Result{State: agent.Success, Info: d.Name}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	f, e := h.OpenExport(j.ID)
	must(t, e)
	defer f.Close()
	b, e := io.ReadAll(f)
	must(t, e)
	if string(b) != "SQL a row;" {
		t.Fatalf("%q", b)
	}
	must(t, private(h.host.transfers(), true))
	must(t, private(filepath.Join(h.host.transfers(), j.ID), false))
	// Nothing about the site changes, and no backup has it.
	now, e := h.recorded(s.Domain)
	must(t, e)
	if !now.Equal(s) || h.archives(t) != backups || len(h.docker.starts) != starts {
		t.Fatal("the export changed the site")
	}
	other := uuid.NewString()
	must(t, os.WriteFile(filepath.Join(h.host.transfers(), other), nil, 0600))
	must(t, h.SweepExports([]string{j.ID}))
	if got := h.transfers(t); len(got) != 1 || got[0] != j.ID {
		t.Fatal(got)
	}
	must(t, h.SweepExports(nil))
	if got := h.transfers(t); len(got) != 0 {
		t.Fatal(got)
	}
	for _, id := range []string{j.ID, "", "..", "../inventory.db"} {
		if f, e := h.OpenExport(id); e == nil {
			f.Close()
			t.Error("opened", id)
		}
	}
}

func TestSweepExportsBeforeTheFirst(t *testing.T) {
	h := setupHostLab(t, 30)
	must(t, h.SweepExports(nil))
	if _, e := os.Lstat(h.host.transfers()); !os.IsNotExist(e) {
		t.Fatal("made a folder", e)
	}
}

func TestExportReview(t *testing.T) {
	h, s, d := exportLab(t)
	refused := func(s site.Site, name string, want agent.Refusal) {
		t.Helper()
		_, _, e := h.ManagementDeployment(t.Context(), s.ID, management.ExportDatabase, management.Selection{Database: name})
		var code agent.Refusal
		if !errors.As(e, &code) || code != want {
			t.Errorf("%s: %v", name, e)
		}
	}
	refused(s, "missing", "not_found")
	h.pg.fail = func() error { return errors.New("down") }
	h.add(t, s, management.Selection{Name: "analytics"})
	h.pg.fail = nil
	s, e := h.recorded(s.Domain)
	must(t, e)
	refused(s, "analytics", "database_incomplete")
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, management.ExportDatabase, management.Selection{Database: d.Name})
	must(t, e)
	if p.Database != d.Name {
		t.Fatal(p.Database)
	}
}

func TestExportFailures(t *testing.T) {
	for name, v := range map[string]struct {
		during func(context.Context) error
		ctx    func(context.Context) context.Context
		want   agent.Result
	}{
		"server": {during: func(context.Context) error { return errors.New("secret details") }, want: agent.Result{State: agent.Failed, Info: "export_failed"}},
		"cut":    {during: func(context.Context) error { return database.ErrUnreadable }, want: agent.Result{State: agent.Failed, Info: "export_failed"}},
		"policy": {during: func(context.Context) error {
			return errors.Join(&database.Obstacle{Code: database.NeedsAccount, Object: "policy a\nb\x1b[0m on facts (shop_app)"})
		}, want: agent.Result{State: agent.Failed, Info: "export_needs_account: policy a b [0m on facts (shop_app)"}},
		"long": {during: func(context.Context) error {
			return &database.Obstacle{Code: database.OwnName, Object: "view " + strings.Repeat("é", 300)}
		}, want: agent.Result{State: agent.Failed, Info: "export_own_name: view " + strings.Repeat("é", 194) + "…"}},
		"storage": {ctx: lowSpace, want: agent.Result{State: agent.Failed, Info: "storage"}},
		"running": {during: func(context.Context) error { return database.ErrDumpCleanup }, want: interrupted},
	} {
		t.Run(name, func(t *testing.T) {
			h, s, d := exportLab(t)
			h.pg.export = v.during
			ctx := t.Context()
			if v.ctx != nil {
				ctx = v.ctx(ctx)
			}
			j, out := h.export(t, ctx, s, d.Name)
			if out != v.want || h.Recover(j) != out {
				t.Fatal(out, h.Recover(j))
			}
		})
	}
}

// Nobody waits for an export when a site has to go back.
func TestRollbackStopsExport(t *testing.T) {
	h, s, d := exportLab(t)
	urgent := make(chan error, 1)
	h.pg.export = func(ctx context.Context) error {
		go func() {
			may := context.WithValue(asCaller(t.Context(), emergency), preflightKey{}, func() error { return nil })
			g, e := waitLock(targets(may, s.Domain), h.host.data)
			if e == nil {
				e = g.Close()
			}
			urgent <- e
		}()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return errors.New("the rollback waits")
		}
	}
	j, out := h.export(t, t.Context(), s, d.Name)
	if out != (agent.Result{State: agent.Cancelled, Info: "export stopped"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	must(t, <-urgent)
}

// The agent deletes the file when its session ends. Then nobody can download
// the copy, so it is not finished.
func TestDeletedFileStopsExport(t *testing.T) {
	h, s, d := exportLab(t)
	h.pg.export = func(ctx context.Context) error {
		must(t, h.SweepExports(nil))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return errors.New("goes on for nobody")
		}
	}
	j, out := h.export(t, t.Context(), s, d.Name)
	if out != (agent.Result{State: agent.Cancelled, Info: "session ended"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	ticketsAt(t, h.host.data, 0)
}

// Work on other sites goes on, this site's waits.
func TestExportReservesItsSite(t *testing.T) {
	h, s, d := exportLab(t)
	h.pg.export = func(ctx context.Context) error {
		if keys, e := h.host.reservations(ctx); e != nil || !keys.overlap(ticketScope{Domains: []string{s.Domain}}) {
			t.Error("not reserved", keys, e)
		}
		g, e := waitLock(targets(asCaller(t.Context(), agentWriter), "other.test"), h.host.data)
		if e != nil {
			t.Error("another site waits:", e)
			return e
		}
		must(t, g.Close())
		if g, e = waitLock(targets(asCaller(t.Context(), agentWriter), s.Domain), h.host.data); !errors.Is(e, errReserved) {
			t.Error("the site can change meanwhile", e)
			if e == nil {
				g.Close()
			}
		}
		return nil
	}
	if _, out := h.export(t, t.Context(), s, d.Name); out.State != agent.Success {
		t.Fatal(out)
	}
	ticketsAt(t, h.host.data, 0)
}

func TestInterruptedExport(t *testing.T) {
	h, s, d := exportLab(t)
	j, r := reviewDeployment(t, h.SiteManager, s, management.ExportDatabase, management.Selection{Database: d.Name})
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.BeginRequest(r.ID, r.Operation, s.ID, j.Fingerprint)
	}))
	want := agent.Result{State: agent.Failed, Info: "export_failed"}
	if out := h.Recover(j); out != want || h.Recover(j) != want {
		t.Fatal(out)
	}
	if _, out := h.export(t, t.Context(), s, d.Name); out.State != agent.Success {
		t.Fatal("cannot try again", out)
	}
}
