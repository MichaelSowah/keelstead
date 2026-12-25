// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Work on a consistent inventory copy while holding the inventory lock.
// An incomplete data import must never be addressable by applications.
func scratchInventory(ctx context.Context, db *inventory.Store, tmp string) (*inventory.Store, string, error) {
	path := filepath.Join(tmp, ".import.db")
	if err := db.Snapshot(ctx, path); err != nil {
		return nil, "", err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, "", err
	}
	scratch, err := inventory.Open(path, false)
	return scratch, path, err
}
func (l layout) publishInventory(ctx context.Context, live, db *inventory.Store, path string) error {
	if err := db.CheckSnapshot(); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}
	if err := live.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(path, l.database()); err != nil {
		return err
	}
	dir, err := os.Open(l.data)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func planImportDB(db *inventory.Store, s *site.Site, name string, key []byte) error {
	var err error
	s.Database, err = db.PlanDatabase(*s, name, key)
	if err != nil {
		return err
	}
	if err = db.FinishDatabase(*s); err != nil {
		return err
	}
	s.Database.State = "complete"
	s.Config = s.Database.Config
	return nil
}
func restoreDB(ctx context.Context, db *inventory.Store, s site.Site, path string, key []byte) error {
	app, err := db.Password(key, s, false)
	if err != nil {
		return err
	}
	ddl, err := db.Password(key, s, true)
	if err != nil {
		return err
	}
	return postgres.Restore(ctx, s.Database, path, app, ddl, false)
}

type ImportPlan struct {
	Source, Target, Confirmation, Image string
	Stopped                             bool
	Revision                            int64
}

func (m SiteManager) RestoreSite(ctx context.Context, id, path, domain, confirm string, in io.Reader) (plan ImportPlan, err error) {
	hidden := site.PreviewHost(domain)
	if err = site.CheckCustomerDomain(domain); err != nil && !hidden {
		return
	}
	if !backup.ValidID(id) || !filepath.IsAbs(path) || routing.CheckMode(domain, "local") != nil {
		return plan, errors.New("expected backup ID, absolute archive path and fresh .test domain")
	}
	if err = private(path, false); err != nil {
		return
	}
	old, err := io.ReadAll(io.LimitReader(in, 33))
	defer clear(old)
	if err != nil || len(old) != 32 {
		return plan, errors.New("expected source recovery key on stdin")
	}
	l := m.host
	err = m.inventoryContext(asCaller(ctx, exclusive), true, func(live *inventory.Store, h inventory.Server) error {
		if e := requireSettled(live); e != nil {
			return e
		}
		if _, e := live.Site(domain); !errors.Is(e, site.ErrMissing) {
			return errors.New("restore requires a new hostname")
		}
		tmp, e := os.MkdirTemp(l.data, ".site-restore-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		tmp, e = filepath.EvalSymlinks(tmp)
		if e != nil {
			return e
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		b, digest, e := backup.UnpackSite(ctx, f, id, tmp)
		if e != nil {
			return e
		}
		env := b.Environments[0]
		src := env.Site
		if src.Private != hidden {
			if src.Private {
				return errors.New("this site is private; restore it to an unused address such as " + site.NewPreviewHost())
			}
			return errors.New("only a private site can be restored to a preview address; choose a fresh .test domain")
		}
		if e = site.CheckCustomerDomain(src.Domain); e != nil && !(hidden && site.PreviewHost(src.Domain)) {
			return e
		}
		if src.Type == "node" {
			v, e := live.BackupSchema()
			if e != nil {
				return e
			}
			if v < inventory.NodeSchemaVersion {
				return inventory.ErrNodeSchema
			}
		}
		if e = src.Spec.Validate(); e != nil {
			return e
		}
		if b.OS != h.OS || b.Architecture != h.Architecture || src.Candidate.Open() || env.Retired || src.Recovery {
			return errors.New("incompatible source site or platform")
		}
		if src.Revision > 0 && env.Revisions[len(env.Revisions)-1].Release != src.Active {
			return errors.New("active deployment mismatch")
		}
		plan = ImportPlan{Source: src.Domain, Target: domain, Image: src.Active.Image, Stopped: src.Stopped, Revision: src.Revision,
			Confirmation: fmt.Sprintf("%x", sha256.Sum256([]byte("site-restore-v1/"+h.ID+"/"+digest+"/"+domain)))}
		if confirm != "" && confirm != plan.Confirmation {
			return errors.New("restore input or destination changed")
		}
		db, snapshot, e := scratchInventory(ctx, live, tmp)
		if e != nil {
			return e
		}
		defer db.Close()
		spec := src.Spec
		spec.Domain = domain
		register := db.Register
		if hidden {
			register = db.RegisterPrivate
		}
		s, e := register(h.ID, spec)
		if e != nil {
			return e
		}
		if e = db.Upgrade(); e != nil {
			return e
		}
		s, e = db.Site(domain)
		if e != nil {
			return e
		}
		key, e := os.ReadFile(l.key())
		if e != nil {
			return e
		}
		defer clear(key)
		if e = db.CheckSetupChoice(src); e != nil {
			return e
		}
		dump := filepath.Join(sitePayload(tmp, src), "postgres.dump")
		if src.Database.ID != "" {
			if src.Database.State != "complete" || env.PostgreSQLMajor != 16 || env.Database != src.Database.Physical() {
				return errors.New("invalid source database")
			}
			if e = planImportDB(db, &s, src.Database.Name, key); e != nil {
				return e
			}
			if e = postgres.CheckRestore(ctx, s.Database, dump); e != nil {
				return e
			}
		}
		if src.Repository != "" {
			if e = db.Authorize(s, src.Repository); e != nil {
				return e
			}
		}
		if src.MemoryMiB != 0 {
			if e = db.SetMemory(s, src.MemoryMiB); e != nil {
				return e
			}
		}
		raw, e := os.ReadFile(filepath.Join(sitePayload(tmp, src), "records.json"))
		if e != nil {
			return e
		}
		if e = db.ImportRecords(s, src, raw, old, key); e != nil {
			return e
		}
		if e = db.MarkRecovered(s, src, id); e != nil {
			return e
		}
		s, e = db.Site(domain)
		if e != nil {
			return e
		}
		if src.Uploads {
			if e = private(filepath.Join(sitePayload(tmp, src), "uploads"), true); e != nil {
				return e
			}
			if e = db.EnableUploads(s); e != nil {
				return e
			}
			s.Uploads = true
		}
		// Refuse before anything on this host changes.
		if e = checkFolderChoice(db, s, src.Active); e != nil {
			return e
		}
		if src.Revision > 0 {
			switch src.Type {
			case "static":
			case "proxy":
				if !strings.HasPrefix(src.Active.Origin.URL, "http://127.0.0.1:") {
					return errors.New("private proxy restore requires a loopback origin")
				}
				if e = db.ApproveOrigin(s, src.Active.Origin); e != nil {
					return e
				}
				if e = m.checkOrigin(ctx, db, s, src.Active); e != nil {
					return e
				}
			default:
				if e = m.checkBridgePool(ctx, 1); e != nil {
					return e
				}
				if e = s.Allows(src.Active.Image); e != nil {
					return e
				}
			}
			if digest := src.Bundle(src.Active); digest != "" {
				dir := filepath.Join(sitePayload(tmp, src), "static", digest, "public")
				if _, e = static.Publish(ctx, l.publicRoot(), s.ID, dir, bundleCheck(src, src.Active), confirm == ""); e != nil {
					return e
				}
			}
		}
		if _, e = db.VerifyKey(key, l.keyVersion()); e != nil {
			return e
		}
		if e = db.CheckSnapshot(); e != nil {
			return e
		}
		if confirm == "" {
			return nil
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if src.Uploads {
			if e = l.importUploads(tmp, s, src.ID, b.Entries); e != nil {
				return e
			}
		}
		if src.Database.ID != "" {
			if e = restoreDB(ctx, db, s, dump, key); e != nil {
				return e
			}
		}
		if e = l.publishInventory(ctx, live, db, snapshot); e != nil {
			return e
		}
		// From here normal candidate and route journals handle interruption.
		if src.Revision == 0 || src.Stopped {
			return nil
		}
		current, e := inventory.Open(l.database(), false)
		if e != nil {
			return e
		}
		defer current.Close()
		var docker candidateEngine
		if s.Direct() {
			s.Candidate, e = current.StageArtifact(s, src.Active)
		} else {
			if e = m.requireServices(); e != nil {
				return e
			}
			docker, e = m.connect()
			if e != nil {
				return e
			}
			defer docker.Close()
			s.Candidate, e = current.BeginRelease(s, src.Active.Release(), 0)
			if e == nil {
				s.Candidate, e = m.launch(ctx, current, docker, s, src.Active.Runtime)
			}
		}
		if e != nil {
			return fmt.Errorf("data imported, private deployment pending: %w", e)
		}
		return m.publish(ctx, current, s, "local", "site.activate", docker)
	})
	return
}
