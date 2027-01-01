// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	addressLife = 30 * time.Minute
	// previewLimit bounds each list below. The oldest entry of the session that has
	// most makes room, so nobody closes the previews of somebody else.
	previewLimit = 64
)

// previews lives in memory only. A restarted agent closes every preview and
// forgets every offered address. The dashboard session decides everything
// else: an entry whose session has ended opens nothing.
type previews struct {
	access, addresses []pass
}

// pass is a value known by its digest, for one session and one address. An
// address can pass to another site, so access also names the site itself.
type pass struct {
	value, session [32]byte
	host, site     string
	// panel is the public address where it was opened, or empty for the tunnel.
	panel string
	until time.Time
	// generation is that of the account. After a change of its role or its sites
	// the person asks for access again.
	generation int64
}

func (a *authenticator) grantPass(list *[]pass, p pass) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	kept := (*list)[:0]
	for _, old := range *list {
		if old.until.After(now) {
			kept = append(kept, old)
		}
	}
	if len(kept) >= previewLimit {
		of, most := map[[32]byte]int{}, kept[0].session
		for _, old := range kept {
			if of[old.session]++; of[old.session] > of[most] {
				most = old.session
			}
		}
		i := slices.IndexFunc(kept, func(old pass) bool { return old.session == most })
		kept = slices.Delete(kept, i, i+1)
	}
	*list = append(kept, p)
}

func (a *authenticator) findPass(list *[]pass, value [32]byte) (pass, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range *list {
		if p.value == value {
			return p, p.until.After(a.now())
		}
	}
	return pass{}, false
}

func (a *authenticator) closePreviewsLocked(session [32]byte) {
	for _, list := range []*[]pass{&a.previews.access, &a.previews.addresses} {
		*list = slices.DeleteFunc(*list, func(p pass) bool { return p.session == session })
	}
}

// previewVisit answers for a private address, never for the dashboard. It
// neither extends the session nor tells why it refused. Caddy names the site
// it is about to serve, so access to an earlier site at that address ends.
func (a *authenticator) previewVisit(ctx context.Context, r management.Request) (management.Response, error) {
	name, panel, ok := a.guardedName(r.Host)
	if !ok || a.authority() == "" {
		return a.deny(ctx, "origin"), nil
	}
	if panel != "" {
		if code, err := a.fromOutside(ctx, &r, true); err != nil {
			return management.Response{}, err
		} else if code != "" {
			return a.deny(ctx, "origin"), nil
		}
	}
	p, ok := a.findPass(&a.previews.access, digest(r.Session))
	if ok = ok && p.host == name && p.panel == panel; ok && p.site != r.Target {
		a.mu.Lock()
		a.previews.access = slices.DeleteFunc(a.previews.access, func(old pass) bool { return old.value == p.value })
		a.mu.Unlock()
		ok = false
	}
	if !ok {
		return a.deny(ctx, "session"), nil
	}
	same := false
	actor, _, err := a.authenticated(ctx, p.session, false)
	if err == nil {
		err = a.s.db.QueryRowContext(ctx, "SELECT generation=? FROM active_accounts WHERE id=?", p.generation, actor).Scan(&same)
	}
	if err == nil && !same {
		err = sql.ErrNoRows
	}
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	return management.Response{Code: "preview_ok"}, err
}

type previewHost interface {
	// ManagementPreview returns the address of a running private site or copy.
	ManagementPreview(context.Context, string) (string, error)
}

// previewRequest serves the dashboard: access to a private site, or a
// temporary address for a new one. The browser that visits the site made its
// own secret and showed the dashboard page the digest. The page approves that
// digest here with its session, so the secret never leaves its cookie.
func (a *authenticator) previewRequest(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	open := r.Action == "preview_open"
	if open != backup.ValidID(r.Target) || !open && r.Target != "" || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	var browser [32]byte
	raw, err := base64.RawURLEncoding.Strict().DecodeString(r.Challenge)
	if copy(browser[:], raw) != len(raw) || open != (err == nil && len(raw) == len(browser)) || !open && r.Challenge != "" {
		return a.deny(ctx, "invalid"), nil
	}
	if !open {
		name := site.NewPreviewHost()
		a.grantPass(&a.previews.addresses, pass{value: digest(name), session: d, host: name, until: a.now().Add(addressLife)})
		return management.Response{Code: "preview_address", Address: name}, nil
	}
	host, ok := a.queue.host.(previewHost)
	if !ok {
		return empty, errors.New("private preview unavailable")
	}
	name, err := host.ManagementPreview(ctx, r.Target)
	if err != nil {
		return a.deny(ctx, planError(err)), nil
	}
	if !site.GuardedHost(name) {
		return empty, errors.New("unexpected preview address")
	}
	panel, shown := a.panelOf(r.Host), name
	if panel != "" {
		if refused := a.publicPreview(ctx, r.Target, panel); refused != "" {
			return a.deny(ctx, refused), nil
		}
		shown = strings.TrimSuffix(name, "localhost") + panel
	}
	if _, err = a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,'preview.open',?,?,'success')", actor, r.Target, id); err != nil {
		return empty, err
	}
	v, _ := visiting(ctx)
	a.grantPass(&a.previews.access, pass{browser, d, name, r.Target, panel, a.now().Add(maxLife), v.generation})
	return management.Response{Code: "preview_open", Address: shown}, nil
}

// publicPreview says why a private site opens only through the tunnel.
func (a *authenticator) publicPreview(ctx context.Context, id, panel string) string {
	host, err := a.panelHost()
	if err != nil || !host.PreviewMoves(ctx, id) {
		return "preview_tunnel_wordpress"
	}
	if !a.previewsLead(ctx, panel) {
		return "preview_tunnel"
	}
	return ""
}

// offered reports whether this session was given name for a new site.
func (a *authenticator) offered(session [32]byte, name string) bool {
	p, ok := a.findPass(&a.previews.addresses, digest(name))
	return ok && p.session == session
}
