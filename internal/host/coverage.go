// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
)

// Capture physical evidence before releasing this environment's reservation.
// Uncertain auxiliary resources preclude a proof, not a disaster recovery copy.
func (l layout) coverageTarget(ctx context.Context, db *inventory.Store, env backup.Environment) (backup.TargetV1, error) {
	s := env.Site
	a, digests, err := db.RetirementBinding(ctx, s.ID)
	if err != nil {
		return backup.TargetV1{}, err
	}
	t := backup.TargetV1{Environment: s.ID, Archived: a.Archived, Retirement: a.Job, Static: digests}
	if l == production {
		var p PurgePreview
		p.RetiredSite = a
		if s.Direct() {
			p.Static = make(inventory.StaticIndexes)
			for _, rev := range env.Revisions {
				if env.WithoutFiles(s.Bundle(rev.Release)) {
					continue
				}
				if p.Static.Add(s.Spec, rev.Release) != nil {
					t.Incomplete = true
				}
			}
			if p.Removed, err = db.RemovedFiles(ctx, s); err != nil {
				return backup.TargetV1{}, err
			}
			if p.inspectStatic(ctx, l.publicRoot()) != nil {
				t.Incomplete = true
			}
		}
		if err = p.schedule(ctx, retirementReaders{etc: "/etc", stopped: func(context.Context, string, bool) error { return nil }}); err != nil {
			t.Incomplete = true
		} else {
			t.Timer, t.Service = p.timer, p.service
		}
	}
	if d := s.Database; d.ID != "" && !d.MySQL() {
		if snap := captureSnapshot(ctx); snap != nil {
			t.HBABlock = postgres.RetiredBlock(snap.hba, d)
		}
		if info, e := postgres.InspectRetired(ctx, d); e == nil {
			t.DatabaseOID, t.AppOID, t.DDLOID = info.Database, info.App, info.DDL
		}
	}
	return t, ctx.Err()
}

func archiveProof(m *backup.Manifest, r Receipt, t backup.TargetV1, digest string) inventory.CoverageProof {
	return inventory.CoverageProof{
		Server: m.ServerID, Inventory: m.Coverage.Inventory, Archive: r.ID,
		Environment: t.Environment, Retirement: t.Retirement,
		Completed:  r.Completed.UTC().Format(time.RFC3339Nano),
		KeyVersion: m.KeyVersion, Size: r.Size, Ciphertext: r.SHA256,
		Coverage: digest, Fingerprint: t.Fingerprint(),
	}
}

// Called under the writer only after verified ciphertext publication. A
// failed insert never turns an incomplete set into evidence by inference.
func (l layout) recordArchiveCoverage(ctx context.Context, m *backup.Manifest, r Receipt) error {
	if m.Coverage == nil {
		return nil
	}
	digest := m.Coverage.Digest()
	var proofs []inventory.CoverageProof
	for _, t := range m.Coverage.Targets {
		if !t.Incomplete {
			proofs = append(proofs, archiveProof(m, r, t, digest))
		}
	}
	if len(proofs) == 0 {
		return nil
	}
	db, err := inventory.Open(l.database(), false)
	if err != nil {
		return err
	}
	defer db.Close()
	path := l.keyPath(m.KeyVersion)
	if err = private(path, false); err != nil {
		return err
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	defer clear(key)
	if proof, e := db.Secret(key, inventory.Proof(r.ServerID)); e != nil || string(proof) != r.ServerID {
		return errors.New("cannot authenticate coverage key")
	}
	return db.RecordCoverage(ctx, key, proofs)
}

func checkCoverageSource(db *inventory.Store, b backup.Manifest) error {
	if b.Schema < inventory.PurgeSchemaVersion {
		return nil
	}
	id, err := db.InventoryID()
	if err != nil || b.Coverage == nil || b.Coverage.Inventory != id {
		return errors.New("coverage inventory mismatch")
	}
	for _, t := range b.Coverage.Targets {
		a, digests, err := db.RetirementBinding(context.Background(), t.Environment)
		if err != nil || t.Retirement != a.Job || t.Archived != a.Archived || !slices.Equal(t.Static, digests) {
			return errors.New("coverage retirement mismatch")
		}
	}
	return nil
}
