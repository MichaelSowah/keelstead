// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// guardAge is how old the saved protection can be that a visitor is judged
	// with. A change in the dashboard counts at once.
	guardAge = 5 * time.Second
	// basicWait is how long a visitor waits for the one comparison of a password.
	basicWait = time.Second
	// basicLimit bounds the passwords in front that were right before.
	basicLimit = 64
)

// door is what the agent remembers about the public address. All of it is in
// memory and can be read again.
type door struct {
	mu                   sync.Mutex
	guard                management.PanelGuard
	networks, cloudflare []netip.Prefix
	read                 time.Time
	// right has digests of passwords in front that were right.
	right map[[32]byte]bool
	// leads is whether the names of the previews lead here, as of asked.
	leads   bool
	asked   time.Time
	asking  bool
	work    *management.PanelWork
	compare sync.Mutex
}

func (a *authenticator) panelHost() (PanelHost, error) {
	host, ok := a.queue.host.(PanelHost)
	if !ok {
		return nil, errors.New("public address unavailable")
	}
	return host, nil
}

// public is the name of the public address, or empty without one.
func (a *authenticator) public() string {
	if host, err := a.panelHost(); err == nil && a.authority() != "" {
		return host.PublicHost()
	}
	return ""
}

// serves reports whether the dashboard still answers at this name. A request
// that took some time asks once more.
func (a *authenticator) serves(host string) bool {
	return host != "" && (host == a.authority() || host == a.public())
}

// panelOf is the public address in the place where a session is saved. The tunnel
// is empty there.
func (a *authenticator) panelOf(host string) string {
	if host == a.authority() {
		return ""
	}
	return host
}

// enter is the first check of every request for the dashboard. It decides whether
// the request came through the tunnel or the public address, and a code in the
// answer means that it goes no further. Afterwards r.Address is the real visitor,
// and r.Session is empty if that session began at the other address.
func (a *authenticator) enter(ctx context.Context, r *management.Request) (code string, err error) {
	tunnel := a.authority()
	switch {
	case tunnel == "":
		return "origin", nil
	case r.Host == tunnel:
		// Whoever is in the tunnel is on this server already. Nothing that is
		// wrong with the public address may matter here.
		r.Address, r.Reported, r.Basic, r.Known = "", "", "", ""
	default:
		if code, err = a.fromOutside(ctx, r, false); code != "" || err != nil {
			return code, err
		}
	}
	return "", a.ownSession(ctx, r)
}

// ownSession forgets a session that began at the other address.
func (a *authenticator) ownSession(ctx context.Context, r *management.Request) error {
	if r.Session == "" {
		return nil
	}
	d, panel := digest(r.Session), ""
	err := a.s.db.QueryRowContext(ctx, "SELECT panel FROM sessions WHERE digest=?", d[:]).Scan(&panel)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil && panel != a.panelOf(r.Host) {
		r.Session = ""
	}
	return err
}

// fromOutside judges a visitor of the public address, or of a preview below it.
func (a *authenticator) fromOutside(ctx context.Context, r *management.Request, preview bool) (string, error) {
	name := a.public()
	if preview {
		name = r.Host // The caller has compared it.
	}
	if name == "" || r.Host != name {
		return "origin", nil
	}
	// The page for the first account is for the tunnel only.
	if waits, err := a.s.unclaimed(ctx); err != nil || waits {
		return "origin", err
	}
	networks, cloudflare, guard, err := a.guarded(ctx)
	if err != nil {
		return "", err
	}
	visitor, ok := visitorAddress(r.Address, r.Reported, cloudflare)
	if !ok {
		return "origin", nil
	}
	r.Address = visitor.String()
	if len(networks) > 0 && !within(networks, visitor) {
		return "panel_network", nil
	}
	if guard.User == "" || preview {
		// The browser would not send the password in front to another name, and a
		// preview asks for a session of the dashboard in any case.
		return "", nil
	}
	return a.basicLogin(ctx, guard, r.Basic, visitor)
}

// visitorAddress trusts what Cloudflare reports only if Cloudflare itself
// connected. Everybody else counts with the address that connected.
func visitorAddress(connected, reported string, cloudflare []netip.Prefix) (netip.Addr, bool) {
	address, err := netip.ParseAddr(connected)
	if err != nil {
		return address, false
	}
	address = address.Unmap().WithZone("")
	if within(cloudflare, address) {
		if behind, err := netip.ParseAddr(reported); err == nil {
			address = behind.Unmap().WithZone("")
		}
	}
	return address, true
}

func within(networks []netip.Prefix, address netip.Addr) bool {
	return slices.ContainsFunc(networks, func(n netip.Prefix) bool { return n.Contains(address) })
}

// guarded returns the protection as it is saved. If it cannot be read, the last
// one counts. Without any, or with one for another name, nobody comes in.
func (a *authenticator) guarded(ctx context.Context) (networks, cloudflare []netip.Prefix, guard management.PanelGuard, err error) {
	host, err := a.panelHost()
	if err != nil {
		return nil, nil, guard, err
	}
	name := host.PublicHost()
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	d := &a.door
	if d.guard.Domain != name || a.now().Sub(d.read).Abs() >= guardAge {
		fresh, e := host.PanelGuard(ctx)
		if e == nil {
			var lists [2][]netip.Prefix
			for i, texts := range [][]string{fresh.Networks, fresh.Cloudflare} {
				for _, text := range texts {
					network, ok := site.ParseNetwork(text)
					if !ok {
						return nil, nil, guard, errors.New("a saved network cannot be read")
					}
					lists[i] = append(lists[i], network)
				}
			}
			d.guard, d.networks, d.cloudflare, d.read = fresh, lists[0], lists[1], a.now()
		} else if d.guard.Domain != name {
			return nil, nil, guard, e
		}
	}
	if name == "" || d.guard.Domain != name {
		return nil, nil, guard, errors.New("the protection of the public address is unknown")
	}
	return d.networks, d.cloudflare, d.guard, nil
}

// forgetGuard makes the next visitor wait for what was just saved.
func (a *authenticator) forgetGuard() {
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	a.door.guard, a.door.right = management.PanelGuard{}, nil
}

// basicLogin checks the one name and password in front. A browser sends them
// with every request, so those that were right once are only looked up.
func (a *authenticator) basicLogin(ctx context.Context, g management.PanelGuard, sent string, visitor netip.Addr) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(sent)
	defer clear(raw)
	user, password, ok := strings.Cut(string(raw), ":")
	if sent == "" || err != nil || !ok || len(password) > 72 {
		return "panel_password", nil
	}
	key := [32]byte(a.s.mac("panel/basic/v1", slices.Concat(g.Hash, []byte{0}, raw)))
	known := func() bool {
		a.door.mu.Lock()
		defer a.door.mu.Unlock()
		return a.door.right[key]
	}
	if known() && user == g.User {
		return "", nil
	}
	place := a.waitKey("basic", neighbours(visitor))
	if wait, err := a.waiting(ctx, a.s.db, place); err != nil || wait > 0 {
		return "throttled", err
	}
	if !lockWithin(ctx, &a.door.compare, basicWait) {
		return "busy", nil
	}
	defer a.door.compare.Unlock()
	if bcrypt.CompareHashAndPassword(g.Hash, []byte(password)) != nil || user != g.User {
		a.s.denied.addAt("panel_password", a.now())
		return "panel_password", a.missed(ctx, a.s.db, place, wrongHere)
	}
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	if a.door.right == nil || len(a.door.right) >= basicLimit {
		a.door.right = map[[32]byte]bool{}
	}
	a.door.right[key] = true
	return "", nil
}

func lockWithin(ctx context.Context, mu *sync.Mutex, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for !mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
	return true
}

// panelCheck answers the API before it serves anything at the public address, a
// file of the dashboard too.
func (a *authenticator) panelCheck(ctx context.Context, r management.Request) (management.Response, error) {
	if r.Host == a.authority() {
		return a.deny(ctx, "origin"), nil
	}
	_, _, preview := a.guardedName(r.Host)
	code, err := a.fromOutside(ctx, &r, preview)
	if err != nil {
		return management.Response{}, err
	}
	if code == "panel_password" {
		// Every browser comes without it first. The wrong ones are counted already.
		return management.Response{Code: code}, nil
	}
	if code != "" {
		return a.deny(ctx, code), nil
	}
	if r.View == management.PanelSignedIn {
		if err = a.ownSession(ctx, &r); err != nil {
			return management.Response{}, err
		}
		if _, _, err = a.authenticated(ctx, digest(r.Session), false); errors.Is(err, sql.ErrNoRows) {
			return a.deny(ctx, "session"), nil
		} else if err != nil {
			return management.Response{}, err
		}
	}
	visitor, err := netip.ParseAddr(r.Address)
	if err != nil {
		return management.Response{}, err
	}
	return management.Response{Code: "panel_ok", Visitor: neighbours(visitor)}, nil
}

// guardedName is the private name that a host name stands for: with the port of
// the tunnel, or below the public address.
func (a *authenticator) guardedName(host string) (name, panel string, ok bool) {
	if name, ok = strings.CutSuffix(host, ":"+site.PreviewPort); ok {
		return name, "", site.GuardedHost(name)
	}
	panel = a.public()
	label, ok := strings.CutSuffix(host, "."+panel)
	if !ok || panel == "" || strings.Contains(label, ".") {
		return "", "", false
	}
	name = label + ".localhost"
	return name, panel, site.GuardedHost(name)
}

// A sign-in page at the public address is signed instead of remembered. Strangers
// could push the ones of others out of any list.
func (a *authenticator) issueAt(host string) management.Response {
	if a.panelOf(host) == "" {
		return a.issue()
	}
	until := a.now().Add(challengeLife)
	id := base64.RawURLEncoding.EncodeToString(binary.BigEndian.AppendUint64(nil, uint64(until.Unix()))) + "." + token()
	return management.Response{Code: "challenge", Challenge: id, Proof: a.proof("public/"+host, id), Expiry: until.Unix()}
}

func (a *authenticator) consumeAt(r management.Request) bool {
	if a.panelOf(r.Host) == "" {
		return a.consume(r.Challenge, r.Proof)
	}
	if !sameText(r.Proof, a.proof("public/"+r.Host, r.Challenge)) {
		return false
	}
	text, _, _ := strings.Cut(r.Challenge, ".")
	until, err := base64.RawURLEncoding.DecodeString(text)
	return err == nil && len(until) == 8 && int64(binary.BigEndian.Uint64(until)) > a.now().Unix()
}
