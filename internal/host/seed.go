// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// SeedStage is separate from allocation. It never reuses an existing
// stage, publishes raw credentials, or copies uploads or application settings.
func (m SiteManager) SeedStage(ctx context.Context, source, target, baseline, maskPath, confirm string) (token string, err error) {
	if !filepath.IsAbs(maskPath) {
		return "", errors.New("expected an absolute JSON mask path")
	}
	if err = private(maskPath, false); err != nil {
		return
	}
	raw, err := os.ReadFile(maskPath)
	if err != nil {
		return
	}
	return m.seed(ctx, source, target, baseline, raw, confirm, false)
}

func (m SiteManager) seed(ctx context.Context, source, target, baseline string, raw []byte, confirm string, queued bool) (token string, err error) {
	rules, err := postgres.ParseMask(raw)
	if err != nil {
		return
	}
	l := m.host
	err = m.inventoryContext(asCaller(ctx, exclusive), true, func(live *inventory.Store, h inventory.Server) error {
		if e := requireSettled(live); e != nil {
			return e
		}
		prod, e := live.Site(source)
		if e != nil {
			return e
		}
		if prod.ServerID != h.ID || prod.Isolated() || prod.Database.State != "complete" || prod.Candidate.Open() {
			return errors.New("expected a settled production site with managed PostgreSQL")
		}
		if _, e = live.Site(target); !errors.Is(e, site.ErrMissing) {
			return errors.New("choose a new staging hostname")
		}
		if e = m.requireServices(); e != nil {
			return e
		}
		tmp, e := os.MkdirTemp(l.data, ".seed-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		db, path, e := scratchInventory(ctx, live, tmp)
		if e != nil {
			return e
		}
		defer db.Close()
		if queued {
			if e = db.BindSeedCopy(live.RequestID(), prod.ID); e != nil {
				return e
			}
		}
		stage, e := db.AllocateStaging(prod, target, baseline)
		if e != nil {
			return e
		}
		key, e := os.ReadFile(l.key())
		if e != nil {
			return e
		}
		defer clear(key)
		sourceDDL, e := live.Password(key, prod, true)
		if e != nil {
			return e
		}
		if e = rules.Check(ctx, prod.Database, sourceDDL); e != nil {
			return e
		}
		if e = planImportDB(db, &stage, prod.Database.Name, key); e != nil {
			return e
		}
		if e = db.CopyHistory(prod, stage); e != nil {
			return e
		}
		if e = db.CheckSnapshot(); e != nil {
			return e
		}
		history, e := live.Migrations(prod.ID)
		if e != nil {
			return e
		}
		data, e := json.Marshal([]any{"seed-v1", prod, history, target, baseline, rules})
		if e != nil {
			return e
		}
		token = fmt.Sprintf("%x", sha256.Sum256(data))
		if !queued && confirm == "" {
			return nil
		}
		if !queued && confirm != token {
			return errors.New("baseline, migration history or masking plan changed")
		}
		dump, e := os.OpenFile(filepath.Join(tmp, "seed.dump"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return e
		}
		defer dump.Close()
		if e = postgres.Dump(ctx, prod.Database, dump); e != nil {
			return e
		}
		if e = postgres.CheckRestore(ctx, stage.Database, dump.Name()); e != nil {
			return e
		}
		ddl, e := db.Password(key, stage, true)
		if e != nil {
			return e
		}
		if queued {
			if e = live.RecordSeedIntent(stage); e != nil {
				return e
			}
		}
		e = restoreDB(ctx, db, stage, dump.Name(), key)
		// A successful restore no longer needs the unmasked archive. Remove
		// it before masking or publication, even if the restore failed.
		e = errors.Join(e, dump.Close(), os.Remove(dump.Name()))
		if e == nil {
			e = rules.Apply(ctx, stage.Database, ddl)
		}
		if e != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return errors.Join(fmt.Errorf("unpublished database %s requires cleanup: %w", stage.Database.Physical(), e), postgres.Disable(cleanup, stage.Database))
		}
		if prod.Uploads {
			if e = m.ensureUploads(db, &stage, 65532); e != nil {
				return e
			}
		}
		if queued {
			if _, e = db.ReconcileMigrations(prod, stage); e != nil {
				return e
			}
			if e = db.RecordStageReady(stage); e != nil {
				return e
			}
			if e = db.FinishRequest("succeeded", "complete"); e != nil {
				return e
			}
		}
		return l.publishInventory(ctx, live, db, path)
	})
	return
}
