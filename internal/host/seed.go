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

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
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
	rules, err := database.ParseMask(raw)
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
		if prod.ServerID != h.ID || prod.Isolated() || prod.Database.State != "complete" || prod.Provisioning() || prod.Candidate.Open() {
			return errors.New("expected a settled production site with a managed database")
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
		var names []string
		for _, d := range prod.Databases() {
			names = append(names, d.Name)
		}
		for _, d := range prod.Databases() {
			sourceDDL, e := live.DatabasePassword(key, prod, d, true)
			if e != nil {
				return e
			}
			mask, e := rules.For(d.Name, names)
			if e != nil {
				return e
			}
			if e = serverOf(d).CheckMask(ctx, mask, d, sourceDDL); e != nil {
				return e
			}
			if e = planImportDB(db, &stage, d, key); e != nil {
				return e
			}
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
		var begun []site.Database
		for i, d := range stage.Databases() {
			started, e := seedDatabase(ctx, db, prod.Databases()[i], stage, d, tmp, key, func() error {
				if !queued {
					return nil
				}
				return live.RecordSeedIntent(d)
			}, func(ddl string) error {
				mask, e := rules.For(d.Name, names)
				if e != nil {
					return e
				}
				return serverOf(d).Mask(ctx, mask, d, ddl)
			})
			if started {
				begun = append(begun, d)
			}
			if e != nil {
				return closeDatabases(e, begun)
			}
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

// seedDatabase copies one database and masks it. It reports whether the copy
// was begun, because then its access has to end after a failure.
func seedDatabase(ctx context.Context, db *inventory.Store, from site.Database, stage site.Site, to site.Database, tmp string, key []byte, intent func() error, mask func(ddl string) error) (started bool, err error) {
	dump, err := os.OpenFile(filepath.Join(tmp, "seed.dump"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return false, err
	}
	// A successful restore no longer needs the unmasked archive. Remove it
	// before masking or publication, even if the restore failed.
	err = serverOf(from).Dump(ctx, from, dump, new(time.Time), dump)
	if err == nil {
		err = serverOf(to).CheckRestore(ctx, to, dump.Name(), copyOf(from, to))
	}
	if err == nil {
		err = intent()
	}
	if err == nil {
		started = true
		err = restoreDB(ctx, db, stage, to, dump.Name(), key, copyOf(from, to))
	}
	if err = errors.Join(err, dump.Close(), os.Remove(dump.Name())); err != nil {
		return started, err
	}
	ddl, err := db.DatabasePassword(key, stage, to, true)
	if err != nil {
		return started, err
	}
	return started, mask(ddl)
}
