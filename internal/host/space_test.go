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
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

func lowSpace(ctx context.Context) context.Context {
	return backup.WithCapacityProbe(ctx, func(string) (backup.Capacity, error) {
		return backup.Capacity{Total: 100 << 30, Available: 4 << 30}, nil
	})
}

type constrained struct{ SiteManager }

func (m constrained) Execute(ctx context.Context, j agent.Job, r agent.Request, begin func() bool) agent.Result {
	return m.SiteManager.Execute(lowSpace(ctx), j, r, begin)
}
func TestDoctorWarnsBeforeCapture(t *testing.T) {
	m, _ := backupFixture(t)
	e := m.backupHealthContext(lowSpace(t.Context()), time.Now()).Err
	if !errors.Is(e, ErrBackupWarning) || !strings.Contains(e.Error(), m.host.data) || !strings.Contains(e.Error(), "5369757696 bytes free") || !strings.Contains(e.Error(), "4294967296 available") {
		t.Fatal(e)
	}
}

func TestBackupReasonCodes(t *testing.T) {
	m, _ := backupFixture(t)
	for want, cause := range map[string]error{"cancelled": errYield, "stale_target": site.ErrMissing, "other": errors.New("private details"), "storage": backup.ErrSpace} {
		_, err := m.track("manual", "one.test", func() (Receipt, error) { return Receipt{}, cause })
		if !errors.Is(err, cause) {
			t.Fatal(err)
		}
		rows, err := m.BackupHistory()
		must(t, err)
		if rows[0].Reason != want {
			t.Fatal(rows)
		}
	}
}

func TestSpaceOnlyGuardsCaptures(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	ctx := lowSpace(t.Context())
	o = previewPromotion(t, m, o)
	if _, err := m.Promote(ctx, o, io.Discard); !errors.Is(err, backup.ErrSpace) {
		t.Fatal(err)
	}
	s, err := m.recorded(stageSource)
	must(t, err)
	if s.Revision != 1 {
		t.Fatal("promoted without backup")
	}
	c, err := m.Launch(ctx, stageSource, stageRepo+"@sha256:"+strings.Repeat("d", 64), 1)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	must(t, m.Rollback(ctx, stageSource, 2))
	must(t, m.Reconcile(ctx))
	key := read(t, m.host.key())
	q, err := agent.Open(filepath.Join(m.host.data, "queue.db"), key, constrained{m})
	must(t, err)
	defer q.Close()
	j, err := q.Submit(agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: stageSource, ExpectedRevision: 3})
	must(t, err)
	dir, err := os.MkdirTemp("/tmp", "ks-low-")
	must(t, err)
	defer os.RemoveAll(dir)
	client := agentLab{t, filepath.Join(dir, "agent.sock")}
	serve, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- q.Serve(serve, client.path) }()
	defer func() { cancel(); must(t, <-done) }()
	for range 500 {
		if _, err = agent.Call(client.path, agent.Message{Version: agent.Version, Action: "status"}); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	must(t, err)
	client.wait(j.ID, agent.Success)
	workers, _ := replicaFixture(t)
	must(t, workers.SetProcess(ctx, stageSource, groupRequest("imports", 1)))
}
func TestSpacePreservesVerifiedBackup(t *testing.T) {
	m, _ := backupFixture(t)
	_, err := m.Create(site.Spec{Domain: "one.test", Type: "static", Health: "/"})
	must(t, err)
	prior, err := m.Backup(t.Context(), "one.test", "test")
	must(t, err)
	for _, ctx := range []context.Context{lowSpace(t.Context()), backup.WithCapacityProbe(t.Context(), func(path string) (backup.Capacity, error) {
		if strings.Contains(path, ".capture-") {
			return backup.Capacity{}, os.ErrInvalid
		}
		return backup.Capacity{Total: 10 << 30, Available: 9 << 30}, nil
	})} {
		if _, err = m.Backup(ctx, "", "test"); !errors.Is(err, backup.ErrSpace) {
			t.Fatal(err)
		}
		_, err = m.VerifyBackup(prior.ID)
		must(t, err)
		sets, err := os.ReadDir(m.host.backups())
		must(t, err)
		if len(sets) != 1 || sets[0].Name() != prior.ID {
			t.Fatal(sets)
		}
		history, err := m.BackupHistory()
		must(t, err)
		if history[0].State != "failed" || history[0].Reason != "storage" {
			t.Fatal(history)
		}
	}
}
