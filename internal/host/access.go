// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) gitHub() github.Client { return github.Client{Transport: m.tools.github} }

// checkedAccess keeps what GitHub said about a token. It is a note for the
// operator, so nothing fails or waits because it cannot be written.
func (m SiteManager) checkedAccess(ctx context.Context, a inventory.AccessSecret, err error) {
	result := inventory.AccessOK
	if err != nil {
		var refused *github.Error
		if !errors.As(err, &refused) || refused.Code != github.TokenRefused && refused.Code != github.PendingApproval {
			return // It says nothing about the token.
		}
		result = refused.Code
	}
	if busy, err := tryLock(m.host.data); err != nil || busy == nil {
		return
	} else {
		busy.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	_ = m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error { return db.CheckedAccess(ctx, a, result) })
}

func accessUse(a inventory.AccessSecret) management.AccessUse {
	return management.AccessUse{ID: a.ID, Kind: a.Kind, Name: a.Name, Token: a.Token, LastCheck: cmp.Or(a.Result, "none")}
}

// accessSites names the sites whose repository or packages need this secret.
func accessSites(a inventory.AccessSecret, sites []site.Site, sources map[string]site.Source) []string {
	names := []string{}
	for _, s := range sites {
		owner, _, _ := strings.Cut(sources[s.ID].Repository, "/")
		if a.Kind == inventory.AccessGitHub && owner != "" && strings.EqualFold(owner, a.Name) || slices.Contains(a.Sites, s.ID) {
			names = append(names, s.Domain)
		}
	}
	return names
}

// ManagementAccess is the list for the dashboard. It has no token.
func (m SiteManager) ManagementAccess(ctx context.Context) (out management.AccessList, err error) {
	out.Items = []management.SavedAccess{}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		ready, e := db.FilesReady()
		if e == nil && !ready {
			out.Upgrade, e = db.NextStep()
			return e
		}
		if e != nil {
			return e
		}
		list, sites, sources, e := accessFacts(ctx, db)
		if e != nil {
			return e
		}
		for _, a := range list {
			row := management.SavedAccess{AccessUse: accessUse(a), SavedAt: utc(a.Saved), Sites: accessSites(a, sites, sources)}
			if a.Checked != "" {
				row.CheckedAt = utc(a.Checked)
			}
			if a.Kind == inventory.AccessComposer {
				// One that cannot be decrypted any more is only without its user name,
				// so that it can still be replaced or removed.
				user, token, _ := m.accessLogin(db, a)
				clear(token)
				row.Username = user
			}
			out.Items = append(out.Items, row)
		}
		return nil
	})
	return out, err
}

// accessLogin has no token if none is saved.
func (m SiteManager) accessLogin(db *inventory.Store, a inventory.AccessSecret) (user string, token []byte, err error) {
	if !a.Token {
		return "", nil, nil
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return "", nil, err
	}
	defer clear(key)
	return db.AccessLogin(key, a.ID)
}

func accessFacts(ctx context.Context, db *inventory.Store) (list []inventory.AccessSecret, sites []site.Site, sources map[string]site.Source, err error) {
	if list, err = db.AccessSecrets(ctx); err != nil {
		return
	}
	if sites, err = db.Sites(); err != nil {
		return
	}
	sources, err = db.FileSources(ctx)
	return
}

func (m SiteManager) accessReview(ctx context.Context, db *inventory.Store, h inventory.Server, id, op string, in management.Selection) (p management.DeploymentPlan, b agent.Binding, err error) {
	if id != "" && id != h.ID {
		return p, b, agent.Refusal("invalid")
	}
	if ready, e := db.FilesReady(); e != nil {
		return p, b, e
	} else if !ready {
		return p, b, folderRefusal(site.FilesUpgrade)
	}
	b = agent.Binding{Server: h.ID, Environment: h.ID}
	if b.Inventory, err = db.InventoryID(); err != nil {
		return p, b, err
	}
	list, sites, sources, err := accessFacts(ctx, db)
	if err != nil {
		return p, b, err
	}
	p = management.DeploymentPlan{Action: op, Domain: "SERVER", ServerID: h.ID}
	var a inventory.AccessSecret
	if op == management.AddAccess {
		if inventory.AccessFor(list, in.Kind, in.Name).ID != "" {
			return p, b, agent.Refusal("access_exists")
		}
		a = inventory.AccessSecret{Kind: in.Kind, Name: in.Name}
	} else {
		at := slices.IndexFunc(list, func(a inventory.AccessSecret) bool { return a.ID == in.Credential })
		if at < 0 {
			return p, b, agent.Refusal("not_found")
		}
		a = list[at]
		p.Sites = accessSites(a, sites, sources)
	}
	if a.Kind == inventory.AccessGitHub && op != management.RemoveAccess && (!in.WithToken || in.Username != "") {
		return p, b, agent.Refusal("invalid")
	}
	if in.Username != "" && !in.WithToken {
		return p, b, agent.Refusal("invalid") // A user name alone opens nothing.
	}
	use := accessUse(a)
	if a.ID == "" {
		use.LastCheck = ""
	}
	if op != management.RemoveAccess {
		use.Token = in.WithToken // What the change leaves.
	}
	p.Access = &use
	// The list of sites is only a hint here. A check that runs meanwhile may
	// change it, and must not make this review stale.
	p.Plan = planHash("access/v1", op, b, a.ID, a.Kind, a.Name, a.Saved, a.Token, in.Username, in.WithToken)
	return p, b, nil
}

// accessRequest saves the change together with the answer to its request. Until
// then nothing is written, wherever it stops.
func (m SiteManager) accessRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.changeAccess(ctx, db, r.Operation, *r.Selection)
	if err == nil {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	// A failed commit does not say whether it happened.
	if state, info, e := db.RequestOutcome(r.ID); e != nil {
		return interrupted
	} else if state != "started" {
		return agent.Result{State: state, Info: info}
	}
	out := agent.Result{State: agent.Failed, Info: "unavailable"}
	var code agent.Refusal
	var refused *github.Error
	switch {
	case errors.As(err, &code):
		out.Info = string(code)
	case errors.As(err, &refused):
		out.Info = refused.Code
	case errors.Is(err, site.ErrConflict):
		out.Info = "access_exists"
	case errors.Is(err, site.ErrMissing):
		out.Info = "not_found"
	case storageError(err):
		out.Info = "storage"
	}
	if db.FinishRequest(out.State, out.Info) != nil {
		return interrupted
	}
	return out
}

func (m SiteManager) changeAccess(ctx context.Context, db *inventory.Store, op string, in management.Selection) error {
	if op == management.RemoveAccess {
		return db.RemoveAccess(ctx, in.Credential)
	}
	if in.WithToken != (len(in.Secret) > 0) {
		return agent.Refusal("draft_expired") // The agent was started again meanwhile.
	}
	kind := in.Kind
	if op == management.ReplaceAccess {
		list, err := db.AccessSecrets(ctx)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(list, func(a inventory.AccessSecret) bool { return a.ID == in.Credential })
		if at < 0 {
			return site.ErrMissing
		}
		kind = list[at].Kind
	}
	if kind == inventory.AccessComposer && in.WithToken {
		if err := composer.CheckSecret(in.Secret); err != nil {
			return errors.Join(agent.Refusal("invalid"), err)
		}
	}
	if kind == inventory.AccessGitHub {
		check, cancel := context.WithTimeout(ctx, loginTime)
		defer cancel()
		if err := m.gitHub().CheckToken(check, string(in.Secret)); err != nil {
			return err
		}
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	if op == management.ReplaceAccess {
		return db.ReplaceAccess(ctx, key, in.Credential, in.Username, in.Secret)
	}
	return db.AddAccess(ctx, key, inventory.AccessSecret{ID: uuid.NewString(), Kind: in.Kind, Name: in.Name}, in.Username, in.Secret)
}

// savedAccess reads the secret of an owner or a host. Its ID is empty if there
// is none. The caller clears the token.
func (m SiteManager) savedAccess(ctx context.Context, kind, name string) (a inventory.AccessSecret, user string, token []byte, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		list, e := db.AccessSecrets(ctx)
		if e != nil {
			return e
		}
		a = inventory.AccessFor(list, kind, name)
		user, token, e = m.accessLogin(db, a)
		return e
	})
	return a, user, token, err
}
