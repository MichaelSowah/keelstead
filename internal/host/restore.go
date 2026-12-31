// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

type RestorePlan struct {
	Source, Target, Confirmation string
	RecoveryPoint                time.Time
	Sites                        []site.Site
	Retired                      int
	// Kept has the kept folders, with the old names of their sites, in which
	// the backup lacks something, see Receipt.
	Kept []KeptWarning
	// NotStarted are the others that the restore had to leave stopped.
	NotStarted []NotStarted
}

// Invalidate synchronous waiters on host replacement only. Agent jobs
// additionally check their durable inventory binding after admission.
func (l layout) restoreEpoch() (string, error) {
	b, err := os.ReadFile(filepath.Join(l.data, "restore.epoch"))
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(b), err
}

func (l layout) restoreMarker() string { return filepath.Join(l.data, "restore.pending") }
func (l layout) checkRestore() error {
	if _, err := os.Lstat(l.restoreMarker()); !errors.Is(err, os.ErrNotExist) {
		return errors.New("incomplete fresh-host restore; keep this target isolated and repeat on a clean installation")
	}
	return nil
}

// checkNew refuses to restore over a server that was ever used. Backups and
// jobs live beside the inventory. The first version keeps its old rule.
func (l layout) checkNew(ctx context.Context, live *inventory.Store) error {
	if err := live.CheckNew(ctx); err != nil {
		return err
	}
	if v, err := live.BackupSchema(); err != nil || v == 1 {
		return err
	}
	kept, err := os.ReadDir(l.backups())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(kept) > 0 {
		return errors.New("restore requires an empty target; this server has a backup")
	}
	queue := filepath.Join(l.data, "queue.db")
	if _, err = os.Lstat(queue); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return agent.CheckUnused(ctx, queue)
}

// Restore uses a private, unpublished inventory copy. Both preview and
// confirmation independently check the complete archive under the host lock.
func (m SiteManager) Restore(ctx context.Context, id, path, confirm string, in io.Reader) (plan RestorePlan, err error) {
	if !backup.ValidID(id) || !filepath.IsAbs(path) {
		return plan, errors.New("expected backup UUID and absolute path to verified plaintext archive")
	}
	if err = private(path, false); err != nil {
		return
	}
	oldKey, err := io.ReadAll(io.LimitReader(in, 33))
	defer clear(oldKey)
	if err != nil || len(oldKey) != 32 {
		return plan, errors.New("expected recovered source key on stdin")
	}
	l := m.host
	err = m.inventoryContext(asCaller(ctx, exclusive), true, func(live *inventory.Store, target inventory.Server) error {
		e := l.checkNew(ctx, live)
		if e != nil {
			return e
		}
		if e = m.requireServices(); e != nil {
			return e
		}
		tmp, e := os.MkdirTemp(l.data, ".restore-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		tmp, e = filepath.EvalSymlinks(tmp)
		if e != nil {
			return e
		}
		src, e := os.Open(path)
		if e != nil {
			return e
		}
		defer src.Close()
		manifest, digest, e := backup.Unpack(ctx, src, id, tmp)
		if e != nil {
			return e
		}
		if len(manifest.Environments) == 0 {
			return errors.New("empty recovery set")
		}
		snapshot := filepath.Join(tmp, "host", "inventory.db")
		db, e := inventory.Open(snapshot, false)
		if e != nil {
			return e
		}
		defer db.Close()
		if e = checkSource(db, manifest, oldKey); e != nil {
			return e
		}
		// Check source intent before Rebind suspends its active definitions.
		bridges := 0
		for _, env := range manifest.Environments {
			s := env.Site
			if e = s.Spec.Validate(); e != nil {
				return e
			}
			if env.Retired || s.Direct() || s.Revision == 0 {
				continue
			}
			if e = checkReleaseSize(db, s); e != nil {
				return fmt.Errorf("%s: %w", s.Domain, e)
			}
			bridges++
		}
		if bridges > 0 {
			if e = m.checkBridgePool(ctx, bridges); e != nil {
				return e
			}
		}
		newKey, e := os.ReadFile(l.key())
		if e != nil {
			return e
		}
		defer clear(newKey)
		version, e := live.KeyVersion()
		if e != nil {
			return e
		}
		if e = db.Rebind(target, version, oldKey, newKey, id); e != nil {
			return e
		}
		if _, e = db.VerifyKey(newKey, version); e != nil {
			return e
		}
		if e = l.verify(db, target); e != nil {
			return e
		}
		active, e := db.Sites()
		if e != nil {
			return e
		}
		retired, e := db.Retired()
		if e != nil {
			return e
		}
		all := append(slices.Clone(active), retired...)
		plan = RestorePlan{Source: manifest.ServerID, Target: target.ID, RecoveryPoint: manifest.Started, Sites: active, Retired: len(retired),
			Confirmation: fmt.Sprintf("%x", sha256.Sum256([]byte("restore-v1/"+target.ID+"/"+digest)))}
		if confirm != "" && confirm != plan.Confirmation {
			return errors.New("restore input or destination changed; review a new check")
		}
		// Validate archived artifacts, uploads and database assignments before
		// provisioning anything. No saved Caddyfile or HBA rules are installed.
		if _, e = routing.Render(active); e != nil {
			return e
		}
		byID := make(map[string]backup.Environment)
		for _, env := range manifest.Environments {
			byID[env.Site.ID] = env
		}
		plan.Kept = keptWarnings(manifest.Environments)
		for i, s := range all {
			if !s.Recovery || s.ServerID != target.ID {
				return errors.New("unbound recovery site")
			}
			if e = m.checkPayload(ctx, db, tmp, s, byID[s.ID], i < len(active)); e != nil {
				return fmt.Errorf("%s: %w", s.Domain, e)
			}
			for _, d := range s.Databases() {
				logins, e := readLogins(manifest, byID[s.ID], d, oldKey)
				if e == nil {
					e = adoptLogins(db, newKey, s, d, logins)
				}
				if e != nil {
					return fmt.Errorf("%s: %w", s.Domain, e)
				}
			}
		}
		if e = l.treesFit(ctx, tmp, byID, manifest.Entries); e != nil {
			return e
		}
		if confirm == "" {
			return nil
		}
		plan.NotStarted, e = m.installRestore(ctx, db, snapshot, tmp, manifest, byID, all, len(active), newKey, plan.Confirmation)
		return e
	})
	return
}

func checkSource(db *inventory.Store, b backup.Manifest, key []byte) error {
	h, err := db.Server()
	if err != nil || h.ID != b.ServerID || h.OS != b.OS || h.Architecture != b.Architecture || h.Recipient != b.Recipient {
		return errors.New("backup host metadata mismatch")
	}
	v, err := db.BackupSchema()
	if err != nil || v != b.Schema || v < 2 {
		return errors.New("backup schema mismatch")
	}
	if err = db.CheckSnapshot(); err != nil {
		return err
	}
	if err = checkCoverageSource(db, b); err != nil {
		return err
	}
	if _, err = db.VerifyKey(key, b.KeyVersion); err != nil {
		return err
	}
	active, err := db.Sites()
	if err != nil {
		return err
	}
	retired, err := db.Retired()
	if err != nil {
		return err
	}
	if len(b.Environments) != len(active)+len(retired) {
		return errors.New("incomplete environment inventory")
	}
	for i, s := range append(active, retired...) {
		env := b.Environments[i]
		if !env.Site.Equal(s) || env.Retired != (i >= len(active)) || s.Candidate.Open() || s.ServerID != h.ID || !backup.ValidID(s.ApplicationID) {
			return errors.New("environment identity mismatch")
		}
		for _, rev := range env.Revisions {
			c, mode, e := db.Deployment(s, rev.Number)
			if e != nil || c != rev.Release || mode != rev.Mode {
				return errors.New("release history mismatch")
			}
			// The archive says what is missing, and the inventory why.
			if gone, e := withoutFiles(context.Background(), db, s, c); e != nil || gone != env.WithoutFiles(s.Bundle(c)) {
				return errors.New("removed files mismatch")
			}
		}
	}
	return nil
}

func sitePayload(tmp string, s site.Site) string { return filepath.Join(tmp, "sites", s.ID) }

func (m SiteManager) checkPayload(ctx context.Context, db *inventory.Store, tmp string, s site.Site, env backup.Environment, live bool) error {
	root := sitePayload(tmp, s)
	if env.Site.ID != s.ID {
		return errors.New("unexpected environment order")
	}
	if err := checkKept(db, s.ID, env.Kept); err != nil {
		return err
	}
	if s.Uploads {
		if err := private(filepath.Join(root, "uploads"), true); err != nil {
			return err
		}
	}
	if s.Uploads || len(env.Kept) > 0 {
		if _, err := os.Lstat(filepath.Join(m.host.sites, s.ApplicationID, s.ID)); !os.IsNotExist(err) {
			return errors.New("the folder of this site is there already")
		}
	}
	if d := s.Database; d.ID != "" && !d.MySQL() && (env.PostgreSQLMajor != 16 || env.Database != d.Physical() || env.AppRole != d.Role(false) || env.MigrationRole != d.Role(true)) {
		return errors.New("database identity mismatch")
	}
	for _, d := range s.Databases() {
		users, err := db.Users(d)
		if err != nil {
			return err
		}
		for _, u := range users {
			if err = serverOf(d).FreeUser(ctx, d, u.DatabaseUser); err != nil {
				return fmt.Errorf("database user %s: %w", u.Name, err)
			}
		}
		if err = serverOf(d).CheckRestore(ctx, d, filepath.Join(root, backup.DumpName(s, d)), sameServer(d, users, env.Retired)); err != nil {
			return fmt.Errorf("database %s for %s: %w", d.Name, s.Domain, err)
		}
	}
	if !s.Direct() {
		if s.Revision > 0 {
			if _, err := m.environmentForRestore(db, s); err != nil {
				return err
			}
		}
		return nil
	}
	if err := m.restoreStatic(ctx, tmp, s, env, true); err != nil {
		return err
	}
	if s.Type == "proxy" {
		if live && s.Revision > 0 {
			o, err := db.RecoveryOrigin(s)
			if err != nil {
				return err
			}
			if o != s.Active.Origin || !strings.HasPrefix(o.URL, "http://127.0.0.1:") {
				return errors.New("private restore requires the approved loopback test origin")
			}
			return o.Probe(ctx, s)
		}
		return nil
	}
	return nil
}

func (m SiteManager) restoreStatic(ctx context.Context, tmp string, s site.Site, env backup.Environment, preview bool) error {
	bundles := map[bundleKey]static.Manifest{}
	for _, r := range env.Revisions {
		digest, check := s.Bundle(r.Release), bundleCheck(s, r.Release)
		if digest == "" || env.WithoutFiles(digest) {
			continue
		}
		// Releases can serve different folders of the same bundle.
		key := bundleKey{digest, staticRule(r.Release)}
		if manifest, ok := bundles[key]; ok {
			if err := check(manifest); err != nil {
				return err
			}
			continue
		}
		src := filepath.Join(sitePayload(tmp, s), "static", digest, "public")
		manifest, err := static.Publish(ctx, m.host.publicRoot(), s.ID, src, key.rule, check, preview)
		if err != nil {
			return err
		}
		bundles[key] = manifest
	}
	return nil
}

// Check settings and database secrets before creating the upload directory.
func (m SiteManager) environmentForRestore(db *inventory.Store, s site.Site) (site.Environment, error) {
	s.Uploads = false
	return m.environment(db, s, s.Active)
}

func (l layout) restoreUploads(ctx context.Context, tmp string, s site.Site, entries []backup.Entry) error {
	return l.importUploads(ctx, tmp, s, s.ID, entries)
}
func (l layout) importUploads(ctx context.Context, tmp string, s site.Site, source string, entries []backup.Entry) error {
	// The new leaf has no running writers yet. Never honor arbitrary archive
	// owners or special permission bits. Apply directory modes last.
	root, err := l.uploadDir(s, true, siteUser)
	if err != nil {
		return err
	}
	prefix := "sites/" + source + "/uploads/"
	for _, e := range entries {
		rel, ok := strings.CutPrefix(e.Name, prefix)
		if !ok {
			continue
		}
		if err = backup.CheckSpace(ctx, backup.SpaceNeed{Path: root, Bytes: uint64(e.Takes()) + fileCost}); err != nil {
			return err
		}
		if e.Directory {
			err = os.MkdirAll(filepath.Join(root, rel), 0700)
		} else {
			err = putFile(filepath.Join(tmp, e.Name), filepath.Join(root, rel), 0600, func(dst, src *os.File) error { return e.Restore(ctx, dst, src) })
		}
		if err != nil {
			return e.Failed(err)
		}
	}
	for _, e := range slices.Backward(entries) {
		rel, ok := strings.CutPrefix(e.Name, prefix)
		if !ok {
			continue
		}
		dest := filepath.Join(root, rel)
		if err = os.Chown(dest, 65532, 65532); err != nil {
			return err
		}
		if err = os.Chmod(dest, os.FileMode(e.Mode)&0777); err != nil {
			return err
		}
	}
	return nil
}

// Pin images before provisioning. Rebuild Docker bindings locally and render
// routes from the replacement inventory. Nothing reuses a source port or ID
// to operate on an existing container.
func (m SiteManager) installRestore(ctx context.Context, db *inventory.Store, snapshot, tmp string, b backup.Manifest, byID map[string]backup.Environment, all []site.Site, n int, key []byte, token string) (stopped []NotStarted, result error) {
	l := m.host
	images := map[string]string{}
	var d candidateEngine
	for _, s := range all[:n] {
		if s.Direct() || s.Revision == 0 {
			continue
		}
		if d == nil {
			var err error
			d, err = m.connect()
			if err != nil {
				return stopped, err
			}
			defer d.Close()
		}
		for _, rev := range byID[s.ID].Revisions {
			if rev.Release.FromFiles() && rev.Release.ID != s.Active.ID {
				continue // The files of earlier versions are not in the backup.
			}
			image := rev.Release.Image
			if images[image] != "" {
				continue
			}
			id, err := d.Pull(withLogins(engine.Keeping(ctx, s, rev.Release), db, key), image)
			if err != nil {
				// The login in an old backup may have expired. An image that
				// someone put on this server by hand is as good.
				_, digest, _ := strings.Cut(image, "@")
				id, err = recordedImage(ctx, d, image, err, rev.Release.ImageID, digest)
			}
			if code := pullRefusal(err); code != "" {
				return stopped, fmt.Errorf("retrieve retained image for %s: %w (%s). Download it with docker login and docker pull %s, then repeat the restore", s.Domain, err, code, image)
			}
			if err != nil {
				return stopped, fmt.Errorf("retrieve retained image for %s: %w", s.Domain, err)
			}
			images[image] = id
		}
	}
	if err := ctx.Err(); err != nil {
		return stopped, err
	}
	before, err := routing.Render(nil)
	if err != nil {
		return stopped, err
	}
	if err = writeNew(l.restoreMarker(), []byte(token)); err != nil {
		return stopped, err
	}
	var launched []site.Site
	var undoRoutes func(context.Context) error
	published := false
	defer func() {
		if published || result == nil {
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		if undoRoutes != nil {
			result = errors.Join(result, undoRoutes(cleanup))
		}
		for _, s := range launched {
			result = errors.Join(result, d.Remove(cleanup, s))
		}
		result = fmt.Errorf("restore incomplete; keep this disposable target isolated and repeat on a clean host: %w", result)
	}()
	for _, s := range all {
		env := byID[s.ID]
		if env.Files != "" {
			release, e := l.loadTree(ctx, tmp, env.Files)
			if e != nil {
				return stopped, fmt.Errorf("the files of %s: %w", s.Domain, e)
			}
			defer release()
		}
		if err = l.restoreKept(ctx, tmp, s, s.ID, env.Kept, b.Entries); err != nil {
			return stopped, fmt.Errorf("%s: %w", s.Domain, err)
		}
		if s.Uploads {
			if err = l.restoreUploads(ctx, tmp, s, b.Entries); err != nil {
				return stopped, err
			}
		}
		if s.Direct() {
			if err = m.restoreStatic(ctx, tmp, s, env, false); err != nil {
				return stopped, err
			}
		}
		for _, d := range s.Databases() {
			users, e := db.Users(d)
			if e != nil {
				return stopped, e
			}
			c := sameServer(d, users, env.Retired)
			if !env.Retired {
				c.Users = func() error { return restoreUsers(ctx, db, key, s, d) }
			}
			if err = restoreDB(ctx, db, s, d, filepath.Join(sitePayload(tmp, s), backup.DumpName(s, d)), key, c); err != nil {
				return stopped, fmt.Errorf("recover database %s for %s: %w", d.Name, s.Domain, err)
			}
		}
	}
	for _, s := range all[:n] {
		if s.Revision == 0 || s.Direct() {
			continue
		}
		s.Candidate = s.Active
		s.Candidate.ContainerID = ""
		s.Candidate.Port = 0
		s.Candidate.ImageID = images[s.Active.Image]
		// There is no live web process on the new host yet.
		s.Active.ContainerID = ""
		env, e := m.environment(db, s, s.Candidate)
		if e != nil {
			return stopped, e
		}
		if e = m.requireServices(); e != nil {
			return stopped, e
		}
		if s.StopsFirst(s.Candidate) {
			if _, e = d.CheckFolder(ctx, s); e != nil {
				return stopped, e
			}
		}
		off, e := m.openRestored(ctx, db, &s, env)
		if e != nil {
			return stopped, e
		}
		if off != nil {
			stopped = append(stopped, *off)
			continue
		}
		s.Candidate.ContainerID, e = d.Create(ctx, s, env)
		if s.Candidate.ContainerID != "" {
			launched = append(launched, s)
		}
		if e != nil {
			return stopped, e
		}
		if !s.Stopped {
			if e = d.Start(ctx, s); e != nil {
				return stopped, e
			}
		}
		if s.Candidate.Port, e = d.Binding(ctx, s); e != nil {
			return stopped, e
		}
		if !s.Stopped {
			if e = checkReady(ctx, d, s); e != nil {
				return stopped, e
			}
			if e = checkRecoveryRuntime(ctx, d, s); e != nil {
				return stopped, e
			}
		}
		if e = db.RestoreBinding(s, s.Candidate); e != nil {
			return stopped, e
		}
	}
	sites, err := db.Sites()
	if err != nil {
		return stopped, err
	}
	after, err := routing.Render(sites)
	if err != nil {
		return stopped, err
	}
	if _, err = m.repairProtection(db); err != nil {
		return stopped, err
	}
	if err = db.CheckSnapshot(); err != nil {
		return stopped, err
	}
	if err = db.Close(); err != nil {
		return stopped, err
	}
	undoRoutes, err = m.restoreRoutes(ctx, before, after)
	if err != nil {
		return stopped, err
	}
	for _, s := range sites {
		if s.Revision > 0 {
			if err = m.verify(ctx, s); err != nil {
				return stopped, fmt.Errorf("recovery route %s: %w", s.Domain, err)
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return stopped, err
	}
	// SQLite completed all commits in the private workspace. The writer
	// lock spans the atomic replacement of the empty target inventory.
	if err = os.Rename(snapshot, l.database()); err != nil {
		return stopped, err
	}
	published = true
	dir, err := os.Open(l.data)
	if err != nil {
		return stopped, err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return stopped, err
	}
	if err = publish(filepath.Join(l.data, "restore.epoch"), func(path string) error { return os.WriteFile(path, []byte(token), 0600) }); err != nil {
		return stopped, err
	}
	if err = os.Remove(l.restoreMarker()); err != nil {
		return stopped, err
	}
	return stopped, dir.Sync()
}

// sameServer is for a new server in place of the old one, with its accounts.
func sameServer(d site.Database, users []inventory.User, retired bool) database.Copy {
	c := copyOf(d, d)
	c.Keep, c.Retired = true, retired
	for _, u := range users {
		c.Names[u.Name] = ""
		if !retired && !unfinished(u) {
			c.Names[u.Name] = u.Name
		}
	}
	return c
}

// unfinished says that a user is not fully here, so a restored server does not
// get it.
func unfinished(u inventory.User) bool { return u.State == "adding" || u.State == "removing" }

// restoreUsers lets the added users of a database in again with the passwords
// they had. One that was not finished, or whose removal had begun, stays out.
// A second login that worked stays too: the change of the application's
// password that needs it can then continue.
func restoreUsers(ctx context.Context, db *inventory.Store, key []byte, s site.Site, d site.Database) error {
	users, err := db.Users(d)
	if err != nil {
		return err
	}
	for _, u := range users {
		if unfinished(u) {
			continue
		}
		verifier, err := db.UserVerifier(key, s, d, u.DatabaseUser)
		if err != nil {
			return err
		}
		if err = serverOf(d).AddUser(ctx, d, u.DatabaseUser, verifier); err != nil {
			return err
		}
	}
	return nil
}

// Defer runtime probes for stopped copies until an operator starts them.
func checkRecoveryRuntime(ctx context.Context, d candidateEngine, s site.Site) error {
	// checkReady already verifies Node.js and Python on every recorded release.
	if !s.Recovery || s.Type == "docker" || s.SameRuntime() {
		return nil
	}
	runtime, err := d.Runtime(ctx, s)
	if err != nil || runtime != s.Active.Runtime {
		return errors.New("recovered runtime differs from tested release")
	}
	return nil
}

// Prepare one verified backend marker per switch while Caddy still serves
// only its bootstrap response. Reload once with every private route ready.
// Undo removes the routes before removing the markers in reverse order.
func (m SiteManager) restoreRoutes(ctx context.Context, bootstrap, final routing.Config) (func(context.Context) error, error) {
	current := bootstrap
	var prepared []string
	loaded := false
	undo := func(ctx context.Context) error {
		if loaded {
			if err := m.router.Install(ctx, final, current, true); err != nil {
				return err
			}
		}
		var result error
		for _, domain := range slices.Backward(prepared) {
			prior := current
			prior.Targets = maps.Clone(current.Targets)
			delete(prior.Targets, domain)
			result = errors.Join(result, m.router.Install(ctx, current, prior, true))
			current = prior
		}
		return result
	}
	for _, domain := range slices.Sorted(maps.Keys(final.Targets)) {
		if err := ctx.Err(); err != nil {
			return undo, err
		}
		next := current
		next.Targets = maps.Clone(current.Targets)
		next.Targets[domain] = final.Targets[domain]
		err := m.router.Install(ctx, current, next, false)
		if !errors.Is(err, routing.ErrUntouched) {
			prepared = append(prepared, domain)
			current = next
		}
		if err != nil {
			return undo, err
		}
	}
	err := m.router.Install(ctx, current, final, false)
	loaded = !errors.Is(err, routing.ErrUntouched)
	return undo, err
}
