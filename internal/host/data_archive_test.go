// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func TestDashboardArchive(t *testing.T) {
	m, _ := backupFixture(t)
	ctx := t.Context()
	s, e := m.Create(site.Spec{Domain: "archive.test", Type: "static", Health: "/"})
	must(t, e)
	run := func(id, op string, in management.Selection) (agent.Job, agent.Request, agent.Result, agent.ArchiveWork) {
		p, b, e := m.ManagementDeployment(ctx, id, op, in)
		must(t, e)
		j := agent.Job{ID: uuid.NewString(), Binding: b, Operation: op, Domain: p.Domain}
		r := agent.Request{ID: j.ID, Domain: p.Domain, Operation: op, PlanDigest: p.Plan, ExpectedRevision: p.Revision, Selection: &in}
		claimed := false
		out, work := m.ArchiveAction(ctx, j, r, func() bool { claimed = true; return true })
		if !claimed {
			t.Fatalf("%s not claimed: %+v", op, out)
		}
		return j, r, out, work
	}
	j, r, out, _ := run("", "host-backup", management.Selection{Mode: "local"})
	if out.State != agent.Success || !backup.ValidID(out.Info) {
		t.Fatal(out)
	}
	if got := m.RecoverArchive(j, r); got != out {
		t.Fatal(got)
	}
	_, e = m.VerifyBackup(out.Info)
	must(t, e)
	if _, _, e = m.ManagementDeployment(ctx, s.ID, "site-verify", management.Selection{Archive: out.Info}); e == nil {
		t.Fatal("host archive under site")
	}
	siteSet, e := m.Backup(ctx, s.Domain, "test")
	must(t, e)
	if _, _, e = m.ManagementDeployment(ctx, "", "host-verify", management.Selection{Archive: siteSet.ID}); e == nil {
		t.Fatal("site set under host")
	}
	for _, f := range []struct{ id, op, archive string }{{"", "host-verify", out.Info}, {s.ID, "site-verify", siteSet.ID}} {
		j, r, _, work := run(f.id, f.op, management.Selection{Archive: f.archive})
		if work == nil {
			t.Fatal("missing verifier")
		}
		dir := filepath.Join(m.host.backups(), f.archive)
		if pin, e := lock(dir); e == nil {
			pin.Close()
			t.Fatal("archive unpinned")
		}
		if got := m.RecoverArchive(j, r); got.State != agent.Review {
			t.Fatal(got)
		}
		got := work.Run(ctx, nil)
		work.Close()
		if got.State != agent.Success || got.Info != f.archive || m.RecoverArchive(j, r) != got {
			t.Fatal(got)
		}
		_, _, _, work = run(f.id, f.op, management.Selection{Archive: f.archive})
		c, cancel := context.WithCancel(ctx)
		cancel()
		got = work.Run(c, nil)
		work.Close()
		if got.State == agent.Success {
			t.Fatal("cancelled verification")
		}
		file, e := os.OpenFile(filepath.Join(dir, backup.Archive), os.O_WRONLY, 0)
		must(t, e)
		_, e = file.WriteAt([]byte("damaged"), 0)
		must(t, e)
		must(t, file.Close())
		_, _, _, work = run(f.id, f.op, management.Selection{Archive: f.archive})
		got = work.Run(ctx, nil)
		work.Close()
		if got.State != agent.Failed {
			t.Fatal(got)
		}
	}
}
