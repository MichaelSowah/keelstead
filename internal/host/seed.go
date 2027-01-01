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
	return m.seed(ctx, source, target, baseline, raw, confirm, false, false)
}

// seed makes a staging copy with the data of production. A full copy takes no
// rules, and only a queued request for a WordPress site can ask for one.
func (m SiteManager) seed(ctx context.Context, source, target, baseline string, raw []byte, confirm string, queued, full bool) (token string, err error) {
	if full && (!queued || raw != nil) {
		return "", errors.New("a full copy has no rules")
	}
	var rules database.Mask
	if !full {
		if rules, err = database.ParseMask(raw); err != nil {
			return
		}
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
		if full && prod.WordPress.Mode == "" {
			return errors.New("only a WordPress site has full copies")
		}
		if _, e = live.Site(target); !errors.Is(e, site.ErrMissing) {
			return errors.New("choose a new staging hostname")
		}
		if e = m.requireServices(); e != nil {
			return e
		}
		// A hard stop can have left unmasked data. Only one copy runs at a time.
		left, e := filepath.Glob(l.data + "/.seed-*")
		if e != nil {
			return e
		}
		for _, dir := range left {
			if e = os.RemoveAll(dir); e != nil {
				return e
			}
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
		key, e := os.ReadFile(l.key())
		if e != nil {
			return e
		}
		defer clear(key)
		stage, e := db.AllocateStaging(prod, target, baseline, key...)
		if e == nil {
			e = m.approveOwnImage(db, prod, &stage)
		}
		if e != nil {
			return e
		}
		var names []string
		for _, d := range prod.Databases() {
			names = append(names, d.Name)
		}
		for _, d := range prod.Databases() {
			sourceDDL, e := live.DatabasePassword(key, prod, d, true)
			if e != nil {
				return e
			}
			if !full {
				mask, e := rules.For(d.Name, names)
				if e != nil {
					return e
				}
				if e = serverOf(d).CheckMask(ctx, mask, d, sourceDDL); e != nil {
					return e
				}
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
		plan := fmt.Sprintf("%x", sha256.Sum256(data))
		if !queued && confirm != "" && confirm != plan {
			return errors.New("baseline, migration history or masking plan changed")
		}
		// Every database is read and checked before the first copy is made, and
		// for the preview too.
		dumps := make([]string, len(stage.Databases()))
		for i, d := range stage.Databases() {
			if dumps[i], e = dumpFor(ctx, prod.Databases()[i], d, tmp); e != nil {
				return e
			}
		}
		var folders []fullFolder
		if full {
			if folders, e = m.copyFolders(ctx, live, prod, tmp); e != nil {
				return e
			}
		}
		token = plan
		if !queued && confirm == "" {
			return nil
		}
		var begun []site.Database
		for i, d := range stage.Databases() {
			if queued {
				if e = live.RecordSeedIntent(d); e != nil {
					return closeDatabases(e, begun)
				}
			}
			begun = append(begun, d)
			if full {
				e = errors.Join(restoreDB(ctx, db, stage, d, dumps[i], key, copyOf(prod.Databases()[i], d)), os.Remove(dumps[i]))
			} else if mask, err := rules.For(d.Name, names); err != nil {
				e = err
			} else {
				e = seedDatabase(ctx, db, prod.Databases()[i], stage, d, dumps[i], key, mask)
			}
			if e != nil {
				return closeDatabases(e, begun)
			}
		}
		if e = errors.Join(m.copySettings(db, prod, &stage, key), m.placeCopies(db, stage, folders)); e != nil {
			return closeDatabases(e, begun)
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

// dumpFor reads a database and checks that the copy can have the same access.
func dumpFor(ctx context.Context, from, to site.Database, dir string) (string, error) {
	f, err := os.CreateTemp(dir, "seed-*.dump")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err = serverOf(from).Dump(ctx, from, f, new(time.Time), f); err != nil {
		return "", err
	}
	return f.Name(), serverOf(to).CheckRestore(ctx, to, f.Name(), copyOf(from, to))
}

// seedDatabase makes one copy and masks it. The unmasked file is removed before
// masking or publication, even if the restore failed.
func seedDatabase(ctx context.Context, db *inventory.Store, from site.Database, stage site.Site, to site.Database, dump string, key []byte, mask database.MaskRules) error {
	if err := errors.Join(restoreDB(ctx, db, stage, to, dump, key, copyOf(from, to)), os.Remove(dump)); err != nil {
		return err
	}
	ddl, err := db.DatabasePassword(key, stage, to, true)
	if err != nil {
		return err
	}
	return serverOf(to).Mask(ctx, mask, to, ddl)
}
