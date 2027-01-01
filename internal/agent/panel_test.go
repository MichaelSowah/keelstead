// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/management"
)

const (
	panelName = "panel.example.com"
	visitorAt = "198.51.100.7"
)

// panelFake is a server with a public address. What the real one does is tested
// in internal/host.
type panelFake struct {
	*teamHost
	mu      sync.Mutex
	on      string
	guard   management.PanelGuard
	broken  error
	leads   bool
	fixed   bool
	preview string
	opening func(step func(string)) error
	closing func() error
}

func (h *panelFake) PublicHost() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.on
}
func (h *panelFake) PanelName(name string) (string, error) {
	if !strings.Contains(name, ".") {
		return "", Refusal("invalid")
	}
	return name, nil
}
func (h *panelFake) OpenPanel(_ context.Context, domain string, step func(string)) error {
	if h.opening != nil {
		if err := h.opening(step); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.on, h.guard.Domain = domain, domain
	return nil
}
func (h *panelFake) ClosePanel(context.Context) error {
	if h.closing != nil {
		if err := h.closing(); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.on, h.guard.Domain = "", ""
	return nil
}
func (h *panelFake) SavePanel(_ context.Context, user string, hash []byte, networks []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.guard.User, h.guard.Networks = user, networks
	if len(hash) > 0 || user == "" {
		h.guard.Hash = hash
	}
	return h.broken
}
func (h *panelFake) PanelGuard(context.Context) (management.PanelGuard, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.guard, h.broken
}
func (h *panelFake) ManagementPanel(context.Context) (management.Panel, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return management.Panel{On: h.on != "", Domain: h.on, Basic: h.guard.User != "", User: h.guard.User, Networks: append([]string{}, h.guard.Networks...)}, h.broken
}
func (h *panelFake) PanelPreviews(context.Context, string) bool { return h.leads }
func (h *panelFake) PreviewMoves(context.Context, string) bool  { return !h.fixed }
func (h *panelFake) ManagementPreview(context.Context, string) (string, error) {
	return h.preview, nil
}

type panelLab struct {
	*teamLab
	panel *panelFake
}

func newPanel(t *testing.T) *panelLab {
	l := &panelLab{teamLab: newTeam(t)}
	l.panel = &panelFake{teamHost: l.host, on: panelName, guard: management.PanelGuard{Domain: panelName, Cloudflare: []string{"104.16.0.0/13", "2606:4700::/32"}}, preview: previewSite}
	l.queue.host = l.panel
	return l
}

// outside is a request as it comes through the public address.
func outside(action, address string) management.Request {
	return management.Request{Action: action, Host: panelName, Origin: "https://" + panelName, Address: address}
}

func (l *panelLab) form(address string) management.Request {
	l.t.Helper()
	read := outside("session", address)
	read.Origin = ""
	c := l.check(read, "challenge")
	r := outside("login", address)
	r.Challenge, r.Proof, r.Email, r.Password = c.Challenge, c.Proof, firstEmail, []byte(testPassword)
	return r
}

func (l *panelLab) inside() management.Request {
	l.t.Helper()
	r := l.credentials()
	r.Email = firstEmail
	return r
}

func (l *panelLab) from(session, action, address string) management.Request {
	r := outside(action, address)
	r.Session, r.Proof = session, l.proof("session", session)
	return r
}

func TestPanelSignIn(t *testing.T) {
	l := newPanel(t)
	r := l.form(visitorAt)
	r.Browser = "Firefox on macOS"
	got := l.check(r, "login_ok")
	assertCount(t, l.s.db, 1, "sessions WHERE panel=? AND address=? AND browser='Firefox on macOS'", panelName, visitorAt)
	if got.Known == "" {
		t.Error("the browser is not known afterwards")
	}
	if res := l.check(l.from(got.Token, "session", visitorAt), "authenticated"); res.Person.Email != firstEmail {
		t.Errorf("%+v", res.Person)
	}
	// Nothing of the sign-in page is kept, so strangers cannot push it out.
	if len(l.challenges) != 0 {
		t.Error("a list that strangers can fill", len(l.challenges))
	}
	r = l.form(visitorAt)
	l.at = l.at.Add(challengeLife)
	l.check(r, "csrf")
	r = l.form(visitorAt)
	r.Proof = l.inside().Proof
	l.check(r, "csrf")
}

// Only the exact name and origin get an answer, and only with the address that
// Caddy added.
func TestPanelWrongNames(t *testing.T) {
	l := newPanel(t)
	good := l.form(visitorAt)
	for name, change := range map[string]func(*management.Request){
		"another name":     func(r *management.Request) { r.Host, r.Origin = "other.example.com", "https://other.example.com" },
		"with a port":      func(r *management.Request) { r.Host += ":443" },
		"capital letters":  func(r *management.Request) { r.Host = "Panel.example.com" },
		"a dot behind it":  func(r *management.Request) { r.Host += "." },
		"origin of tunnel": func(r *management.Request) { r.Origin = "https://" + authority },
		"plain origin":     func(r *management.Request) { r.Origin = "http://" + panelName },
		"no origin":        func(r *management.Request) { r.Origin = "" },
		"no address":       func(r *management.Request) { r.Address = "" },
		"no such address":  func(r *management.Request) { r.Address = "here" },
	} {
		r := good
		change(&r)
		if got := l.handle(t.Context(), r); got.Code != "origin" {
			t.Error(name, got.Code)
		}
	}
	l.check(good, "login_ok")
	l.panel.on = ""
	l.check(good, "origin")
}

// A session counts only at the address where it began, for every action.
func TestPanelCookieOfTheOtherAddress(t *testing.T) {
	l := newPanel(t)
	public, tunnel := l.check(l.form(visitorAt), "login_ok").Token, l.check(l.inside(), "login_ok").Token
	for action := range rules {
		name, _, _ := strings.Cut(action, ":")
		if name == management.PanelCheck {
			continue // It asks who comes in, before there is a session.
		}
		for _, r := range []management.Request{l.ask(public, name, ""), l.from(tunnel, name, visitorAt)} {
			switch got := l.handle(t.Context(), r); got.Code {
			case "session", "invalid", "csrf", "challenge", "origin":
			default:
				t.Errorf("%s at %s: %s", name, r.Host, got.Code)
			}
		}
	}
	l.check(l.ask(tunnel, "session", ""), "authenticated")
	l.check(l.from(public, "session", visitorAt), "authenticated")
}

// Without what is asked for in front, no path and no action answers.
func TestPanelNothingWithoutProtection(t *testing.T) {
	l := newPanel(t)
	session := l.check(l.form(visitorAt), "login_ok").Token
	hash, err := bcrypt.GenerateFromPassword([]byte("in front of it"), visitorCost)
	must(t, err)
	basic := base64.StdEncoding.EncodeToString([]byte("team:in front of it"))
	for want, set := range map[string]func(){
		"panel_password": func() { l.panel.guard.User, l.panel.guard.Hash, l.panel.guard.Networks = "team", hash, nil },
		"panel_network": func() {
			l.panel.guard.User, l.panel.guard.Hash, l.panel.guard.Networks = "", nil, []string{"192.0.2.0/24"}
		},
	} {
		set()
		l.forgetGuard()
		l.check(outside(management.PanelCheck, visitorAt), want)
		for action := range rules {
			name, _, _ := strings.Cut(action, ":")
			if name == "preview_check" || name == management.PanelCheck {
				continue
			}
			if got := l.handle(t.Context(), l.from(session, name, visitorAt)); got.Code != "origin" {
				t.Errorf("%s: %s: %s", want, name, got.Code)
			}
		}
		// The tunnel asks for neither.
		l.check(l.inside(), "login_ok")
	}
	l.check(outside(management.PanelCheck, "192.0.2.9"), "panel_ok")
	l.check(outside(management.PanelCheck, "::ffff:192.0.2.9"), "panel_ok")

	l.panel.guard.User, l.panel.guard.Hash, l.panel.guard.Networks = "team", hash, nil
	l.forgetGuard()
	r := outside(management.PanelCheck, visitorAt)
	for _, wrong := range []string{"", "x", base64.StdEncoding.EncodeToString([]byte("team")), base64.StdEncoding.EncodeToString([]byte("team:" + strings.Repeat("x", 73)))} {
		r.Basic = wrong
		l.check(r, "panel_password")
	}
	assertCount(t, l.s.db, 0, "sign_in_waits")
	r.Basic = basic
	l.check(r, "panel_ok")
	// A browser sends it with every request. Only the first one is compared.
	l.door.compare.Lock()
	l.check(r, "panel_ok")
	other := r
	other.Basic = base64.StdEncoding.EncodeToString([]byte("Team:in front of it"))
	l.check(other, "busy")
	l.door.compare.Unlock()
	l.check(other, "panel_password")
	l.check(other, "throttled")
	l.check(r, "panel_ok")
	// A new password counts at once.
	next, err := bcrypt.GenerateFromPassword([]byte("another one"), visitorCost)
	must(t, err)
	l.panel.guard.Hash = next
	l.at = l.at.Add(time.Minute)
	l.check(r, "panel_password")
}

func TestPanelVisitorAddress(t *testing.T) {
	cloudflare := []netip.Prefix{netip.MustParsePrefix("104.16.0.0/13"), netip.MustParsePrefix("2606:4700::/32")}
	for _, x := range []struct{ connected, reported, want string }{
		{visitorAt, "", visitorAt},
		{visitorAt, "192.0.2.1", visitorAt}, // Forged: this is not Cloudflare.
		{"104.16.1.1", "192.0.2.1", "192.0.2.1"},
		{"::ffff:104.16.1.1", "192.0.2.1", "192.0.2.1"},
		{"2606:4700::1", "2001:db8::1", "2001:db8::1"},
		{"104.16.1.1", "", "104.16.1.1"},
		{"104.16.1.1", "192.0.2.1, 10.0.0.1", "104.16.1.1"},
		{"", "192.0.2.1", ""},
		{"unix", "192.0.2.1", ""},
	} {
		got, ok := visitorAddress(x.connected, x.reported, cloudflare)
		if ok != (x.want != "") || ok && got.String() != x.want {
			t.Error(x, got, ok)
		}
	}
	// A list of networks cannot be passed with a header.
	l := newPanel(t)
	l.panel.guard.Networks = []string{"192.0.2.0/24"}
	r := outside(management.PanelCheck, visitorAt)
	r.Reported = "192.0.2.1"
	l.check(r, "panel_network")
	r.Address = "104.16.1.1"
	if got := l.check(r, "panel_ok"); got.Visitor != "192.0.2.1/32" {
		t.Error(got.Visitor)
	}
	r.Reported = visitorAt
	l.check(r, "panel_network")
	// What somebody claims in the tunnel is not kept.
	in := l.inside()
	in.Address, in.Reported = "192.0.2.1", "192.0.2.2"
	l.check(in, "login_ok")
	assertCount(t, l.s.db, 1, "sessions WHERE panel='' AND address=''")
}

// Everything around the public address is broken, and the tunnel does not notice.
func TestTunnelWithoutThePanel(t *testing.T) {
	l := newPanel(t)
	l.panel.broken = errors.New("the inventory cannot be read")
	l.check(outside(management.PanelCheck, visitorAt), "unavailable")
	l.check(outside("session", visitorAt), "unavailable")
	token := l.check(l.inside(), "login_ok").Token
	l.check(l.ask(token, "session", ""), "authenticated")
	l.panel.on, l.panel.broken = "another.example.com", nil
	l.check(outside(management.PanelCheck, visitorAt), "origin")
	l.check(l.inside(), "login_ok")
	_, err := l.s.db.Exec("DROP TABLE sign_in_waits")
	must(t, err)
	l.check(l.inside(), "login_ok")
}

// The last saved protection goes on while the inventory is busy.
func TestPanelGuardGoesOn(t *testing.T) {
	l := newPanel(t)
	l.panel.guard.Networks = []string{"192.0.2.0/24"}
	l.check(outside(management.PanelCheck, visitorAt), "panel_network")
	l.panel.broken = errors.New("busy")
	l.at = l.at.Add(time.Hour)
	l.check(outside(management.PanelCheck, visitorAt), "panel_network")
	l.check(outside(management.PanelCheck, "192.0.2.1"), "panel_ok")
}

func TestNoFirstAccountFromOutside(t *testing.T) {
	l := newPanel(t)
	_, err := l.s.db.Exec("DELETE FROM accounts")
	must(t, err)
	code, err := l.admin.SetupCode(t.Context())
	must(t, err)
	for _, action := range []string{"session", "login", management.FirstAccount, management.PanelCheck} {
		r := outside(action, visitorAt)
		r.Password, r.Body = []byte(testPassword), []byte(`{"setupCode":"`+code+`"}`)
		if got := l.check(r, "origin"); got.Setup || got.Challenge != "" {
			t.Error(action, got)
		}
	}
	if !l.check(req("session"), "challenge").Setup {
		t.Error("the tunnel does not offer it")
	}
}

// The 12 hours end a session in the middle of work, and the chosen minutes end it
// without work.
func TestPanelSessionEnds(t *testing.T) {
	l := newPanel(t)
	start := l.at
	token := l.check(l.form(visitorAt), "login_ok").Token
	for l.at.Sub(start) < maxLife-10*time.Minute {
		l.at = l.at.Add(10 * time.Minute)
		if res := l.check(l.from(token, "session", visitorAt), "authenticated"); res.Expiry > start.Add(maxLife).Unix() {
			t.Fatal("promises too much", res.Expiry)
		}
	}
	l.at = start.Add(maxLife - time.Second)
	l.check(l.from(token, "session", visitorAt), "authenticated")
	l.at = start.Add(maxLife)
	l.check(l.from(token, "session", visitorAt), "challenge")

	for _, minutes := range []int{15, 60} {
		_, err := l.s.db.Exec("UPDATE access SET idle_minutes=?", minutes)
		must(t, err)
		token = l.check(l.form(visitorAt), "login_ok").Token
		l.at = l.at.Add(time.Duration(minutes)*time.Minute - time.Second)
		l.check(l.from(token, "session", visitorAt), "authenticated")
		l.at = l.at.Add(time.Duration(minutes) * time.Minute)
		l.check(l.from(token, "session", visitorAt), "challenge")
	}
}

func (l *panelLab) body(r management.Request, body string) management.Request {
	r.Body = []byte(body)
	return r
}

func (l *panelLab) finished(session string) *management.PanelWork {
	l.t.Helper()
	eventually(l.t, "the change still runs", func() bool { return !l.panelWorks() })
	r := l.ask(session, management.PanelRead, "")
	r.Origin, r.Proof = "", ""
	return l.check(r, management.PanelRead).Panel.Work
}

func TestPanelTurnOnAndOff(t *testing.T) {
	l := newPanel(t)
	l.panel.on, l.panel.guard.Domain = "", ""
	token := l.check(l.inside(), "login_ok").Token
	on := l.body(l.ask(token, management.PanelOn, ""), `{"domain":"panel.example.com"}`)
	l.check(on, "invalid")
	on.Password = []byte("wrong password")
	l.check(on, "reauth_denied")
	l.at = l.at.Add(time.Minute)
	on.Password = []byte(testPassword)
	l.check(l.body(on, `{"domain":"localhost"}`), "invalid")
	l.check(l.body(l.ask(token, management.PanelOff, ""), `{}`), "panel_off")

	// Each step is there to see, and the one that failed stays with its reason.
	wait, reached := make(chan struct{}), make(chan struct{})
	l.panel.opening = func(step func(string)) error {
		step(management.PanelPoints)
		step(management.PanelCertificate)
		close(reached)
		<-wait
		return Refusal("certificate_failed")
	}
	if res := l.check(on, management.PanelRead); !res.Panel.Work.Running || res.Panel.On {
		t.Errorf("%+v", res.Panel)
	}
	<-reached
	l.check(on, "panel_busy")
	close(wait)
	if work := l.finished(token); work.Step != management.PanelCertificate || work.Problem != "certificate_failed" || !work.On {
		t.Errorf("%+v", work)
	}
	assertCount(t, l.s.db, 0, "audit WHERE event='panel.on'")

	l.panel.opening = nil
	l.check(on, management.PanelRead)
	if work := l.finished(token); work.Problem != "" || l.public() != panelName {
		t.Errorf("%+v", work)
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='panel.on' AND actor=?", l.first.id)
	l.check(on, "panel_on")

	// Somebody turns it off from there, and another one is at work.
	public := l.check(l.form(visitorAt), "login_ok").Token
	other := l.check(l.form("192.0.2.1"), "login_ok").Token
	l.panel.closing = func() error {
		_, err := l.s.db.Exec("DELETE FROM sessions WHERE panel<>''")
		return err
	}
	off := l.body(l.from(public, management.PanelOff, visitorAt), `{}`)
	withPassword := off
	withPassword.Password = []byte(testPassword)
	l.check(withPassword, "invalid")
	l.check(off, management.PanelRead)
	if work := l.finished(token); work.Problem != "" || work.On {
		t.Errorf("%+v", work)
	}
	l.check(l.from(other, "session", "192.0.2.1"), "origin")
	l.check(l.ask(token, "session", ""), "authenticated")
	l.panel.on, l.panel.guard.Domain = panelName, panelName
	l.check(l.from(other, "session", "192.0.2.1"), "challenge")
}

func TestPanelSaves(t *testing.T) {
	l := newPanel(t)
	token := l.check(l.form(visitorAt), "login_ok").Token
	save := func(body, want string) *management.Panel {
		t.Helper()
		r := l.body(l.from(token, management.PanelSave, visitorAt), body)
		r.Password = []byte(testPassword)
		return l.check(r, want).Panel
	}
	for body, want := range map[string]string{
		`{"basic":false,"timeout":30}`:                                                "invalid",
		`{"basic":false,"networks":[],"timeout":45}`:                                  "invalid",
		`{"basic":false,"networks":["192.0.2.1/24"],"timeout":30}`:                    "invalid",
		`{"basic":true,"networks":[],"timeout":30}`:                                   "invalid",
		`{"basic":true,"user":"team","networks":[],"timeout":30}`:                     "panel_password_missing",
		`{"basic":true,"user":"team","basicPassword":"x","networks":[],"timeout":30}`: "panel_password_short",
	} {
		save(body, want)
	}
	got := save(`{"basic":false,"networks":["192.0.2.0/24"],"timeout":60}`, management.PanelRead)
	if !got.ShutOut || got.MyAddress != visitorAt || got.IdleMinutes != 60 {
		t.Errorf("%+v", got)
	}
	l.check(l.from(token, "session", visitorAt), "origin")
	l.check(l.from(token, "session", "192.0.2.1"), "authenticated")
	r := l.body(l.from(token, management.PanelSave, "192.0.2.1"), `{"basic":true,"user":"team","basicPassword":"a long password","networks":[],"timeout":30}`)
	r.Password = []byte(testPassword)
	got = l.check(r, management.PanelRead).Panel
	if got.ShutOut || !got.Basic || got.User != "team" {
		t.Errorf("%+v", got)
	}
	if bcrypt.CompareHashAndPassword(l.panel.guard.Hash, []byte("a long password")) != nil {
		t.Error("another hash")
	}
	l.check(l.from(token, "session", visitorAt), "origin")
	assertCount(t, l.s.db, 0, "audit WHERE instr(actor||event||coalesce(target,'')||outcome,'a long password')")
}

// The agent starts again while people are signed in.
func TestPanelAfterRestart(t *testing.T) {
	l := newPanel(t)
	known := l.check(l.form(visitorAt), "login_ok")
	form := l.form(visitorAt)
	wrong := l.form("192.0.2.5")
	wrong.Password = []byte("wrong password")
	l.check(wrong, "login")
	l.authenticator = &authenticator{queue: l.queue, s: l.s, hash: testHash, now: l.now, authority: l.authority}
	l.check(l.from(known.Token, "session", visitorAt), "authenticated")
	l.check(form, "login_ok")
	l.check(l.form("192.0.2.5"), "throttled")
	form.Known = known.Known
	if l.knownBrowser(known.Known, l.signerOf(firstEmail)) == "" {
		t.Error("the browser is forgotten")
	}
}

func (l *panelLab) signerOf(email string) signer {
	l.t.Helper()
	p, code, err := l.signer(l.t.Context(), management.Request{Action: "login", Email: email})
	must(l.t, err)
	if code != "" {
		l.t.Fatal(code)
	}
	return p
}

func TestPublicPreviews(t *testing.T) {
	l := newPanel(t)
	public, tunnel := l.check(l.form(visitorAt), "login_ok").Token, l.check(l.inside(), "login_ok").Token
	open := func(session, access string) management.Request {
		return previewOpen(l.from(session, "preview_open", visitorAt), access)
	}
	access := token()
	r := open(public, access)
	r.Target = previewID
	l.check(r, "preview_tunnel")
	if l.check(l.from(public, "session", visitorAt), "authenticated").Previews {
		t.Error("promises previews")
	}
	l.at = l.at.Add(leadsAge)
	l.panel.leads, l.panel.fixed = true, true
	l.check(r, "preview_tunnel_wordpress")
	l.panel.fixed = false
	at := strings.TrimSuffix(previewSite, ".localhost") + "." + panelName
	if got := l.check(r, "preview_open"); got.Address != at || !l.check(l.from(public, "session", visitorAt), "authenticated").Previews {
		t.Error(got.Address)
	}
	visitor := management.Request{Action: "preview_check", Host: at, Target: previewID, Session: access, Address: visitorAt}
	l.check(visitor, "preview_ok")
	l.check(management.Request{Action: management.PanelCheck, Host: at, Address: visitorAt}, "panel_ok")

	// What was opened at one address opens nothing at the other.
	l.check(visit(previewSite, access), "session")
	in := token()
	q := previewOpen(l.ask(tunnel, "preview_open", previewID), in)
	q.Target = previewID
	if got := l.check(q, "preview_open"); got.Address != previewSite {
		t.Error(got.Address)
	}
	l.check(visit(previewSite, in), "preview_ok")
	other := visitor
	other.Session = in
	l.check(other, "session")

	// The networks count there too, and another name below gets nothing.
	for host, want := range map[string]string{
		"www." + panelName: "origin", "a." + at: "origin", "site-3f9a1c20.other.example.com": "origin", "site-aaaaaaaa." + panelName: "session",
	} {
		v := visitor
		v.Host = host
		if got := l.handle(t.Context(), v); got.Code != want {
			t.Error(host, got.Code)
		}
	}
	l.panel.guard.Networks = []string{"192.0.2.0/24"}
	l.forgetGuard()
	l.check(visitor, "origin")
	l.check(management.Request{Action: management.PanelCheck, Host: at, Address: visitorAt}, "panel_network")
	l.panel.guard.Networks = nil
	l.forgetGuard()
	l.check(visitor, "preview_ok")
	l.panel.on = ""
	l.check(visitor, "origin")
	l.check(visit(previewSite, in), "preview_ok")
}

// Sending something slowly needs a session of this address.
func TestPanelSlowPathsNeedASession(t *testing.T) {
	l := newPanel(t)
	public, tunnel := l.check(l.form(visitorAt), "login_ok").Token, l.check(l.inside(), "login_ok").Token
	for session, want := range map[string]string{"": "session", tunnel: "session", "x": "session", public: "panel_ok"} {
		r := outside(management.PanelCheck, visitorAt)
		r.View, r.Session = management.PanelSignedIn, session
		l.check(r, want)
	}
}

func address(n int) string {
	return netip.AddrFrom4([4]byte{100, byte(n >> 16), byte(n >> 8), byte(n)}).String()
}

func (l *panelLab) guess(address string) management.Response {
	r := l.form(address)
	r.Password = []byte("wrong password")
	return l.handle(l.t.Context(), r)
}

// ownerComesIn signs in the way the owner can while strangers try passwords.
func (l *panelLab) ownerComesIn(known, from string) {
	l.t.Helper()
	l.check(l.inside(), "login_ok")
	r := l.form(from)
	r.Known = known
	l.check(r, "login_ok")
	l.check(l.form("203.0.113.9"), "login_ok")
}

func TestThousandsOfPasswordsFromOneAddress(t *testing.T) {
	l := newPanel(t)
	known := l.check(l.form(visitorAt), "login_ok").Known
	tried := 0
	l.hash = func(ctx context.Context, salt, password []byte) ([]byte, error) {
		tried++
		return testHash(ctx, salt, password)
	}
	for n := range 3000 {
		l.at = l.at.Add(time.Second)
		if got := l.guess(visitorAt); got.Code != "login" && got.Code != "throttled" {
			t.Fatal(got.Code)
		}
		if n%500 == 0 {
			l.ownerComesIn(known, visitorAt)
		}
	}
	// 50 minutes, and the helper worked on a handful of them.
	if tried > 13+18 {
		t.Error("worked on", tried)
	}
	l.check(l.form(visitorAt), "throttled")
	assertCount(t, l.s.db, 0, "accounts WHERE failures>0")
}

func TestThousandsOfPasswordsFromManyAddresses(t *testing.T) {
	l := newPanel(t)
	known := l.check(l.form(visitorAt), "login_ok").Known
	for n := range waitRows + 500 {
		if got := l.guess(address(n)); got.Code != "login" {
			t.Fatal(n, got.Code)
		}
		if n%700 == 0 {
			l.ownerComesIn(known, visitorAt)
		}
	}
	l.ownerComesIn(known, visitorAt)
	var rows int
	must(t, l.s.db.QueryRow("SELECT count(*) FROM sign_in_waits").Scan(&rows))
	if rows > waitRows {
		t.Error("the table grows", rows)
	}
	// Whoever takes part waits longer than somebody who mistypes.
	if got := l.guess(address(waitRows + 499)); got.Code != "throttled" || got.Retry < 30 {
		t.Error(got.Code, got.Retry)
	}
	l.at = l.at.Add(waitLife + time.Second)
	l.guess("192.0.2.77")
	must(t, l.s.db.QueryRow("SELECT count(*) FROM sign_in_waits").Scan(&rows))
	if rows != 2 {
		t.Error("old rows stay", rows)
	}
}

// One customer can have a great many networks of IPv6.
func TestPasswordsFromOneWideNetwork(t *testing.T) {
	l := newPanel(t)
	l.check(func() management.Request {
		r := l.form("2001:db8:1:1::1")
		r.Password = []byte("wrong password")
		return r
	}(), "login")
	l.check(l.form("2001:db8:1:1:ffff::2"), "throttled") // The same /64.
	tried := 0
	for n := range 400 {
		if l.guess(fmt.Sprintf("2001:db8:1:%x::1", n+2)).Code == "login" {
			tried++
		}
	}
	if tried > wideFree {
		t.Error("tried", tried)
	}
	l.check(l.form("2001:db8:2::1"), "login_ok")
}

// A known browser has its own count, and it opens nothing by itself.
func TestKnownBrowser(t *testing.T) {
	l := newPanel(t)
	second := l.join(RoleViewer, l.own)
	known := l.check(l.form(visitorAt), "login_ok").Known
	wrong := l.form(visitorAt)
	wrong.Known, wrong.Password = known, []byte("wrong password")
	l.check(wrong, "login")
	right := l.form(visitorAt)
	right.Known = known
	l.check(right, "throttled")
	l.check(l.form(visitorAt), "login_ok") // Without it, this is a fresh address.
	for name, value := range map[string]string{"forged": strings.Repeat("A", 75), "cut": known[:40], "none": ""} {
		if l.knownBrowser(value, l.signerOf(firstEmail)) != "" {
			t.Error(name)
		}
	}
	if l.knownBrowser(known, l.signerOf(l.email(second.id))) != "" || l.knownBrowser(known, l.signerOf("nobody@example.com")) != "" {
		t.Error("counts for another account")
	}
	must(t, l.admin.reset(t.Context(), firstEmail, []byte("another password"), testHash))
	if l.knownBrowser(known, l.signerOf(firstEmail)) != "" {
		t.Error("counts after a new password")
	}
}

// No answer and no wait tells whether an email has an account.
func TestPanelHidesAccounts(t *testing.T) {
	l := newPanel(t)
	for n := range 8 {
		var codes [2]string
		for i, email := range []string{firstEmail, "nobody@example.com"} {
			r := l.form(fmt.Sprintf("192.0.%d.1", i))
			r.Email, r.Password = email, []byte("wrong password")
			got := l.handle(t.Context(), r)
			codes[i] = fmt.Sprint(got.Code, got.Retry)
		}
		if codes[0] != codes[1] {
			t.Fatal(n, codes)
		}
		l.at = l.at.Add(3 * time.Second)
	}
}

// The password helper serves the tunnel first, then known browsers. Strangers
// have two places, and the third one hears at once that it is busy.
func TestPasswordHelperOrder(t *testing.T) {
	l := newPanel(t)
	known := l.check(l.form(visitorAt), "login_ok").Known
	var mu sync.Mutex
	var order []string
	started, goOn := make(chan struct{}), make(chan struct{})
	once := sync.Once{}
	hold := func(ctx context.Context, salt, password []byte) ([]byte, error) {
		once.Do(func() { close(started); <-goOn })
		mu.Lock()
		order = append(order, strings.TrimPrefix(string(password), "wrong "))
		mu.Unlock()
		return testHash(ctx, salt, password)
	}
	l.hash = hold
	var all sync.WaitGroup
	send := func(r management.Request, who string) {
		r.Password = []byte("wrong " + who)
		before := l.hashing.length()
		all.Go(func() { l.handle(context.Background(), r) })
		if who != "running" {
			eventually(t, who+" does not wait", func() bool { return l.hashing.length() == before+1 })
		}
	}
	running, one, two, three := l.form(address(1)), l.form(address(2)), l.form(address(3)), l.form(address(4))
	back, tunnel := l.form(visitorAt), l.inside()
	back.Known = known
	send(running, "running")
	<-started
	send(one, "stranger")
	send(two, "stranger")
	if got := l.handle(t.Context(), three); got.Code != "busy" || got.Retry != 1 {
		t.Error(got.Code)
	}
	send(back, "known")
	send(tunnel, "tunnel")
	close(goOn)
	all.Wait()
	if got := strings.Join(order, " "); got != "running tunnel known stranger stranger" {
		t.Error(got)
	}
	if !l.hashing.TryLock() {
		t.Error("the helper stays taken")
	}
	l.hashing.Unlock()
}

func (t *turns) length() (n int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, list := range t.waiting {
		n += len(list)
	}
	return n
}

// Somebody gives up waiting, and the turn goes to the next one.
func TestTurnsGivenUp(t *testing.T) {
	var q turns
	q.Lock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if q.take(ctx, stranger, 1) || q.length() != 0 {
		t.Fatal("took a turn that was not free")
	}
	got := make(chan bool)
	go func() { got <- q.take(t.Context(), stranger, 1) }()
	eventually(t, "nobody waits", func() bool { return q.length() == 1 })
	q.Unlock()
	if !<-got || q.TryLock() {
		t.Fatal("the turn is lost")
	}
}

// With two-factor login every change needs a code, and no answer says which of the
// two was wrong. Turning the address off needs only the code.
func TestPanelAsksForTheCode(t *testing.T) {
	l := newPanel(t)
	l.panel.on, l.panel.guard.Domain = "", ""
	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	token := l.check(l.inside(), "login_ok").Token
	f.enroll(token)
	f.confirm(token, f.code(0), "two_factor_saved")
	next := func() { l.at = l.at.Add(2 * codePeriod * time.Second) }
	for _, x := range []struct{ action, body string }{
		{management.PanelOn, `{"domain":"panel.example.com"}`},
		{management.PanelSave, `{"basic":false,"networks":[],"timeout":15}`},
		{management.PanelOff, `{}`},
	} {
		next()
		r := l.body(l.ask(token, x.action, ""), x.body)
		if x.action != management.PanelOff {
			r.Password = []byte(testPassword)
		}
		if got := l.handle(t.Context(), r).Code; got != "code_required" && got != "two_factor_denied" && got != "reauth_denied" {
			t.Error(x.action, "without a code", got)
		}
		next()
		r.Code = f.wrongCode()
		wrong := l.handle(t.Context(), r).Code
		if wrong == management.PanelRead {
			t.Error(x.action, "takes a wrong code")
		}
		if x.action != management.PanelOff {
			l.at = l.at.Add(5 * time.Minute)
			r.Password, r.Code = []byte("wrong password"), f.code(0)
			if got := l.handle(t.Context(), r).Code; got != wrong {
				t.Error(x.action, "tells them apart", wrong, got)
			}
			r.Password = []byte(testPassword)
		}
		l.at = l.at.Add(5 * time.Minute)
		r.Code = f.code(0)
		l.check(r, management.PanelRead)
		if x.action != management.PanelSave {
			if work := l.finished(token); work.Problem != "" {
				t.Errorf("%s: %+v", x.action, work)
			}
		}
	}
	if l.public() != "" {
		t.Error("still on")
	}
}

// The page sends the password alone first, and then with the code. Somebody who did
// both right was never wrong, also not for the others behind the same address.
func TestPanelCodesAreNoMistakes(t *testing.T) {
	l := newPanel(t)
	f := &factorLab{authLab: l.authLab}
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	token := l.check(l.inside(), "login_ok").Token
	f.enroll(token)
	f.confirm(token, f.code(0), "two_factor_saved")
	first := func(address string) {
		t.Helper()
		l.at = l.at.Add(5 * time.Minute)
		if res := l.check(l.form(address), "login"); res.Retry < 1 {
			t.Error("the page does not hear how long to wait")
		}
		l.at = l.at.Add(codePeriod * time.Second)
	}
	signIn := func(address string) {
		t.Helper()
		first(address)
		r := l.form(address)
		r.Code = f.code(0)
		l.check(r, "login_ok")
	}
	for range 12 {
		signIn(visitorAt)
	}
	signIn("2001:db8::7")
	assertCount(t, l.s.db, 0, "sign_in_waits WHERE failures>0")
	// It takes back no mistake of anybody else there, and a wrong code stays one.
	for range 2 {
		l.at = l.at.Add(5 * time.Minute)
		r := l.form(visitorAt)
		r.Email = "other@example.com"
		l.check(r, "login")
	}
	signIn(visitorAt)
	here := l.waitKey("address", visitorAt+"/32")
	assertCount(t, l.s.db, 1, "sign_in_waits WHERE key=? AND failures=2", here)
	first(visitorAt)
	r := l.form(visitorAt)
	r.Code = []byte("000000")
	l.check(r, "login")
	l.at = l.at.Add(5 * time.Minute)
	signIn(visitorAt)
	assertCount(t, l.s.db, 1, "sign_in_waits WHERE key=? AND failures=3", here)
}

// The wait in the answer is the one that holds.
func TestPanelSaysTheRealWait(t *testing.T) {
	l := newPanel(t)
	last := 0
	for range 6 {
		r := l.form(visitorAt)
		r.Password = []byte("a wrong long password")
		last = l.check(r, "login").Retry
		l.at = l.at.Add(time.Duration(last) * time.Second)
	}
	if last != 32 {
		t.Error(last)
	}
}

// Somebody who opens preview after preview closes only own ones.
func TestPreviewPassesAreShared(t *testing.T) {
	a := &authenticator{now: time.Now}
	until := time.Now().Add(time.Hour)
	mine, theirs := [32]byte{1}, [32]byte{2}
	a.grantPass(&a.previews.access, pass{value: [32]byte{0, 1}, session: mine, until: until})
	for i := range 300 {
		a.grantPass(&a.previews.access, pass{value: [32]byte{1, byte(i), byte(i >> 8)}, session: theirs, until: until})
	}
	if _, ok := a.findPass(&a.previews.access, [32]byte{0, 1}); !ok {
		t.Error("closed by somebody else")
	}
	if _, ok := a.findPass(&a.previews.access, [32]byte{1, 43, 1}); !ok || len(a.previews.access) > previewLimit {
		t.Error("the last one is missing", len(a.previews.access))
	}
}
