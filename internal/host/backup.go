// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/vault"
)

type Receipt struct {
	ID, ServerID, Scope, SHA256 string
	Size                        int64
	Completed                   time.Time
	InventorySHA256             string `json:",omitempty"`
	// Kept has the kept folders, and without a path the uploads, in which a file could not be saved, or only as
	// it was while it changed.
	Kept []KeptWarning `json:",omitempty"`
	// KeptMore is the number of such folders that are not in Kept.
	KeptMore int `json:",omitempty"`
	// Schedule is the ID of the schedule that made it. Without one, nothing
	// deletes it by itself.
	Schedule string `json:",omitempty"`
}

// KeptWarning is a kept folder with entries that need a look. Without a path it
// is about the uploads.
type KeptWarning struct {
	Site string
	backup.KeptFolder
}

func keptWarnings(sites []backup.Environment) (out []KeptWarning) {
	for _, env := range sites {
		if env.Named != nil {
			out = append(out, KeptWarning{env.Site.Domain, *env.Named})
		}
		for _, f := range env.Kept {
			if f.Count > 0 {
				f.LeaveOut = nil
				out = append(out, KeptWarning{env.Site.Domain, f})
			}
		}
	}
	return
}

// keptText limits what the sites write into a receipt. A page reads the receipts
// of all backups at once.
const keptText = 4 << 10

// firstKept leaves as many names as there is room for, from each folder.
func firstKept(all []KeptWarning) (out []KeptWarning, more int) {
	left := keptText
	fits := func(v any) bool {
		b, err := json.Marshal(v)
		if n := len(b) + len(`"Named":[],`); err != nil || n > left {
			return false
		} else {
			left -= n
		}
		return true
	}
	for i, w := range all {
		w.Named = nil
		if !fits(w) {
			more = len(all) - i
			break
		}
		out = append(out, w)
	}
	for n, full := 0, false; !full; n++ {
		full = true
		for i := range out {
			if named := all[i].Named; n < len(named) && fits(named[n]) {
				out[i].Named, full = append(out[i].Named, named[n]), false
			}
		}
	}
	return
}

// PrintKept says what is not in a backup, or only as it was while it changed.
func PrintKept(out io.Writer, list []KeptWarning, more int) {
	for _, w := range list {
		folder := fmt.Sprintf("the kept folder %s of %s", w.Path, w.Site)
		if w.Path == "" {
			folder = "the uploads of " + w.Site
		}
		for _, v := range []struct {
			saved bool
			count int
			text  string
		}{
			{false, w.Count - w.Changed, "%d entries in %s are not saved:"},
			{true, w.Changed, "%d files in %s changed while they were saved:"},
		} {
			if v.count == 0 {
				continue
			}
			fmt.Fprintf(out, "Warning: "+v.text+"\n", v.count, folder)
			for _, n := range w.Named {
				if n.Saved() == v.saved {
					fmt.Fprintf(out, "  %q %s\n", n.Path, n.Text())
					v.count--
				}
			}
			if v.count > 0 {
				fmt.Fprintf(out, "  and %d more\n", v.count)
			}
		}
	}
	if more > 0 {
		fmt.Fprintf(out, "Warning: the same in %d more folders\n", more)
	}
}

// BackupWarnings has what one local backup did not save, or only while it
// changed. Of a backup that is gone it knows nothing.
func (m SiteManager) BackupWarnings(id string) ([]KeptWarning, int) {
	r, err := m.readReceipt(id)
	if err != nil {
		return nil, 0
	}
	return r.Kept, r.KeptMore
}

func (l layout) backups() string { return filepath.Join(l.data, "backups") }

// captureRoot is the disk of the backups, also before the first one.
func (l layout) captureRoot() (string, error) {
	err := private(l.backups(), true)
	if os.IsNotExist(err) {
		return l.data, nil
	}
	return l.backups(), err
}

// History and queue writes live under data. Scratch, database dumps and
// encrypted output live under backups, possibly on a separate mount.
func (l layout) captureSpace(ctx context.Context) error {
	root, err := l.captureRoot()
	if err != nil {
		return err
	}
	info, err := os.Stat(l.database())
	if err != nil {
		return err
	}
	size := uint64(info.Size())
	return backup.CheckSpace(ctx, backup.SpaceNeed{Path: l.data, Bytes: 1 << 20},
		backup.SpaceNeed{Path: root, Bytes: size}, backup.SpaceNeed{Path: root, Bytes: size + 1<<20})
}

func (m SiteManager) Backup(ctx context.Context, domain, version string) (Receipt, error) {
	scope := "host"
	if domain != "" {
		var e error
		scope, e = site.Domain(domain)
		if e != nil {
			return Receipt{}, e
		}
	}
	return m.track("manual", scope, func() (Receipt, error) { return m.backup(standalone(ctx, manualCopy), domain, version, "", "") })
}

func (m SiteManager) backup(ctx context.Context, domain, version, server, scope string) (Receipt, error) {
	var r Receipt
	var err error
	if domain != "" {
		domain, err = site.Domain(domain)
		if err != nil {
			return r, err
		}
	}
	err = m.inventoryContext(targets(ctx, domain), true, func(db *inventory.Store, h inventory.Server) error {
		if server != "" {
			if server != h.ID {
				return errors.New("backup schedule belongs to another server")
			}
			if scope != "host" {
				var e error
				domain, e = db.ScheduledDomain(scope)
				if e != nil {
					return e
				}
			}
			if e := m.markScheduled(ctx, db, h, scope); e != nil {
				return e
			}
		}
		if domain != "" {
			if _, e := db.Site(domain); e != nil {
				return e
			}
		}
		capture, stop := watchCapture(ctx)
		defer stop()

		var e error
		r, e = m.snapshotBackup(capture, db, h, domain, version)
		if e != nil && r.ID == "" && !errors.Is(e, database.ErrDumpCleanup) && (errors.Is(e, errYield) || errors.Is(context.Cause(capture), errYield)) {
			return errYield
		}
		return e
	})
	return r, err
}

// backupLocked can capture a pre-migration recovery point without a lock gap.
func (m SiteManager) backupLocked(ctx context.Context, db *inventory.Store, h inventory.Server, domain, version string) (Receipt, error) {
	return m.trackRequest(db.RequestID(), "promotion", domain, func() (Receipt, error) { return m.captureLocked(ctx, db, h, domain, version, "") })
}

// captureLocked takes the database whose removal needs this backup, if any. It
// is complete as long as the backup is not recorded.
func (m SiteManager) captureLocked(ctx context.Context, db *inventory.Store, h inventory.Server, domain, version, removing string) (Receipt, error) {
	if err := m.host.captureSpace(ctx); err != nil {
		return Receipt{}, err
	}
	v, err := db.BackupSchema()
	if err != nil {
		return Receipt{}, err
	}
	kv, err := db.KeyVersion()
	if err != nil {
		return Receipt{}, err
	}
	manifest := backup.Manifest{ID: uuid.NewString(), ServerID: h.ID, Scope: "host", Started: time.Now().UTC(), Schema: v, Version: version, OS: h.OS, Architecture: h.Architecture, Recipient: h.Recipient, KeyVersion: kv}
	var items, retired []site.Site
	if domain != "" {
		item, err := db.Site(domain)
		if err != nil {
			return Receipt{}, err
		}
		ready := db.BackupReady
		for i := range item.Further {
			if d := &item.Further[i]; d.ID == removing {
				ready = func(string) error { return db.RemovalBackupReady(item, *d) }
				d.State = "complete"
			}
		}
		if err := ready(item.ID); err != nil {
			return Receipt{}, err
		}
		manifest.Scope = item.ID
		items = []site.Site{item}
	} else {
		if err := db.BackupReady(""); err != nil {
			return Receipt{}, err
		}
		items, err = db.Sites()
		if err != nil {
			return Receipt{}, err
		}
		retired, err = db.Retired()
		if err != nil {
			return Receipt{}, err
		}
	}
	all := append(items, retired...)
	if err := m.host.checkFiles(ctx, db, all, len(items)); err != nil {
		return Receipt{}, err
	}
	r, err := m.host.capture(ctx, &manifest, func(tmp string, w *backup.Writer) error {
		if domain == "" {
			if err := m.host.hostFiles(ctx, tmp, w, db, items); err != nil {
				return err
			}
		}
		var targets []backup.TargetV1
		for i, s := range all {
			if p := captureSnapshot(ctx); p != nil {
				if !p.protected(s) {
					return errors.New("site no longer reserved")
				}
				if err := agent.Waiting(ctx, "copying "+s.Domain); err != nil {
					return err
				}
			}
			if s.ServerID != h.ID || s.Candidate.Open() {
				return fmt.Errorf("%s: wrong server or pending candidate", s.Domain)
			}
			env := backup.Environment{Site: s, Retired: i >= len(items)}
			if err := m.siteFiles(ctx, tmp, w, db, &env); err != nil {
				return fmt.Errorf("%s: %w", s.Domain, err)
			}
			if domain == "" && !env.Retired && s.Database.ID != "" {
				key, err := os.ReadFile(m.host.key())
				if err != nil {
					return err
				}
				err = m.saveLogins(ctx, &manifest, &env, key)
				clear(key)
				if err != nil {
					return fmt.Errorf("%s: %w", s.Domain, err)
				}
			}
			if env.Retired && v >= inventory.PurgeSchemaVersion {
				target, e := m.host.coverageTarget(ctx, db, env)
				if e != nil {
					return e
				}
				targets = append(targets, target)
			}
			manifest.Environments = append(manifest.Environments, env)
			if p := captureSnapshot(ctx); p != nil {
				if err := p.guard.releaseSite(ctx, s.ID); err != nil {
					return err
				}
			}
		}
		if domain == "" && v >= inventory.PurgeSchemaVersion {
			id, e := db.InventoryID()
			if e != nil {
				return e
			}
			return w.WriteCoverage(&manifest, id, targets)
		}
		return nil
	})
	return r, blamed(err, all, len(items))
}

func (l layout) hostFiles(ctx context.Context, tmp string, w *backup.Writer, db *inventory.Store, active []site.Site) error {
	p := captureSnapshot(ctx)
	if p != nil {
		if err := w.Path("host/inventory.db", p.path); err != nil {
			return err
		}
		if err := w.Bytes("host/keelstead.yaml", p.settings); err != nil {
			return err
		}
	} else {
		path := filepath.Join(tmp, "inventory.db")
		if err := db.Snapshot(ctx, path); err != nil {
			return err
		}
		if err := w.Path("host/inventory.db", path); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		if err := w.Path("host/keelstead.yaml", l.settings()); err != nil {
			return err
		}
	}
	routes, err := routing.Render(active)
	if err != nil {
		return err
	}
	if err = w.Bytes("host/Caddyfile", routes.File); err != nil {
		return err
	}
	if err = w.JSON("host/targets.json", routes.Targets); err != nil {
		return err
	}
	if l == production {
		if p != nil {
			return w.Bytes("host/pg_hba.conf", p.hba)
		}
		return w.Path("host/pg_hba.conf", postgres.HBAPath)
	}
	return nil
}

// bundleKey is one set of files under the rule of a version. Two versions can
// have the same files under different rules, and each must pass its own.
type bundleKey struct{ digest, rule string }

func (m SiteManager) siteFiles(ctx context.Context, tmp string, w *backup.Writer, db *inventory.Store, env *backup.Environment) error {
	l := m.host
	s := env.Site
	prefix := "sites/" + s.ID + "/"
	rows, err := db.BackupRecords(ctx, s)
	if err != nil {
		return err
	}
	if err = w.JSON(prefix+"records.json", rows); err != nil {
		return err
	}
	bundles := map[bundleKey]static.Manifest{}
	copied := map[string]bool{}
	for n := int64(1); n <= s.Revision; n++ {
		c, mode, err := db.Deployment(s, n)
		if err != nil {
			return err
		}
		env.Revisions = append(env.Revisions, backup.Revision{Number: n, Mode: mode, Release: c})
		digest := s.Bundle(c)
		if digest == "" {
			continue
		}
		if gone, err := withoutFiles(ctx, db, s, c); err != nil {
			return err
		} else if gone {
			env.Removed = append(env.Removed, digest)
			continue
		}
		key := bundleKey{digest, staticRule(c)}
		manifest, checked := bundles[key]
		if !checked {
			if manifest, err = static.Verify(ctx, l.publicRoot(), s.ID, digest, key.rule); err != nil {
				return err
			}
			bundles[key] = manifest
		}
		// Releases can serve different folders of the same bundle.
		if err = bundleCheck(s, c)(manifest); err != nil {
			return err
		}
		if copied[digest] {
			continue
		}
		path, err := static.Directory(l.publicRoot(), s.ID, digest)
		if err != nil {
			return err
		}
		if err = w.Path(prefix+"static/"+digest, path); err != nil {
			return err
		}
		copied[digest] = true
	}
	slices.Sort(env.Removed)
	env.Removed = slices.Compact(env.Removed)
	if s.Type == "node" {
		if err := w.NodeRecord(*env); err != nil {
			return err
		}
	}
	if env.Files = s.Active.Tree.Files; env.Files != "" {
		if captureSnapshot(ctx) != nil {
			if err := agent.Waiting(ctx, "copying the files of "+s.Domain); err != nil {
				return err
			}
		}
		if err := w.Files(l.treeRoot(), env.Files); err != nil {
			return fmt.Errorf("the files of its version: %w", err)
		}
	}
	dump := func(d site.Database) error {
		server, engine := m.tools.on(d.Engine), site.PostgreSQL
		if d.MySQL() {
			engine = site.MySQL
		}
		version, err := server.Version(ctx)
		if err != nil {
			return err
		}
		c := backup.DatabaseCopy{ID: d.ID, Name: d.Name, Engine: engine, Version: version, Database: d.Physical(), Owner: d.Role(true), App: d.Role(false)}
		users, err := db.Users(d)
		if err != nil {
			return err
		}
		for _, u := range users {
			if u.Role != site.UserSecond && u.State != "removing" {
				c.Users = append(c.Users, u.DatabaseUser)
			}
		}
		f, err := os.CreateTemp(tmp, "database-*")
		if err != nil {
			return err
		}
		defer f.Close()
		if err = os.Remove(f.Name()); err != nil {
			return err
		}
		if err = server.Dump(ctx, d, f, &c.Snapshot, backup.GuardWrites(ctx, tmp, f)); err != nil {
			return err
		}
		if d.ID == s.Database.ID && !d.MySQL() {
			env.PostgreSQLMajor = 16
			env.Database, env.AppRole, env.MigrationRole, env.DatabaseSnapshot = c.Database, c.App, c.Owner, c.Snapshot
		}
		env.Databases = append(env.Databases, c)
		return w.Dump(prefix+backup.DumpName(s, d), f)
	}
	// Capture the databases first so append-only uploads that were committed
	// before its snapshot are available when we enumerate their directories.
	// The same goes for kept folders.
	for _, d := range s.Databases() {
		if err := dump(d); err != nil {
			return err
		}
	}
	if err = l.saveKept(ctx, tmp, w, db, env); err != nil {
		return err
	}
	if !s.Uploads {
		return nil
	}
	path, err := l.uploadDir(s, false, siteUser)
	if err != nil {
		return err
	}
	var named backup.KeptFolder
	if err = w.Uploads(prefix+"uploads", &named, path, tmp); err != nil {
		return fmt.Errorf("the uploads: %w", err)
	}
	if named.Count > 0 {
		env.Named = &named
	}
	return nil
}

// Only publish a whole, synced set after rereading the encrypted bytes.
func (l layout) capture(ctx context.Context, m *backup.Manifest, fn func(string, *backup.Writer) error) (Receipt, error) {
	var r Receipt
	recipient, err := vault.Recipient(m.Recipient)
	if err != nil {
		return r, err
	}
	root := l.backups()
	if err = os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return r, err
	}
	if err = private(root, true); err != nil {
		return r, err
	}
	p := captureSnapshot(ctx)
	if err = p.takeWriter(ctx); err != nil {
		return r, err
	}
	if p == nil {
		if err = l.cleanCaptures(); err != nil {
			return r, err
		}
	}
	tmp, guard, err := l.scratch()
	p.dropWriter()
	if err != nil {
		return r, err
	}
	defer func() {
		if guard != nil {
			guard.Close()
		}
	}()
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, backup.Archive)
	hash := sha256.New()
	err = publish(path, func(staging string) error {
		f, err := os.OpenFile(staging, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		err = backup.Encrypt(ctx, io.MultiWriter(backup.GuardWrites(ctx, tmp, f), hash), recipient, m, func(w *backup.Writer) error { return fn(tmp, w) })
		return errors.Join(err, f.Close())
	})
	if err != nil {
		return r, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return r, err
	}
	r = Receipt{ID: m.ID, ServerID: m.ServerID, Scope: m.Scope, SHA256: fmt.Sprintf("%x", hash.Sum(nil)), Size: info.Size(), Completed: m.Completed}
	if m.Scope == "host" && p != nil {
		r.InventorySHA256 = p.inventorySHA256
	}
	r.Kept, r.KeptMore = firstKept(keptWarnings(m.Environments))
	r.Schedule = scheduleOf(ctx)
	if err = checkArchive(ctx, path, r); err != nil {
		return Receipt{}, err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return Receipt{}, err
	}
	if err = backup.CheckSpace(ctx, backup.SpaceNeed{Path: tmp, Bytes: 65536}); err != nil {
		return Receipt{}, err
	}
	if err = writeNew(filepath.Join(tmp, "receipt.json"), b); err != nil {
		return Receipt{}, err
	}
	parent, err := os.Open(root)
	if err != nil {
		return Receipt{}, err
	}
	defer parent.Close()
	if err = ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err = p.takeWriter(ctx); err != nil {
		return Receipt{}, err
	}
	defer p.dropWriter()
	if err = p.validate(); err != nil {
		return Receipt{}, err
	}
	if err = ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err = renameNew(tmp, filepath.Join(root, r.ID)); err != nil {
		return Receipt{}, err
	}
	published := guard
	if p != nil {
		// Keep each published fallback locked through the rest of this capture.
		p.pins = append(p.pins, guard)
		guard = nil
	}
	if err = parent.Sync(); err != nil {
		return r, err
	}
	if m.Scope == "host" {
		sites := []string{}
		for _, env := range m.Environments {
			if !env.Retired {
				sites = append(sites, env.Site.ID)
			}
		}
		// Without its list the backup is as good. Its sites then show an
		// older backup until the next one.
		_ = l.saveSiteList(r, sites)
	}
	return l.publishCoverage(ctx, m, published, r)
}

// Bound rollback latency during the final ciphertext verification to
// one read. Do not expose os.File.WriteTo, which would bypass Read.
type archiveReader struct {
	ctx context.Context
	src io.Reader
}

func (r archiveReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

func checkArchive(ctx context.Context, path string, r Receipt) error {
	if err := private(path, false); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, archiveReader{ctx, f})
	if err != nil {
		return err
	}
	if n != r.Size || n == 0 || fmt.Sprintf("%x", h.Sum(nil)) != r.SHA256 {
		return errors.New("backup ciphertext checksum mismatch")
	}
	return nil
}

// CheckBackup verifies a backup for the operator and keeps the result in
// the attempt history, where the dashboard reads it. Internal checks use
// VerifyBackup and record nothing.
func (m SiteManager) CheckBackup(id string) (Receipt, error) {
	if !backup.ValidID(id) {
		return Receipt{}, errors.New("invalid backup ID")
	}
	made, _ := m.readReceipt(id)
	return m.trackAttempt(Attempt{ID: uuid.NewString(), Kind: "verify", Scope: id, Schedule: made.Schedule}, func() (Receipt, error) { return m.VerifyBackup(id) })
}

func (m SiteManager) VerifyBackup(id string) (Receipt, error) {
	r, err := m.readReceipt(id)
	if err != nil {
		return r, err
	}
	return r, checkArchive(context.Background(), filepath.Join(m.host.backups(), id, backup.Archive), r)
}
func (m SiteManager) readReceipt(id string) (Receipt, error) {
	var r Receipt
	if !backup.ValidID(id) {
		return r, errors.New("invalid backup ID")
	}
	if err := m.supported(); err != nil {
		return r, err
	}
	return m.receiptAt(filepath.Join(m.host.backups(), id), id)
}

// receiptAt reads the receipt of a backup in a folder with another name.
func (m SiteManager) receiptAt(dir, id string) (Receipt, error) {
	var r Receipt
	for _, d := range []string{m.host.data, m.host.backups(), dir} {
		if err := private(d, true); err != nil {
			return r, err
		}
	}
	path := filepath.Join(dir, "receipt.json")
	if err := private(path, false); err != nil {
		return r, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if json.Unmarshal(b, &r) != nil || r.ID != id || !backup.ValidID(r.ServerID) || r.Scope != "host" && !backup.ValidID(r.Scope) {
		return Receipt{}, errors.New("invalid backup receipt")
	}
	return r, nil
}
