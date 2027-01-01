// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

const (
	// lookPeriod is how often Keelstead asks wordpress.org about a site, and
	// lookAgain how soon after a look that failed.
	lookPeriod = 12 * time.Hour
	lookAgain  = time.Hour
	// lookPause is for the button.
	lookPause = 30 * time.Second
	lookLimit = 5 * time.Minute
	// partsAtOnce limits the questions for one site at the same time.
	partsAtOnce = 4
	// maxChanged is how many changed files the panel names.
	maxChanged = 20
	// A security release that did not go online is tried again on another day.
	securityTries = 3
	securityPause = 24 * time.Hour
)

// siteLook is the last look at wordpress.org for one site.
type siteLook struct {
	running bool
	failed  string
	at      time.Time
}

// phpOf is the exact PHP of the version online.
func (m SiteManager) phpOf(s site.Site) string {
	all := m.images("php")
	if at := slices.IndexFunc(all, func(p engine.OwnImage) bool { return p.Image == s.Active.Image }); at >= 0 {
		return all[at].PHP
	}
	return m.release(s)
}

// lookWordPress asks wordpress.org about everything that the site has. It runs no
// code of the site.
func (m SiteManager) lookWordPress(ctx context.Context, s site.Site) (n inventory.WordPressNews, err error) {
	ctx, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	now, err := m.presentWordPress(s)
	if err != nil {
		return n, err
	}
	v, done, err := m.siteView(s)
	if err != nil {
		return n, err
	}
	defer done()
	c, php := m.wordpress(), m.phpOf(s)
	offers, err := c.Offers(ctx)
	if err != nil {
		return n, err
	}
	n = inventory.WordPressNews{Core: now.Version, Parts: []inventory.WordPressPartNews{}}
	for _, o := range offers {
		if older(php, o.PHP) || !older(now.Version, o.Version) {
			continue
		}
		if n.Next == "" || older(n.Next, o.Version) {
			n.Next = o.Version
		}
		if wordpress.Line(o.Version) == wordpress.Line(now.Version) && (n.Security == "" || older(n.Security, o.Version)) {
			n.Security = o.Version
		}
	}
	type answer struct {
		news    inventory.WordPressPartNews
		found   bool
		changed []string
		more    int
		err     error
	}
	answers := make([]answer, len(now.Parts))
	slots := make(chan struct{}, partsAtOnce)
	var all sync.WaitGroup
	for i, p := range now.Parts {
		if !wordpress.ValidSlug(p.ID) {
			continue // Never in the directory under this name.
		}
		all.Add(1)
		go func() {
			defer all.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			a := &answers[i]
			info, err := c.Newest(ctx, p.Kind, p.ID)
			var sums wordpress.Sums
			known := false
			if err == nil {
				sums, known, err = sumsOf(ctx, c, p)
			}
			if err != nil {
				if err != wordpress.NotFound {
					a.err = err
				}
				return
			}
			if !inDirectory(v, p, info, sums, known) {
				return
			}
			a.found, a.news = true, inventory.WordPressPartNews{Kind: p.Kind, ID: p.ID, Version: p.Version}
			if older(p.Version, info.Version) && !older(php, info.PHP) && !older(now.Version, info.Needs) {
				a.news.Next = info.Version
			}
			if known {
				a.changed, a.more = changedFiles(ctx, v, partPath(p.Kind, p.ID), sums)
			}
		}()
	}
	all.Wait()
	if err = ctx.Err(); err != nil {
		return n, errors.Join(wordpress.Unreachable, err)
	}
	for i, a := range answers {
		if a.err != nil {
			return n, a.err
		}
		if !a.found {
			p := now.Parts[i]
			a.news = inventory.WordPressPartNews{Kind: p.Kind, ID: p.ID, Version: p.Version, Own: true}
		}
		n.Parts = append(n.Parts, a.news)
		room := min(len(a.changed), maxChanged-len(n.Changed))
		n.Changed = append(n.Changed, a.changed[:room]...)
		n.More += len(a.changed) - room + a.more
	}
	return n, nil
}

// changedFiles compares a plugin with its checksums. A file that wordpress.org does
// not have counts too: somebody can have put it there. One that is missing does no
// harm.
func changedFiles(ctx context.Context, files siteView, dir string, sums wordpress.Sums) (names []string, more int) {
	left := maxListed
	var walk func(name string) bool
	walk = func(name string) bool {
		list, err := files.ReadDir(path.Join(dir, name))
		if err != nil {
			return ctx.Err() == nil
		}
		for _, e := range list {
			if left--; left < 0 || ctx.Err() != nil {
				return false
			}
			one := path.Join(name, e.Name())
			if e.IsDir() {
				if strings.Count(one, "/") > 30 || !walk(one) {
					return false
				}
				continue
			}
			sum, known := sums[one]
			if known && e.Type().IsRegular() && sameFile(files, path.Join(dir, one), sum) {
				continue
			}
			if e.Type()&fs.ModeSymlink == 0 && !known && harmless(one) {
				continue
			}
			if len(names) < maxChanged {
				names = append(names, archive.Shown(path.Join(path.Base(dir), one)))
			} else {
				more++
			}
		}
		return true
	}
	walk("")
	return names, more
}

// harmless are files that some systems leave everywhere.
func harmless(name string) bool {
	return slices.Contains([]string{".DS_Store", "Thumbs.db"}, path.Base(name))
}

// look does it for one site and keeps the answer.
func (m SiteManager) look(ctx context.Context, s site.Site) (inventory.WordPressNews, error) {
	w := m.work()
	n, err := m.lookWordPress(ctx, s)
	if err == nil {
		err = m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error {
			now, err := db.ActiveEnvironment(ctx, s.ID)
			if err != nil {
				return err
			}
			before, _, err := db.WordPressNews(now)
			if err != nil {
				return err
			}
			if n.Security != "" && before.Tried == n.Security {
				n.Tried, n.Tries, n.TriedAt = before.Tried, before.Tries, before.TriedAt
			}
			return db.SaveWordPressNews(now, n, true)
		})
	}
	l := siteLook{at: time.Now()}
	if err != nil {
		l.failed = string(wordpress.Unreachable)
		var code agent.Refusal
		if errors.As(wordpressRefusal(err), &code) {
			l.failed = string(code)
		}
	}
	w.mu.Lock()
	w.looks[s.ID] = l
	w.mu.Unlock()
	return n, err
}

// startLook reports false if a look at this site goes on already, or has just
// ended.
func (m SiteManager) startLook(id string, pause time.Duration) bool {
	w := m.work()
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.looks[id]; l.running || !l.at.IsZero() && time.Since(l.at) < pause {
		return false
	}
	w.looks[id] = siteLook{running: true}
	return true
}

// ManagementWordPressLook starts one that goes on when the page is closed.
func (m SiteManager) ManagementWordPressLook(ctx context.Context, id string) (out management.WordPressState, err error) {
	var s site.Site
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		s = found
		return isWordPressSite(db, s)
	})
	if err != nil {
		return out, err
	}
	if m.startLook(s.ID, lookPause) {
		w := m.work()
		w.mu.Lock()
		base := w.base
		if base == nil {
			base = context.Background()
		}
		w.pending.Add(1)
		w.mu.Unlock()
		go func() { defer w.pending.Done(); _, _ = m.look(base, s) }()
	}
	return m.ManagementWordPress(ctx, id)
}

// isWordPressSite refuses every other site, and one without a version.
func isWordPressSite(db *inventory.Store, s site.Site) error {
	if err := appsReady(db); err != nil {
		return err
	}
	if s.WordPress.Mode == "" {
		return agent.Refusal("invalid")
	}
	if s.Revision == 0 || s.Active.Tree.WordPress == "" {
		return agent.Refusal("deployment_required")
	}
	return nil
}

// ManagementWordPress reads the panel of a site. It starts nothing.
func (m SiteManager) ManagementWordPress(ctx context.Context, id string) (out management.WordPressState, err error) {
	var s site.Site
	var n inventory.WordPressNews
	var checked time.Time
	var ask func(context.Context) (wordpress.Facts, error)
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) (e error) {
		s = found
		if e = isWordPressSite(db, s); e != nil {
			return e
		}
		if n, checked, e = db.WordPressNews(s); e != nil {
			return e
		}
		ask, _ = m.wordpressFacts(db, s)
		return nil
	})
	if err != nil {
		return out, err
	}
	var facts wordpress.Facts
	if ask != nil {
		// The page is useful without them, while the database is down for example.
		facts, err = ask(ctx)
		out.Known = err == nil
	}
	now, err := m.presentWordPress(s)
	if errors.Is(err, os.ErrNotExist) {
		err = errors.Join(filesChanging, err)
	}
	if err != nil {
		return out, err
	}
	out.Mode, out.Network, out.Updates, out.Administrator = s.WordPress.Mode, s.WordPress.Network, s.WordPress.Updates, s.WordPress.Administrator
	out.Version, out.PHP, out.Title, out.Email = now.Version, m.phpOf(s), facts.Title, facts.Email
	out.Administrators = append([]string{}, facts.Administrators...)
	out.Plugins, out.Themes, out.Changed = []management.WordPressItem{}, []management.WordPressItem{}, append([]string{}, n.Changed...)
	out.MoreChanged = n.More
	if n.Core == now.Version {
		out.Next = n.Next
	}
	for _, p := range now.Parts {
		item := management.WordPressItem{ID: p.ID, Name: p.Title, Version: p.Version, Active: facts.Active(p)}
		for _, v := range n.Parts {
			if v.Kind == p.Kind && v.ID == p.ID && v.Version == p.Version {
				item.Directory, item.Own, item.Next = !v.Own, v.Own, v.Next
			}
		}
		if p.Kind == wordpress.Theme {
			out.Themes = append(out.Themes, item)
		} else {
			out.Plugins = append(out.Plugins, item)
		}
	}
	if !checked.IsZero() {
		out.CheckedAt = checked.UTC().Format(time.RFC3339)
	}
	w := m.work()
	w.mu.Lock()
	l := w.looks[s.ID]
	w.mu.Unlock()
	out.Checking, out.CheckError = l.running, l.failed
	return out, nil
}

// wordpressTables says how to reach the tables of a site, with its own login.
func (m SiteManager) wordpressTables(db *inventory.Store, s site.Site) (server wordpressServer, password, prefix string, err error) {
	d := s.Database
	server, ok := m.tools.on(d.Engine).(wordpressServer)
	if !ok || d.Engine != site.MySQL || d.State != "complete" {
		return nil, "", "", errors.New("this site has no database of MySQL")
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return nil, "", "", err
	}
	defer clear(key)
	settings, err := db.Settings(s, s.Active.Config, key)
	if err != nil {
		return nil, "", "", err
	}
	password, err = db.DatabasePassword(key, s, d, false)
	return server, password, wordpress.TablePrefix(settings[wordpress.PrefixVariable].Value), err
}

// wordpressFacts prepares a question to the database of the site. The caller asks
// it without the inventory.
func (m SiteManager) wordpressFacts(db *inventory.Store, s site.Site) (func(context.Context) (wordpress.Facts, error), error) {
	server, password, prefix, err := m.wordpressTables(db, s)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (wordpress.Facts, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return server.WordPress(ctx, s.Database, password, prefix, s.WordPress.Administrator, s.WordPress.Network)
	}, nil
}

// ManagementPackages asks the directory for plugins or themes for a site.
func (m SiteManager) ManagementPackages(ctx context.Context, id string, in management.PackageSearch) (out management.WordPressPackages, err error) {
	var s site.Site
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		s = found
		return isWordPressSite(db, s)
	})
	if err != nil {
		return out, err
	}
	now, err := m.presentWordPress(s)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	list, err := m.wordpress().Search(ctx, in.Kind, in.Query)
	if err != nil {
		return out, wordpressRefusal(err)
	}
	php := m.phpOf(s)
	out.Items = []management.WordPressPackage{}
	for _, i := range list {
		p := management.WordPressPackage{ID: i.Name, Name: i.Title, Version: i.Version, Author: i.Author,
			Tested: i.Tested != "" && !older(wordpress.Line(i.Tested), wordpress.Line(now.Version))}
		_, p.Installed = part(now, in.Kind, i.Name)
		if older(php, i.PHP) {
			p.NeedsPHP = i.PHP
		}
		if older(now.Version, i.Needs) {
			p.NeedsWordPress = i.Needs
		}
		for _, other := range i.Plugins {
			if _, there := part(now, wordpress.Plugin, other); !there && other != i.Name && !slices.Contains(p.Also, other) {
				p.Also = append(p.Also, other)
			}
		}
		out.Items = append(out.Items, p)
	}
	return out, nil
}

// ownQueue is the part of the queue that takes work of Keelstead itself.
type ownQueue interface {
	Accepts() bool
	SubmitOwn(agent.Request, agent.Binding) (agent.Job, error)
}

func (m SiteManager) watchWordPress(ctx context.Context, tick <-chan time.Time, q ownQueue) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			_ = m.checkWordPress(ctx, q, time.Now())
		}
	}
}

// checkWordPress asks about each running WordPress twice a day, and installs its
// security releases. While the queue is paused it does nothing: somebody upgrades
// this server.
func (m SiteManager) checkWordPress(ctx context.Context, q ownQueue, now time.Time) error {
	type known struct {
		site    site.Site
		news    inventory.WordPressNews
		checked time.Time
	}
	if !q.Accepts() {
		return nil
	}
	var items []known
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, err := db.AppsReady()
		if err != nil || !ready {
			return err
		}
		sites, err := db.Sites()
		if err != nil {
			return err
		}
		for _, s := range sites {
			if isWordPressSite(db, s) != nil || s.Stopped {
				continue
			}
			n, checked, err := db.WordPressNews(s)
			if err != nil {
				return err
			}
			items = append(items, known{s, n, checked})
		}
		return nil
	})
	failed := []error{err}
	for _, k := range items {
		if ctx.Err() != nil || !q.Accepts() {
			break
		}
		if now.Sub(k.checked) >= lookPeriod && m.startLook(k.site.ID, lookAgain) {
			if k.news, err = m.look(ctx, k.site); err != nil {
				failed = append(failed, err)
				continue
			}
		}
		if mayUpdate(k.site, k.news, now) {
			failed = append(failed, m.securityRelease(ctx, k.site, k.news, q, now))
		}
	}
	return errors.Join(failed...)
}

func mayUpdate(s site.Site, n inventory.WordPressNews, now time.Time) bool {
	if !ownWordPress(s) || !s.WordPress.Updates || s.EnvironmentName != "production" || s.Candidate.Open() || n.Security == "" {
		return false
	}
	have, err := wordpress.ReadContents(s.Active.Tree.WordPress)
	if err != nil || have.Version != n.Core || !older(have.Version, n.Security) {
		return false
	}
	return n.Tried != n.Security || n.Tries < securityTries && now.Sub(n.TriedAt) >= securityPause
}

// securityRelease makes the new version and queues its update with a backup, as
// the dashboard does. The version online is not touched before that job.
func (m SiteManager) securityRelease(ctx context.Context, s site.Site, n inventory.WordPressNews, q ownQueue, now time.Time) error {
	if n.Tried != n.Security {
		n.Tried, n.Tries = n.Security, 0
	}
	n.Tries, n.TriedAt = n.Tries+1, now
	err := m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error { return db.SaveWordPressNews(s, n, false) })
	if err != nil {
		return err
	}
	o, err := m.asked(ctx, withID(s.ID), management.CheckInput{Source: management.SourceWordPress, Changes: []management.WordPressChange{{Kind: wordpress.Core, Action: management.UpdatePart}}})
	if err != nil {
		return err
	}
	o.rec.Security = true
	r, err := m.openCheck(ctx, o)
	if err != nil {
		return err
	}
	if err = r.run(ctx); err != nil {
		return err
	}
	if r.rec.View.State != "ready" {
		return errors.New("the security release of WordPress is not ready")
	}
	in := management.Selection{Prepared: r.rec.View.ID, Backup: true}
	p, b, err := m.ManagementDeployment(ctx, s.ID, "update", in)
	if err != nil {
		return err
	}
	if p.Publish || len(p.Missing) > 0 || p.Revision != s.Revision {
		return agent.Refusal("stale_plan")
	}
	if code := management.Refused(p); code != "" {
		return agent.Refusal(code)
	}
	_, err = q.SubmitOwn(agent.Request{ID: uuid.NewString(), Operation: "update", Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Selection: &in}, b)
	return err
}

// ownUpdate limits the jobs of Keelstead itself to what it may do without asking:
// a security release of a site that still wants them.
func (m SiteManager) ownUpdate(ctx context.Context, db *inventory.Store, s site.Site, r agent.Request) error {
	if r.Operation != "update" || !ownWordPress(s) || !s.WordPress.Updates {
		return wordpressUpdatesOff
	}
	f, err := m.chosenFiles(ctx, db, s, r.Selection.Prepared)
	if err == nil && !f.record.Security {
		err = agent.Refusal("invalid")
	}
	return err
}

const wordpressUpdatesOff = agent.Refusal("wordpress_updates_off")
