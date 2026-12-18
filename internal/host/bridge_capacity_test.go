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
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type limitedBridgeDocker struct {
	*replicaDocker
	full    bool
	limited string
}

func (d *limitedBridgeDocker) CheckNewBridges(_ context.Context, n int) error {
	if d.full && n > 0 {
		return engine.ErrBridgePool
	}
	return nil
}
func (d *limitedBridgeDocker) CheckBridge(_ context.Context, s site.Site, ps []site.Process, extra int) error {
	if d.limited != "" && d.limited == s.Candidate.ID {
		n := 1 + extra
		for _, p := range ps {
			if p.Enabled {
				n++
			}
		}
		if n > 5 {
			return &engine.BridgeCapacityError{Bits: 29, Need: n, Available: 5}
		}
	}
	return nil
}

func TestBridgeBeforeReleaseIntent(t *testing.T) {
	ctx := t.Context()
	m, r, o := handoffFixture(t, 2)
	approved := previewPromotion(t, m, o)
	d := &limitedBridgeDocker{replicaDocker: r, full: true}
	m.connect = func() (candidateEngine, error) { return d, nil }
	before := read(t, m.host.database())
	history, err := m.BackupHistory()
	must(t, err)
	_, err = m.Promote(ctx, approved, io.Discard)
	if !errors.Is(err, engine.ErrBridgePool) {
		t.Fatal(err)
	}
	after, err := m.BackupHistory()
	must(t, err)
	if len(after) != len(history) {
		t.Fatal("promotion started safety backup")
	}
	image := stageRepo + "@sha256:" + strings.Repeat("d", 64)
	if _, err = m.Launch(ctx, stageSource, image, 1); !errors.Is(err, engine.ErrBridgePool) {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("exhausted pool changed inventory")
	}
	d.full = false
	c, err := m.Launch(ctx, stageSource, image, 1)
	must(t, err)
	d.limited = c.ID
	before = read(t, m.host.database())
	var size *engine.BridgeCapacityError
	if err = m.Activate(ctx, stageSource, c.ID, "local", 1); !errors.As(err, &size) || size.Need != 6 {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) || len(r.live) != 5 {
		t.Fatal("drained workers on refused activation")
	}
	d.limited = ""
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	before = read(t, m.host.database())
	d.full = true
	if err = m.Rollback(ctx, stageSource, 2); !errors.Is(err, engine.ErrBridgePool) {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal("refused rollback changed inventory")
	}
}

func TestBridgeBeforeRestoreAndResume(t *testing.T) {
	ctx := t.Context()
	m, _, key, s := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 5)))
	r, _, data := openBackup(t, m, key, "")
	target, d, _ := workerHost(t)
	target.connect = func() (candidateEngine, error) { return &limitedBridgeDocker{replicaDocker: d, full: true}, nil }
	path := filepath.Join(t.TempDir(), "backup.tar")
	must(t, os.WriteFile(path, data, 0600))
	before := read(t, target.host.database())
	_, err := target.Restore(ctx, r.ID, path, "", bytes.NewReader(read(t, m.host.key())))
	if !errors.Is(err, engine.ErrBridgePool) || !bytes.Equal(before, read(t, target.host.database())) {
		t.Fatal("restore", err)
	}
	restored, rt, _ := restoreWorkers(t, m, r.ID, data)
	cutoverWorkers(t, restored, s.ID+".restore.test")
	live, err := restored.recorded(workerDomain)
	must(t, err)
	restored.connect = func() (candidateEngine, error) {
		return &limitedBridgeDocker{replicaDocker: rt, limited: live.Active.ID}, nil
	}
	before = read(t, restored.host.database())
	var size *engine.BridgeCapacityError
	if err = restored.ResumeWorker(ctx, workerDomain, "mail"); !errors.As(err, &size) || size.Need != 6 {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, restored.host.database())) || len(rt.live) != 0 {
		t.Fatal("lost suspended definition or started a worker")
	}
}

func TestBridgeCountsMissingDesiredSlots(t *testing.T) {
	m, d, o := handoffFixture(t, 2)
	// Model an older build saving counts that could not all start.
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(stageSource)
		if err != nil {
			return err
		}
		ps, err := db.Processes(s)
		if err != nil {
			return err
		}
		for _, p := range ps {
			if p.Role == "worker" && p.Slot == 1 {
				if err = db.ResizeWorker(s, p, 30); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	before := read(t, m.host.database())
	_, err := m.Promote(t.Context(), o, io.Discard)
	var size *engine.BridgeCapacityError
	if !errors.As(err, &size) || size.Need != 62 || size.Available != 61 {
		t.Fatal(err)
	}
	if !bytes.Equal(before, read(t, m.host.database())) || len(d.live) != 5 {
		t.Fatal("changed existing release")
	}
}
