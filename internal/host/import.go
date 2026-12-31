// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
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

// importedSite has the ID of the site that a restore of one site makes. It is in
// the temporary folder of that restore, whose name starts with importPrefix.
const (
	importPrefix = ".site-restore-"
	importedSite = "new-site"
)

// dropImport takes the folders of a site away that never came into the
// inventory. removeAway removes them.
func (l layout) dropImport(id string) error {
	return putAway(filepath.Join(l.sites, id))
}

// sweepImports finishes that for restores that were killed. The caller has the
// writer lock, and a restore keeps it to its end, so none is running.
func (l layout) sweepImports(db *inventory.Store) error {
	entries, err := os.ReadDir(l.data)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), importPrefix) || !e.IsDir() {
			continue
		}
		tmp := filepath.Join(l.data, e.Name())
		raw, bad := os.ReadFile(filepath.Join(tmp, importedSite))
		if id := string(raw); bad == nil && backup.ValidID(id) {
			known, e := db.HasSite(id)
			if e == nil && !known {
				e = l.dropImport(id)
			}
			if e != nil {
				err = errors.Join(err, e)
				continue
			}
		}
		err = errors.Join(err, os.RemoveAll(tmp))
	}
	return err
}

func planImportDB(db *inventory.Store, s *site.Site, original site.Database, key []byte) error {
	d, err := db.PlanCopy(*s, original, key)
	if err != nil {
		return err
	}
	if err = db.FinishReserved(*s, d); err != nil {
		return err
	}
	d.State = "complete"
	s.Config = d.Config
	if s.Database.ID == "" {
		s.Database = d
	} else {
		s.Further = append(s.Further, d)
	}
	return nil
}

// copyOf is for a copy with accounts of its own.
func copyOf(from, to site.Database) database.Copy {
	return database.Copy{Names: map[string]string{from.Role(false): to.Role(false), from.Role(true): to.Role(true)}}
}

func restoreDB(ctx context.Context, db *inventory.Store, s site.Site, d site.Database, path string, key []byte, c database.Copy) error {
	app, err := db.DatabasePassword(key, s, d, false)
	if err != nil {
		return err
	}
	ddl, err := db.DatabasePassword(key, s, d, true)
	if err != nil {
		return err
	}
	return serverOf(d).Restore(ctx, d, path, app, ddl, c)
}

// closeDatabases ends the access to databases that no site will use.
func closeDatabases(cause error, list []site.Database) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, d := range list {
		cause = errors.Join(cause, fmt.Errorf("unpublished database %s requires cleanup", d.Physical()), serverOf(d).Disable(ctx, d))
	}
	return cause
}

type ImportPlan struct {
	Source, Target, Confirmation, Image string
	Stopped                             bool
	Revision                            int64
	// Users were added to the original. The copy does not get them.
	Users []string
	// Accounts for SFTP that the copy does not get, because another site of this
	// server has their name.
	Accounts []string
	// Kept is what the backup lacks, see Receipt.
	Kept []KeptWarning
	// NoFiles is set for a stopped site from files: the copy starts nothing, so
	// it gets no version. The commit or the ZIP that it says must come again.
	NoFiles string
}

// sendAgain says which files a stopped site needs again after it was restored
// alone. Empty for every other site.
func sendAgain(s site.Site) string {
	from := func(origin, name, revision string) string {
		if origin == "zip" {
			return fmt.Sprintf("%q", name)
		}
		return fmt.Sprintf("commit %.7s of %s", revision, name)
	}
	t, still := s.Active.Tree, s.Active.Static
	const command = " with keelstead site deploy --dir"
	switch {
	case !s.Stopped || s.Revision == 0:
		return ""
	case t.Files != "" && t.Origin == "zip":
		return "the same ZIP again (" + from(t.Origin, t.Name, "") + ")"
	case t.Files != "":
		return from(t.Origin, t.Name, t.Revision) + " again"
	case s.Type != "static":
		return ""
	case still.Origin == site.EditedOrigin:
		return "its edited files from the folder static of this archive" + command
	case still.Name != "":
		return "the finished files of " + from(still.Origin, still.Name, still.Revision) + " again" + command
	}
	return "the same finished files again" + command
}

// readRecords reads the rows of one site. Whoever made the archive decides how
// many there are, so it refuses more than any site has.
func readRecords(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err == nil && st.Size() > 64<<20 {
		err = errors.New("too large")
	}
	if err != nil {
		return nil, fmt.Errorf("the records of the site: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = inspect.FewValues(raw, 500_000)
	}
	return raw, err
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
	err = m.inventoryContext(asCaller(ctx, exclusive), true, func(live *inventory.Store, h inventory.Server) (result error) {
		if e := requireSettled(live); e != nil {
			return e
		}
		if _, e := live.Site(domain); !errors.Is(e, site.ErrMissing) {
			return errors.New("restore requires a new hostname")
		}
		tmp, e := os.MkdirTemp(l.data, importPrefix)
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
		if src.Type == "node" || src.Type == "python" {
			v, e := live.BackupSchema()
			if e != nil {
				return e
			}
			if v < inventory.NodeSchemaVersion {
				return inventory.ErrNodeSchema
			}
			if src.Type == "python" && v < inventory.TypesSchemaVersion {
				return site.PythonUpgrade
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
			Kept:         keptWarnings(b.Environments),
			Confirmation: fmt.Sprintf("%x", sha256.Sum256([]byte("site-restore-v1/"+h.ID+"/"+digest+"/"+domain)))}
		plan.NoFiles = sendAgain(src)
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
		if src.WordPress.Mode != "" {
			if e = db.ImportWordPress(s, src.WordPress); e != nil {
				return e
			}
			if s, e = db.Site(domain); e != nil {
				return e
			}
		}
		if src.Database.ID != "" && !src.Database.MySQL() && (env.PostgreSQLMajor != 16 || env.Database != src.Database.Physical()) {
			return errors.New("invalid source database")
		}
		var dumps []string
		for i, d := range src.Databases() {
			if d.State != "complete" {
				return errors.New("invalid source database")
			}
			if e = planImportDB(db, &s, d, key); e != nil {
				return e
			}
			dumps = append(dumps, filepath.Join(sitePayload(tmp, src), backup.DumpName(src, d)))
			if e = serverOf(d).CheckRestore(ctx, s.Databases()[i], dumps[i], copyOf(d, s.Databases()[i])); e != nil {
				return fmt.Errorf("database %s: %w", d.Name, e)
			}
		}
		for _, d := range env.Databases {
			for _, u := range d.Users {
				plan.Users = append(plan.Users, fmt.Sprintf("%s (%s) on %s", u.Name, u.Role, d.Name))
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
		raw, e := readRecords(filepath.Join(sitePayload(tmp, src), "records.json"))
		if e != nil {
			return e
		}
		if e = db.ImportRecords(s, src, raw, old, key); e != nil {
			return e
		}
		from, e := db.FileSource(s.ID)
		if e != nil {
			return e
		}
		if clean, wrong := management.ParseSource(from.Repository, from.Branch, from.Folder, false); wrong != "" || clean != from {
			return errors.New("invalid source of the files in the backup")
		}
		if e = db.MarkRecovered(s, src, id); e != nil {
			return e
		}
		if e = db.ImportNames(s, src, raw, old, key); e != nil {
			return e
		}
		if plan.Accounts, e = db.ImportProtection(s, src, raw, old, key); e != nil {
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
		if e = checkKept(db, s.ID, env.Kept); e != nil {
			return e
		}
		if env.Files != "" {
			if e = takesFiles(db, s); e != nil {
				return e
			}
		}
		if e = l.treesFit(ctx, tmp, map[string]backup.Environment{src.ID: env}, b.Entries); e != nil {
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
				// Checked also for a stopped site, which publishes nothing.
				dir := filepath.Join(sitePayload(tmp, src), "static", digest, "public")
				if _, e = static.Publish(ctx, l.publicRoot(), s.ID, dir, staticRule(src.Active), bundleCheck(src, src.Active), confirm == "" || src.Stopped); e != nil {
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
		// Until the inventory has the site, nothing would find its folders again.
		if e = os.WriteFile(filepath.Join(tmp, importedSite), []byte(s.ID), 0600); e != nil {
			return e
		}
		defer func() {
			if _, open := os.Lstat(snapshot); open == nil { // It became the inventory otherwise.
				result = errors.Join(result, l.dropImport(s.ID))
			}
		}()
		if env.Files != "" && !src.Stopped {
			// Held until the new version names them.
			release, e := l.loadTree(ctx, tmp, env.Files)
			if e != nil {
				return e
			}
			defer release()
		}
		if e = l.restoreKept(ctx, tmp, s, src.ID, env.Kept, b.Entries); e != nil {
			return e
		}
		if src.Uploads {
			if e = l.importUploads(ctx, tmp, s, src.ID, b.Entries); e != nil {
				return e
			}
		}
		for i, d := range s.Databases() {
			if e = restoreDB(ctx, db, s, d, dumps[i], key, copyOf(src.Databases()[i], d)); e != nil {
				return closeDatabases(e, s.Databases()[:i+1])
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
