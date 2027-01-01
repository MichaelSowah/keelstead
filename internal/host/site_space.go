// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// The space of each site is measured by walking its folders. One look at all of
// them runs at a time, in the background, and its result is kept in a file. So
// the page answers at once, and CI, which is another process, knows it too.

const (
	// spacePage is how old the result may be when somebody opens the page.
	spacePage = 10 * time.Minute
	// spaceWatch is how often it is measured for the limits while nobody looks.
	spaceWatch = time.Hour
	// spaceFresh is how old the folders of a site with a limit may be when more
	// wants to come in.
	spaceFresh = time.Minute
)

// Only tests change them.
var (
	spaceLook  = 30 * time.Minute // for all sites
	spaceShort = 2 * time.Second  // for one site while a request waits
	imageSizes = func(ctx context.Context) (map[string]int64, error) {
		d, err := engine.Local()
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return d.ImageSizes(ctx)
	}
)

// siteSpace is what one site takes. A part is nil until it was measured once. A
// later look that fails keeps the earlier value.
type siteSpace struct {
	Versions, Files, Database, Backups, Images *int64 `json:",omitempty"`
	// At is when its folders were measured.
	At time.Time
}

func (s siteSpace) total() (n int64) {
	for _, part := range []*int64{s.Versions, s.Files, s.Database, s.Backups, s.Images} {
		if part != nil {
			n += *part
		}
	}
	return n
}

type spaceRecord struct {
	At    time.Time
	Sites map[string]siteSpace
}

// spaceWork is for one data folder. mu is never held while something is measured.
type spaceWork struct {
	mu      sync.Mutex
	running bool
	// short has the sites that a request measures now.
	short map[string]bool
}

var spaceWorks sync.Map

func (m SiteManager) space() *spaceWork {
	v, _ := spaceWorks.LoadOrStore(m.host.data, &spaceWork{short: map[string]bool{}})
	return v.(*spaceWork)
}

func (l layout) spaceFile() string { return filepath.Join(l.data, "site-space.json") }

func (l layout) readSpace() (r spaceRecord) {
	raw, err := os.ReadFile(l.spaceFile())
	if err != nil || json.Unmarshal(raw, &r) != nil {
		r = spaceRecord{} // It is measured again.
	}
	if r.Sites == nil {
		r.Sites = map[string]siteSpace{}
	}
	return r
}

func (m SiteManager) changeSpace(change func(*spaceRecord)) error {
	w := m.space()
	w.mu.Lock()
	defer w.mu.Unlock()
	r := m.host.readSpace()
	change(&r)
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return publishWith(m.host.spaceFile(), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
}

// spaceFacts is everything from the inventory that a look needs. It is read first,
// because a look takes long.
type spaceFacts struct {
	server string
	sites  []site.Site
	trees  map[string][]string
	images map[string][]string
}

func (m SiteManager) spaceFacts(ctx context.Context) (f spaceFacts, err error) {
	f.trees = map[string][]string{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (e error) {
		f.server = h.ID
		if f.sites, e = db.Sites(); e != nil {
			return e
		}
		for _, s := range f.sites {
			if f.trees[s.ID], e = db.SiteTrees(ctx, s.ID); e != nil {
				return e
			}
		}
		f.images, e = db.SiteImages(ctx)
		return e
	})
	return f, err
}

// versionFolders are those of a site that belong to its versions. The others have
// what visitors and the operator put there.
var versionFolders = []string{madeFolders, addedFiles, temporaries, keptDownloads}

// folders measures what a site has outside of its databases, backups and images.
func (m SiteManager) folders(ctx context.Context, s site.Site, trees []string) (versions, files int64, err error) {
	sum := func(to *int64, path string) {
		if err != nil {
			return
		}
		var n int64
		n, err = treeBytes(ctx, path)
		*to += n
	}
	for _, name := range trees {
		sum(&versions, filepath.Join(m.host.treeRoot(), name))
	}
	sum(&versions, filepath.Join(m.host.publicRoot(), s.ID))
	own := filepath.Join(m.host.sites, s.ApplicationID, s.ID)
	entries, e := os.ReadDir(own)
	if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return 0, 0, e
	}
	for _, entry := range entries {
		path := filepath.Join(own, entry.Name())
		switch {
		case slices.Contains(versionFolders, entry.Name()):
			sum(&versions, path)
		case entry.Name() == trashFolder:
			// What an upload sent so far counts for that upload, not yet here.
			inside, e := os.ReadDir(path)
			if e != nil && !errors.Is(e, fs.ErrNotExist) {
				return 0, 0, e
			}
			for _, t := range inside {
				if !strings.HasPrefix(t.Name(), workPrefix) {
					sum(&files, filepath.Join(path, t.Name()))
				}
			}
		default:
			sum(&files, path)
		}
	}
	return versions, files, err
}

// lookAtSpace measures all sites, one after the other. What it cannot measure
// keeps its earlier value.
func (m SiteManager) lookAtSpace(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, spaceLook)
	defer cancel()
	began := time.Now().UTC()
	f, err := m.spaceFacts(ctx)
	if err != nil {
		return err
	}
	backups := map[string]int64{}
	receipts, backupsErr := m.localReceipts(f.server)
	for _, r := range receipts {
		backups[r.Scope] += r.Size
	}
	sizes, imagesErr := imageSizes(ctx)
	users := map[string]int{}
	for _, list := range f.images {
		for _, id := range list {
			users[id]++
		}
	}
	before := m.host.readSpace()
	now := map[string]siteSpace{}
	for _, s := range f.sites {
		now[s.ID] = before.Sites[s.ID]
	}
	for _, s := range f.sites {
		if ctx.Err() != nil {
			break // The rest keeps what was known.
		}
		own := before.Sites[s.ID]
		at := time.Now().UTC()
		if versions, files, err := m.folders(ctx, s, f.trees[s.ID]); err == nil {
			own.Versions, own.Files, own.At = &versions, &files, at
		}
		if n, err := databasesSize(ctx, s); err == nil {
			own.Database = &n
		}
		if backupsErr == nil {
			n := backups[s.ID]
			own.Backups = &n
		}
		if imagesErr == nil {
			var n int64
			for _, id := range f.images[s.ID] {
				if users[id] == 1 {
					n += sizes[id]
				}
			}
			own.Images = &n
		}
		now[s.ID] = own
	}
	return m.changeSpace(func(r *spaceRecord) {
		for id, s := range r.Sites {
			// A request measured the folders of this site meanwhile.
			if own, here := now[id]; here && s.At.After(own.At) {
				own.Versions, own.Files, own.At = s.Versions, s.Files, s.At
				now[id] = own
			}
		}
		r.At, r.Sites = began, now
	})
}

func databasesSize(ctx context.Context, s site.Site) (total int64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, d := range s.Databases() {
		if d.State != "complete" {
			continue
		}
		n, err := databaseSize(ctx, d)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// measureSpace starts a look if the last one is older than this. It runs only in
// the agent and ends with it.
func (m SiteManager) measureSpace(older time.Duration) (running bool) {
	files, w := m.work(), m.space()
	files.mu.Lock()
	base := files.base
	files.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running {
		return true
	}
	if base == nil || base.Err() != nil || time.Since(m.host.readSpace().At) < older {
		return false
	}
	w.running = true
	files.pending.Go(func() {
		_ = m.lookAtSpace(base) // The page shows how old the values are.
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	})
	return true
}

// watchSpace measures for the limits. Without a limit nobody needs it.
func (m SiteManager) watchSpace(ctx context.Context) {
	var limits map[string]int64
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		limits, e = db.DiskLimits()
		return e
	})
	if err == nil && len(limits) > 0 {
		m.measureSpace(spaceWatch)
	}
}

// spaceOld makes the next request measure the folders of this site again.
func (m SiteManager) spaceOld(id string) {
	if r := m.host.readSpace(); r.Sites[id].At.IsZero() {
		return
	}
	_ = m.changeSpace(func(r *spaceRecord) {
		own := r.Sites[id]
		own.At = time.Time{}
		r.Sites[id] = own
	})
}

// limitOf is the limit of a site, or 0, with what a short look needs.
func (m SiteManager) limitOf(ctx context.Context, id string) (limit int64, s site.Site, trees []string, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		limits, err := db.DiskLimits()
		if limit = limits[id]; err != nil || limit == 0 {
			return err
		}
		if s, err = db.ActiveEnvironment(ctx, id); err != nil {
			return err
		}
		trees, err = db.SiteTrees(ctx, id)
		return err
	})
	return limit, s, trees, err
}

// siteRoom refuses more bytes for a site whose limit is reached, or would be with
// them. It measures the folders again if they may have changed. A site that is
// too large for that in a moment counts with the last look.
func (m SiteManager) siteRoom(ctx context.Context, id string, more int64) error {
	limit, s, trees, err := m.limitOf(ctx, id)
	if err != nil || limit == 0 {
		return err
	}
	own := m.host.readSpace().Sites[id]
	w := m.space()
	w.mu.Lock()
	mine := time.Since(own.At) >= spaceFresh && !w.short[id]
	if mine {
		w.short[id] = true
	}
	w.mu.Unlock()
	if mine {
		own = m.shortLook(ctx, s, trees, own)
		w.mu.Lock()
		delete(w.short, id)
		w.mu.Unlock()
	}
	if used := own.total(); used >= limit || more > limit-used {
		return &management.CheckRefusal{Code: management.SiteLimit, Limit: limit, Found: used + more,
			Text: fmt.Sprintf("this site has a limit of %s; remove something, or raise the limit in the dashboard on the page Disk usage of the server", gigabytes(limit))}
	}
	return nil
}

func (m SiteManager) shortLook(ctx context.Context, s site.Site, trees []string, own siteSpace) siteSpace {
	ctx, cancel := context.WithTimeout(ctx, spaceShort)
	defer cancel()
	at := time.Now().UTC()
	versions, files, err := m.folders(ctx, s, trees)
	if err == nil {
		own.Versions, own.Files = &versions, &files
	}
	own.At = at // Also after a failure, or every piece of an upload would try again.
	_ = m.changeSpace(func(r *spaceRecord) {
		known := r.Sites[s.ID]
		known.Versions, known.Files, known.At = own.Versions, own.Files, own.At
		r.Sites[s.ID] = known
	})
	if err != nil {
		m.measureSpace(spaceFresh)
	}
	return own
}

func gigabytes(n int64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", float64(n)/1e9), "0"), ".") + " GB"
}

// deploymentRoom refuses the actions that bring a site a new version or a new copy, with the
// site whose limit counts. Going back to an earlier version is always possible.
func (m SiteManager) deploymentRoom(ctx context.Context, id, op string) error {
	switch management.StageVerb(op) {
	case "update", "launch", "stage-prepare", "stage-create", "stage-seed", copyAction:
		return m.siteRoom(ctx, id, 0)
	case "stage-promote":
		var production string
		err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
			s, err := db.ActiveEnvironment(ctx, id)
			production = s.ApplicationID
			return err
		})
		if err != nil {
			return err
		}
		return m.siteRoom(ctx, production, 0)
	}
	return nil
}

// ManagementDiskLimits is the table of all sites, the largest first.
func (m SiteManager) ManagementDiskLimits(ctx context.Context) (out management.SiteDisks, err error) {
	out.Measuring = m.measureSpace(spacePage)
	out.Items = []management.SiteDisk{}
	var sites []site.Site
	var limits map[string]int64
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		ready, e := db.ServerReady()
		if e == nil && !ready {
			out.Upgrade, e = db.NextStep()
		}
		if e != nil {
			return e
		}
		if sites, e = db.Sites(); e != nil {
			return e
		}
		limits, e = db.DiskLimits()
		return e
	})
	if err != nil {
		return out, err
	}
	r := m.host.readSpace()
	if !r.At.IsZero() {
		out.MeasuredAt = utcTime(r.At)
	}
	for _, s := range sites {
		own := r.Sites[s.ID]
		out.Items = append(out.Items, management.SiteDisk{ID: s.ID, Domain: s.Domain, Versions: own.Versions, Files: own.Files, Database: own.Database,
			Backups: own.Backups, Images: own.Images, Total: own.total(), Limit: limits[s.ID]})
	}
	slices.SortStableFunc(out.Items, func(a, b management.SiteDisk) int {
		if a.Total != b.Total {
			return map[bool]int{true: -1, false: 1}[a.Total > b.Total]
		}
		return strings.Compare(a.Domain, b.Domain)
	})
	return out, nil
}

// ManagementSetDiskLimit takes 0 for no limit. A limit below what a site has is
// fine: it only gets nothing new.
func (m SiteManager) ManagementSetDiskLimit(ctx context.Context, id string, bytes int64) error {
	err := m.saveServer(ctx, func(ctx context.Context, db *inventory.Store) error {
		if err := serverReady(db); err != nil {
			return err
		}
		sites, err := db.Sites()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(sites, func(s site.Site) bool { return s.ID == id }) {
			return agent.Refusal("not_found")
		}
		return db.SetDiskLimit(ctx, id, bytes)
	})
	if err == nil && bytes > 0 {
		m.measureSpace(spacePage)
	}
	return err
}

// diskLimit is for the pages of one site.
func (m SiteManager) diskLimit(id string, limit int64) *management.DiskLimit {
	if limit == 0 {
		return nil
	}
	return &management.DiskLimit{UsedBytes: m.host.readSpace().Sites[id].total(), LimitBytes: limit}
}
