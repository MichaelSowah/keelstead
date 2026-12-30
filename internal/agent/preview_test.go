// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	previewSite  = "site-3f9a1c20.localhost"
	previewOther = "site-bbbbbbbb.localhost"
	previewID    = "11111111-1111-4111-8111-000000000018"
)

func (f *actionFixture) ManagementPreview(_ context.Context, id string) (string, error) {
	return f.preview, f.failure
}

// opened approves a browser's own value the way the dashboard does.
func (l *authLab) opened(r management.Request) string {
	l.t.Helper()
	access := token()
	if name := l.check(previewOpen(r, access), "preview_open").Address; name != previewSite {
		l.t.Fatal(name)
	}
	return access
}

// previewOpen names a browser by the digest its entry page shows.
func previewOpen(r management.Request, access string) management.Request {
	d := digest(access)
	r.Action, r.Key, r.Revision, r.Body = "preview_open", "", nil, nil
	r.Challenge = base64.RawURLEncoding.EncodeToString(d[:])
	return r
}

// visit is what Caddy asks for the site it serves at name.
func visit(name, access string) management.Request {
	return management.Request{Action: "preview_check", Host: name + ":9443", Target: previewID, Session: access}
}
func previewLab(t *testing.T) (*authLab, *actionFixture, management.Request) {
	l, h, r := actionLab(t)
	h.preview = previewSite
	r.Target = previewID
	return l, h, r
}

func TestPreviewOpens(t *testing.T) {
	l, _, r := previewLab(t)
	access := token()
	open := previewOpen(r, access)
	for code, change := range map[string]func(*management.Request){
		"csrf":    func(q *management.Request) { q.Proof = "" },
		"session": func(q *management.Request) { q.Session = "" },
		"origin":  func(q *management.Request) { q.Origin = "https://" + previewSite + ":9443" },
		"invalid": func(q *management.Request) { q.Target = "one" },
	} {
		wrong := open
		change(&wrong)
		l.check(wrong, code)
	}
	for _, challenge := range []string{"", open.Challenge[1:], open.Challenge + "A", open.Challenge[:42] + "+", open.Challenge[:42] + "="} {
		wrong := open
		wrong.Challenge = challenge
		l.check(wrong, "invalid")
	}
	// Nothing opens before the dashboard approves this browser.
	l.check(visit(previewSite, access), "session")
	if name := l.check(open, "preview_open").Address; name != previewSite {
		t.Fatal(name)
	}
	l.check(visit(previewSite, access), "preview_ok")
	l.check(visit(previewSite, access), "preview_ok")

	// Everything another browser or the application can see opens nothing.
	l.check(visit(previewSite, open.Challenge), "session")
	l.check(visit(previewSite, token()), "session")
	// Access is no dashboard session, nor the other way round.
	in := req("environments")
	in.Session = access
	l.check(in, "session")
	l.check(visit(previewSite, r.Session), "session")
	l.check(visit(previewSite, ""), "session")
	l.check(visit("shop.test", access), "origin")
	l.check(visit(strings.TrimSuffix(authority, ":9443"), access), "origin")
	l.check(visit(previewSite, access), "preview_ok")

	var target string
	must(t, l.s.db.QueryRow("SELECT target FROM audit WHERE event='preview.open'").Scan(&target))
	if target != r.Target {
		t.Fatal(target)
	}
	var path string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	raw, e := os.ReadFile(path)
	must(t, e)
	if bytes.Contains(raw, []byte(access)) || bytes.Contains(raw, []byte(open.Challenge)) {
		t.Fatal("stored access")
	}
}

// A staging copy opens like a private site, at a name of its own.
func TestPreviewOpensACopy(t *testing.T) {
	const name = "copy-" + previewID + ".localhost"
	l, h, r := previewLab(t)
	h.preview = name
	access := token()
	if got := l.check(previewOpen(r, access), "preview_open").Address; got != name {
		t.Fatal(got)
	}
	l.check(visit(name, access), "preview_ok")
	l.check(visit(previewSite, access), "session")
	l.check(visit("copy-x.localhost", access), "origin")
}

// Access belongs to one site, not to whatever answers at its address. A site
// that takes over the address closes it for good.
func TestPreviewFollowsTheSite(t *testing.T) {
	l, _, r := previewLab(t)
	access := l.opened(r)
	replaced := visit(previewSite, access)
	replaced.Target = "22222222-2222-4222-8222-222222222222"
	l.check(replaced, "session")
	if len(l.previews.access) != 0 {
		t.Fatal("kept access to a site that is gone")
	}
	l.check(visit(previewSite, access), "session")

	// Opened again, access is for the new site only.
	r.Target = replaced.Target
	access = l.opened(r)
	replaced.Session = access
	l.check(replaced, "preview_ok")
	l.check(visit(previewSite, access), "session")

	for _, id := range []string{"", "one", strings.ToUpper("aaaaaaaa-1111-4111-8111-000000000018")} {
		r.Target = previewID
		in := visit(previewSite, l.opened(r))
		in.Target = id
		l.check(in, "session")
	}
	// Another address refuses it and leaves it alone.
	r.Target = previewID
	access = l.opened(r)
	l.check(visit(previewOther, access), "session")
	l.check(visit(previewSite, access), "preview_ok")
}

// Access ends with the dashboard session, however that ends.
func TestPreviewEnds(t *testing.T) {
	for name, end := range map[string]func(*authLab, management.Request){
		"sign-out": func(l *authLab, r management.Request) {
			r.Action, r.Target, r.Key, r.Body = "logout", "", "", nil
			l.check(r, "logout_ok")
		},
		"new password": func(l *authLab, _ management.Request) {
			must(l.t, l.admin.password(l.t.Context(), true, []byte(testPassword+"!"), testHash))
		},
		"management off": func(l *authLab, _ management.Request) { must(l.t, l.admin.Control(l.t.Context(), "api.disable")) },
		"no address":     func(l *authLab, _ management.Request) { l.authority = func() string { return "" } },
		"restart":        func(l *authLab, _ management.Request) { l.previews = previews{} },
		"idle":           func(l *authLab, _ management.Request) { l.at = l.at.Add(idleLife) },
	} {
		t.Run(name, func(t *testing.T) {
			l, _, r := previewLab(t)
			access := l.opened(r)
			l.check(visit(previewSite, access), "preview_ok")
			end(l, r)
			res := l.handle(t.Context(), visit(previewSite, access))
			if res.Code != "session" && res.Code != "origin" {
				t.Fatal(res.Code)
			}
		})
	}
}

// Only the dashboard itself keeps its session alive.
func TestPreviewDoesNotExtend(t *testing.T) {
	l, _, r := previewLab(t)
	access := l.opened(r)
	for range 5 {
		l.at = l.at.Add(5 * time.Minute)
		l.check(visit(previewSite, access), "preview_ok")
	}
	l.at = l.at.Add(5 * time.Minute)
	l.check(visit(previewSite, access), "session")
}

func TestPreviewRefusals(t *testing.T) {
	l, h, r := previewLab(t)
	for _, tc := range []struct {
		err  error
		code string
	}{{site.ErrMissing, "not_found"}, {Refusal("site_stopped"), "site_stopped"}, {Refusal("deployment_required"), "deployment_required"}, {errors.New("x"), "unavailable"}} {
		h.failure = tc.err
		l.check(previewOpen(r, token()), tc.code)
	}
	h.failure = nil
	// The host names the address. Anything else is a mistake here.
	h.preview = "shop.test"
	l.check(previewOpen(r, token()), "unavailable")
	assertCount(t, l.s.db, 0, "audit WHERE event='preview.open'")
}

func TestPreviewLimits(t *testing.T) {
	l, _, r := previewLab(t)
	var access []string
	for range previewLimit + 1 {
		access = append(access, l.opened(r))
	}
	l.check(visit(previewSite, access[0]), "session")
	l.check(visit(previewSite, access[1]), "preview_ok")
	l.check(visit(previewSite, access[previewLimit]), "preview_ok")
	if len(l.previews.access) != previewLimit {
		t.Fatal(len(l.previews.access))
	}
}

func addressRequest(r management.Request) management.Request {
	r = previewOpen(r, "")
	r.Action, r.Target, r.Challenge = "preview_address", "", ""
	return r
}
func privateReview(r management.Request, address string) management.Request {
	r = setupReview(r, "shop.test")
	r.Body = bytes.Replace(r.Body, []byte(`"access":"public","domain":"shop.test"`), []byte(`"access":"private","address":"`+address+`"`), 1)
	return r
}

// The agent chooses every temporary address, and only its own session may
// use it.
func TestPreviewAddress(t *testing.T) {
	l, _, r := actionLab(t)
	wrong := addressRequest(r)
	wrong.Proof = ""
	l.check(wrong, "csrf")
	wrong = addressRequest(r)
	wrong.Target = r.Target
	l.check(wrong, "invalid")
	wrong = addressRequest(r)
	wrong.Challenge = token()
	l.check(wrong, "invalid")
	address := l.check(addressRequest(r), "preview_address").Address
	if !site.PreviewHost(address) {
		t.Fatal(address)
	}
	l.check(privateReview(r, previewSite), "address_expired")
	p := l.check(privateReview(r, address), "deployment_preview").Deployment
	// Going back to the form keeps the address.
	p = l.check(privateReview(r, address), "deployment_preview").Deployment

	other := l.check(l.credentials(), "login_ok")
	b := r
	b.Session, b.Proof = other.Token, other.Proof
	l.check(privateReview(b, address), "address_expired")
	l.check(setupSubmit(r, p), "accepted")

	address = l.check(addressRequest(r), "preview_address").Address
	l.at = l.at.Add(29 * time.Minute)
	l.check(privateReview(r, address), "deployment_preview")
	l.at = l.at.Add(time.Minute)
	l.check(privateReview(r, address), "address_expired")

	first := l.check(addressRequest(r), "preview_address").Address
	for range previewLimit {
		l.check(addressRequest(r), "preview_address")
	}
	l.check(privateReview(r, first), "address_expired")
	raw, _ := json.Marshal(l.check(privateReview(r, l.check(addressRequest(r), "preview_address").Address), "deployment_preview"))
	if bytes.Contains(raw, []byte("not-a-real")) {
		t.Fatal("review repeats a value")
	}
}
