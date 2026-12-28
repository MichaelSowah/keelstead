// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/github"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) gitHub() github.Client { return github.Client{Transport: m.tools.github} }

// accessNote is what became known about an access secret since it was saved. It
// is only a note for the operator, so losing it does no harm.
type accessNote struct {
	At     time.Time
	Result string
	// Sites used it for the packages of their last check.
	Sites []string `json:",omitempty"`
}

func (l layout) accessNotes() string { return filepath.Join(l.incoming(), "access.json") }

func (l layout) readAccessNotes() map[string]accessNote {
	notes := map[string]accessNote{}
	if raw, err := os.ReadFile(l.accessNotes()); err != nil || json.Unmarshal(raw, &notes) != nil || notes == nil {
		return map[string]accessNote{}
	}
	return notes
}

// noteAccess never fails and never waits long.
func (l layout) noteAccess(ctx context.Context, change func(map[string]accessNote)) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	done, err := l.openIncoming(ctx)
	if err != nil {
		return
	}
	defer done()
	notes := l.readAccessNotes()
	change(notes)
	if raw, err := json.Marshal(notes); err == nil {
		_ = publishWith(l.accessNotes(), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
	}
}

// checkedAccess keeps what GitHub or a package host said about a secret.
func (l layout) checkedAccess(ctx context.Context, id string, err error) {
	result := "ok"
	if err != nil {
		var refused *github.Error
		if !errors.As(err, &refused) || refused.Code != github.TokenRefused && refused.Code != github.PendingApproval {
			return // It says nothing about the token.
		}
		result = refused.Code
	}
	l.noteAccess(ctx, func(all map[string]accessNote) {
		n := all[id]
		n.At, n.Result = time.Now().UTC(), result
		all[id] = n
	})
}

// lastAccessCheck prefers a note that is newer than the secret itself. GitHub
// accepted a token when it was saved. Nobody can ask a package host that.
func lastAccessCheck(a inventory.AccessSecret, n accessNote) (result, at string) {
	saved, _ := time.Parse(time.DateTime, a.Saved)
	switch {
	case n.Result != "" && !n.At.Before(saved):
		return n.Result, n.At.UTC().Format(time.RFC3339)
	case a.Kind == inventory.AccessGitHub && a.Token:
		return "ok", utc(a.Saved)
	}
	return "none", ""
}

func accessUse(a inventory.AccessSecret, n accessNote) management.AccessUse {
	last, _ := lastAccessCheck(a, n)
	return management.AccessUse{ID: a.ID, Kind: a.Kind, Name: a.Name, Token: a.Token, LastCheck: last}
}

// accessSites names the sites whose repository or packages need this secret.
func accessSites(a inventory.AccessSecret, n accessNote, sites []site.Site, sources map[string]site.Source) []string {
	names := []string{}
	for _, s := range sites {
		owner, _, _ := strings.Cut(sources[s.ID].Repository, "/")
		if a.Kind == inventory.AccessGitHub && owner != "" && strings.EqualFold(owner, a.Name) || a.Kind == inventory.AccessComposer && slices.Contains(n.Sites, s.ID) {
			names = append(names, s.Domain)
		}
	}
	return names
}

// ManagementAccess is the list for the dashboard. It has no token.
func (m SiteManager) ManagementAccess(ctx context.Context) (out management.AccessList, err error) {
	out.Items = []management.SavedAccess{}
	notes := m.host.readAccessNotes()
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
			n := notes[a.ID]
			row := management.SavedAccess{AccessUse: accessUse(a, n), Username: a.Username, SavedAt: utc(a.Saved), Sites: accessSites(a, n, sites, sources)}
			_, row.CheckedAt = lastAccessCheck(a, n)
			out.Items = append(out.Items, row)
		}
		return nil
	})
	return out, err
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
	var note accessNote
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
		note = m.host.readAccessNotes()[a.ID]
		p.Sites = accessSites(a, note, sites, sources)
	}
	if a.Kind == inventory.AccessGitHub && op != management.RemoveAccess && (!in.WithToken || in.Username != "") {
		return p, b, agent.Refusal("invalid")
	}
	use := accessUse(a, note)
	if a.ID == "" {
		use.LastCheck = ""
	}
	if op != management.RemoveAccess {
		use.Token = in.WithToken // What the change leaves.
	}
	p.Access = &use
	// The list of sites is only a hint here. A check that runs meanwhile may
	// change it, and must not make this review stale.
	p.Plan = planHash("access/v1", op, b, a.ID, a.Kind, a.Name, a.Username, a.Saved, a.Token, in.Username, in.WithToken)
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
	return db.AddAccess(ctx, key, inventory.AccessSecret{ID: uuid.NewString(), Kind: in.Kind, Name: in.Name, Username: in.Username}, in.Secret)
}

// savedAccess reads the secret of an owner or a host. Its ID is empty if there
// is none. The caller clears the token.
func (m SiteManager) savedAccess(ctx context.Context, kind, name string) (a inventory.AccessSecret, token []byte, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		list, e := db.AccessSecrets(ctx)
		if e != nil {
			return e
		}
		if a = inventory.AccessFor(list, kind, name); !a.Token {
			return nil
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		defer clear(key)
		token, e = db.Secret(key, inventory.AccessScope(a.ID))
		return e
	})
	return a, token, err
}
