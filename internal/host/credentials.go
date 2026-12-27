// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// loginTime bounds the check of a new login. The job holds the writer.
const loginTime = 10 * time.Second

// logins gives Docker the saved login for an image. It is used by every
// lookup and download, whoever asked for it.
type logins struct{ m SiteManager }

// A caller that already has the inventory open passes it on. A restore also
// passes the key, because its inventory is not the one of the server yet.
type loginStore struct {
	db  *inventory.Store
	key []byte
}
type loginKey struct{}

// withSaved is the engine that knows the saved logins.
func (m SiteManager) withSaved(d *engine.Docker) *engine.Docker { return d.With(logins{m}) }

func withLogins(ctx context.Context, db *inventory.Store, key []byte) context.Context {
	return context.WithValue(ctx, loginKey{}, loginStore{db, key})
}

func (l logins) For(ctx context.Context, repository string) (out engine.Login, err error) {
	s, _ := ctx.Value(loginKey{}).(loginStore)
	find := func(db *inventory.Store) error {
		list, e := db.Credentials(ctx)
		if e != nil {
			return e
		}
		c := inventory.CredentialFor(list, repository)
		if c.ID == "" {
			return nil
		}
		key := s.key
		if key == nil {
			if key, e = os.ReadFile(l.m.host.key()); e != nil {
				return e
			}
			defer clear(key)
		}
		token, e := db.Secret(key, inventory.CredentialScope(c.ID))
		if e != nil {
			return e
		}
		defer clear(token)
		out = engine.Login{ID: c.ID, Registry: c.Registry, Username: c.Username, Token: string(token)}
		return nil
	}
	if s.db != nil {
		return out, find(s.db)
	}
	err = l.m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error { return find(db) })
	return out, err
}

// Checked is a note for the operator. No lookup or download fails or waits
// because it cannot be written.
func (l logins) Checked(ctx context.Context, id string, works bool) {
	if s, ok := ctx.Value(loginKey{}).(loginStore); ok {
		if s.key == nil {
			_ = s.db.CheckedCredential(ctx, id, works)
		}
		return
	}
	if busy, err := tryLock(l.m.host.data); err != nil || busy == nil {
		return
	} else {
		busy.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	_ = l.m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error {
		return db.CheckedCredential(ctx, id, works)
	})
}

func credentialUse(c inventory.Credential) management.CredentialUse {
	return management.CredentialUse{ID: c.ID, Registry: c.Registry, Owner: c.Path, LastCheck: lastCheck(c)}
}

func lastCheck(c inventory.Credential) string {
	switch c.Result {
	case "":
		return "none"
	case inventory.CredentialOK:
		return "ok"
	}
	return "refused"
}

// loginFor names the registry of an image, and the saved login if there is one.
func loginFor(ctx context.Context, db *inventory.Store, repository string) (management.CredentialUse, error) {
	registry, _, _ := strings.Cut(repository, "/")
	list, err := db.Credentials(ctx)
	if c := inventory.CredentialFor(list, repository); c.ID != "" {
		return credentialUse(c), nil
	}
	return management.CredentialUse{Registry: registry}, err
}

// ImageCredential contacts nobody.
func (m SiteManager) ImageCredential(ctx context.Context, image string) (use management.CredentialUse, err error) {
	ref, err := site.ParseImage(image)
	if err != nil {
		return use, err
	}
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		use, e = loginFor(ctx, db, ref.Repository)
		return
	})
	return use, err
}

func (m SiteManager) SiteCredential(ctx context.Context, id string) (use management.CredentialUse, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.ActiveEnvironment(ctx, id)
		if e == nil && s.Repository != "" {
			use, e = loginFor(ctx, db, s.Repository)
		}
		return e
	})
	return use, err
}

// ManagementCredentials is the list for the dashboard. It has no token.
func (m SiteManager) ManagementCredentials(ctx context.Context) (out management.CredentialList, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if e := credentialsReady(db); e != nil {
			return e
		}
		list, e := db.Credentials(ctx)
		if e != nil {
			return e
		}
		sites, e := db.Sites()
		if e != nil {
			return e
		}
		for _, c := range list {
			out.Items = append(out.Items, management.SavedCredential{ID: c.ID, Registry: c.Registry, Owner: c.Path, Username: c.Username,
				CreatedAt: retiredAt(c.Created), ChangedAt: retiredAt(c.Changed), LastCheck: lastCheck(c), CheckedAt: retiredAt(c.Checked), Sites: credentialSites(list, c.ID, sites)})
		}
		return nil
	})
	return out, err
}

func credentialsReady(db *inventory.Store) error {
	v, err := db.BackupSchema()
	if err == nil && v < inventory.ServingSchemaVersion {
		err = agent.Refusal("upgrade_required")
	}
	return err
}

// credentialSites names the sites that download with this login. Another one
// with a longer path takes a site away from it.
func credentialSites(list []inventory.Credential, id string, sites []site.Site) []string {
	names := []string{}
	for _, s := range sites {
		if s.Repository != "" && inventory.CredentialFor(list, s.Repository).ID == id {
			names = append(names, s.Domain)
		}
	}
	return names
}

func (m SiteManager) credentialReview(ctx context.Context, db *inventory.Store, h inventory.Server, id, op string, in management.Selection) (p management.DeploymentPlan, b agent.Binding, err error) {
	if id != "" && id != h.ID {
		return p, b, agent.Refusal("invalid")
	}
	if err = credentialsReady(db); err != nil {
		return p, b, err
	}
	b = agent.Binding{Server: h.ID, Environment: h.ID}
	if b.Inventory, err = db.InventoryID(); err != nil {
		return p, b, err
	}
	list, err := db.Credentials(ctx)
	if err != nil {
		return p, b, err
	}
	p = management.DeploymentPlan{Action: op, Domain: "SERVER", ServerID: h.ID}
	at := slices.IndexFunc(list, func(c inventory.Credential) bool {
		if op == "credential-add" {
			return c.Registry == in.Registry && c.Path == in.Owner
		}
		return c.ID == in.Credential
	})
	var c inventory.Credential
	switch {
	case op == "credential-add" && at >= 0:
		return p, b, agent.Refusal("credential_exists")
	case op == "credential-add":
		c = inventory.Credential{Registry: in.Registry, Path: in.Owner}
	case at < 0:
		return p, b, agent.Refusal("not_found")
	default:
		c = list[at]
		sites, e := db.Sites()
		if e != nil {
			return p, b, e
		}
		p.Sites = credentialSites(list, c.ID, sites)
	}
	use := credentialUse(c)
	if use.LastCheck = ""; at >= 0 {
		use.LastCheck = lastCheck(c)
	}
	p.Credential = &use
	p.Plan = planHash("credential/v1", op, b, c.ID, c.Registry, c.Path, c.Username, c.Changed, in.Username, p.Sites)
	return p, b, nil
}

// credentialRequest saves the change together with the answer to its request.
// Until then nothing is written, wherever it stops.
func (m SiteManager) credentialRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.changeCredential(ctx, db, r.Operation, *r.Selection)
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
	switch {
	case errors.As(err, &code):
		out.Info = string(code)
	case errors.Is(err, engine.ErrCredential):
		out.Info = "credential_refused"
	case errors.Is(err, engine.ErrRegistry):
		out.Info = "registry_unreachable"
	case errors.Is(err, site.ErrConflict):
		out.Info = "credential_exists"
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

func (m SiteManager) changeCredential(ctx context.Context, db *inventory.Store, op string, in management.Selection) error {
	if op == "credential-remove" {
		return db.RemoveCredential(ctx, in.Credential)
	}
	l := engine.Login{ID: in.Credential, Registry: in.Registry, Username: in.Username, Token: *in.Token}
	if op == "credential-replace" {
		list, err := db.Credentials(ctx)
		if err != nil {
			return err
		}
		at := slices.IndexFunc(list, func(c inventory.Credential) bool { return c.ID == in.Credential })
		if at < 0 {
			return site.ErrMissing
		}
		l.Registry = list[at].Registry
	}
	if err := m.checkLogin(ctx, l); err != nil {
		return err
	}
	key, err := os.ReadFile(m.host.key())
	if err != nil {
		return err
	}
	defer clear(key)
	if op == "credential-replace" {
		return db.ReplaceCredential(ctx, key, l.ID, l.Username, l.Token)
	}
	return db.AddCredential(ctx, key, inventory.Credential{ID: uuid.NewString(), Registry: in.Registry, Path: in.Owner, Username: in.Username}, l.Token)
}

func (m SiteManager) checkLogin(ctx context.Context, l engine.Login) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	registry, ok := d.(interface {
		Login(context.Context, engine.Login) error
	})
	if !ok {
		return errors.New("registry login unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, loginTime)
	defer cancel()
	return registry.Login(ctx, l)
}

// needsLogin names the saved login that this work could use for a download.
// Everything else keeps working without two-factor login: rollback, restart,
// limits, backup and CI. A site must stay repairable.
func needsLogin(ctx context.Context, db *inventory.Store, p *management.DeploymentPlan) error {
	switch p.Action {
	case "setup", "setup-continue", "update", "launch", "stage-launch", "stage-promote":
	default:
		return nil
	}
	if p.Repository == "" {
		return nil
	}
	use, err := loginFor(ctx, db, p.Repository)
	if err == nil && use.ID != "" {
		p.Credential = &use
	}
	return err
}

// pullRefusal is the code for a download that the registry refused.
func pullRefusal(err error) string {
	switch {
	case errors.Is(err, engine.ErrCredential):
		return "credential_refused"
	case errors.Is(err, engine.ErrImagePrivate):
		return "image_private"
	}
	return ""
}

// recordedImage finds an image that ran here before, after the registry
// refused it. A removed or expired login must not stop work on a site that
// is online.
func recordedImage(ctx context.Context, d candidateEngine, image string, refusal error, recorded ...string) (string, error) {
	if pullRefusal(refusal) == "" {
		return "", refusal
	}
	for _, id := range recorded {
		if id != "" && d.LocalImage(ctx, image, id) == nil {
			return id, nil
		}
	}
	return "", refusal
}
