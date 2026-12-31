// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// commitsAge is how old a list may be when somebody opens Deployments. All
	// sites together have only 60 requests an hour without a token.
	commitsAge = 5 * time.Minute
	// commitsPause also holds for the button.
	commitsPause = 10 * time.Second
	// lookupTime ends before the answer of the control socket has to be there.
	lookupTime = 4 * time.Second
)

// commitCache remembers the last answer for each site, and until when GitHub
// refuses requests. It is empty after a restart of the agent.
type commitCache struct {
	mu      sync.Mutex
	lists   map[string]commitAnswer
	limited map[string]time.Time
}

type commitAnswer struct {
	source  site.Source
	at      time.Time
	commits []github.Commit
}

// ask runs one request to GitHub with the token of the owner, if one is saved.
// While GitHub refuses requests, none is sent.
func (m SiteManager) ask(ctx context.Context, repository string, run func(c github.Client, token string) error) error {
	owner, _, _ := strings.Cut(repository, "/")
	a, _, token, err := m.savedAccess(ctx, inventory.AccessGitHub, owner)
	if err != nil {
		return err
	}
	defer clear(token)
	cache := &m.work().commits
	cache.mu.Lock()
	until := cache.limited[a.ID]
	cache.mu.Unlock()
	if time.Now().Before(until) {
		return &github.Error{Code: github.RateLimited, Until: until}
	}
	err = run(m.gitHub(), string(token))
	if a.Token {
		m.checkedAccess(ctx, a, err)
	}
	var refused *github.Error
	if errors.As(err, &refused) && refused.Code == github.RateLimited {
		cache.mu.Lock()
		if cache.limited == nil {
			cache.limited = map[string]time.Time{}
		}
		cache.limited[a.ID] = refused.Until
		cache.mu.Unlock()
	}
	return err
}

// ManagementCommits lists the new commits of the branch of a site.
func (m SiteManager) ManagementCommits(ctx context.Context, id string, now bool) (out management.CommitList, err error) {
	var s site.Site
	var source site.Source
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) (e error) {
		s = found
		if e = takesRepository(db, s); e == nil {
			source, e = db.FileSource(s.ID)
		}
		return
	})
	if err != nil {
		return out, err
	}
	if source.Repository == "" {
		return out, agent.Refusal("no_repository")
	}
	cache := &m.work().commits
	cache.mu.Lock()
	last := cache.lists[s.ID]
	cache.mu.Unlock()
	limit := commitsAge
	if now {
		limit = commitsPause
	}
	if last.source != source || time.Since(last.at) >= limit {
		ctx, cancel := context.WithTimeout(ctx, lookupTime)
		defer cancel()
		if last.source != source {
			last = commitAnswer{source: source}
		}
		err = m.ask(ctx, source.Repository, func(c github.Client, token string) (e error) {
			last.commits, e = c.Newest(ctx, source.Repository, source.Branch, token, last.commits)
			return
		})
		if err != nil {
			return out, checkRefusal(err)
		}
		last.at = time.Now()
		cache.mu.Lock()
		if cache.lists == nil {
			cache.lists = map[string]commitAnswer{}
		}
		cache.lists[s.ID] = last
		cache.mu.Unlock()
	}
	out = management.CommitList{Repository: source.Repository, Branch: source.Branch, Items: []management.Commit{}, CheckedAt: last.at.UTC().Format(time.RFC3339)}
	online := slices.IndexFunc(last.commits, func(c github.Commit) bool { return c.ID == s.Active.Revision() })
	list := last.commits
	if online >= 0 {
		one := commitRow(source.Repository, list[online])
		one.Online = true
		out.Online, list = &one, list[:online]
	}
	out.More = online < 0 && len(list) == github.Commits
	for _, c := range list {
		out.Items = append(out.Items, commitRow(source.Repository, c))
	}
	return out, nil
}

// justListed reports whether the last list of commits is still good and has
// this one.
func (m SiteManager) justListed(id string, from site.Source, commit string) bool {
	cache := &m.work().commits
	cache.mu.Lock()
	defer cache.mu.Unlock()
	last := cache.lists[id]
	return last.source == from && time.Since(last.at) < commitsAge && slices.ContainsFunc(last.commits, func(c github.Commit) bool { return c.ID == commit })
}

func commitRow(repository string, c github.Commit) management.Commit {
	return management.Commit{ID: c.ID, ShortID: c.ID[:7], Message: c.Message, Author: c.Author, At: c.At.UTC().Format(time.RFC3339), URL: github.Address(repository, c.ID)}
}

// takesFiles refuses a site that cannot run files, and an older inventory.
func takesFiles(db *inventory.Store, s site.Site) error {
	rules, ok := s.FileRules()
	switch ready, err := db.FilesReady(); {
	case err != nil:
		return err
	case !ready:
		return folderRefusal(site.FilesUpgrade)
	case !ok:
		return folderRefusal(site.FilesType)
	case s.Active.ID != "" && !s.Active.FromFiles() && !rules.Public:
		return folderRefusal(site.FilesImage)
	}
	return folderRefusal(db.FilesReadyFor(s))
}

func (m SiteManager) filesReady(ctx context.Context) error {
	return m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if ready, err := db.FilesReady(); err != nil {
			return err
		} else if !ready {
			return folderRefusal(site.FilesUpgrade)
		}
		return nil
	})
}

func takesRepository(db *inventory.Store, s site.Site) error { return takesFrom(db, s, "github") }

func takesFrom(db *inventory.Store, s site.Site, origin string) error {
	if err := takesFiles(db, s); err != nil {
		return err
	}
	if rules, _ := s.FileRules(); !rules.From(origin) {
		return folderRefusal(site.FilesType)
	}
	return nil
}

// sourcePlan is the review of another repository, branch or project folder.
func sourcePlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if in.Source == nil || s.EnvironmentName != "production" {
		return p, agent.Refusal("invalid")
	}
	if err := takesRepository(db, s); err != nil {
		return p, err
	}
	old, err := db.FileSource(s.ID)
	if err != nil {
		return p, err
	}
	next := *in.Source
	p.CurrentSource, p.Source = &old, &next
	p.Plan = planHash("source/v1", b.Server, b.Inventory, s.ID, s.Revision, old, next)
	return p, nil
}

func (m SiteManager) saveSource(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		old, err := db.FileSource(s.ID)
		if err != nil {
			return err
		}
		return db.SaveSource(s, *r.Selection.Source, old)
	})
}
