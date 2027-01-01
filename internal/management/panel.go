// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	PanelRead  = "panel"
	PanelOn    = "panel_on"
	PanelOff   = "panel_off"
	PanelSave  = "panel_save"
	PanelCheck = "panel_check"
	// PanelSignedIn asks the check for a session too.
	PanelSignedIn = "signed-in"

	maxPanelBody     = 8192
	maxPanelNetworks = 100
)

const (
	// VisitorHeader carries the address that connected to the public address of
	// the dashboard. Caddy sets it and replaces what a visitor sends.
	VisitorHeader = "X-Keelstead-Address"
	// PanelHeader marks every answer that the agent had a part in there.
	PanelHeader = "X-Keelstead-Panel"
)

// The steps of turning the public address on, as the page names them.
const (
	PanelPoints      = "points"
	PanelCertificate = "certificate"
	PanelAnswers     = "answers"
)

// Panel is the page Panel access. It never has the password or its hash.
type Panel struct {
	On     bool   `json:"on"`
	Domain string `json:"domain"`
	// ExpiresAt is the end of the certificate that Caddy shows now.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Previews says whether *.domain leads here too.
	Previews bool     `json:"previews"`
	Basic    bool     `json:"basic"`
	User     string   `json:"user"`
	Networks []string `json:"networks"`
	// MyAddress is from where this visitor comes. The tunnel does not say it.
	MyAddress string `json:"myAddress,omitempty"`
	// ShutOut says that the saved networks leave out MyAddress.
	ShutOut     bool `json:"shutOut,omitempty"`
	IdleMinutes int  `json:"idleMinutes"`
	// Work is the change that runs, or the last one of this session.
	Work           *PanelWork `json:"work,omitempty"`
	UpgradeCommand string     `json:"upgradeCommand,omitempty"`
}

// PanelWork is turning the address on or off. Problem is empty while it runs and
// after it worked.
type PanelWork struct {
	On      bool   `json:"on"`
	Domain  string `json:"domain"`
	Running bool   `json:"running"`
	Step    string `json:"step,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// PanelGuard is what the agent needs to judge a visitor. Hash is empty without
// basic authentication.
type PanelGuard struct {
	Domain, User string
	Hash         []byte
	Networks     []string
	Cloudflare   []string
}

var panelPaths = map[string]string{
	"/api/v1/server/panel/on":   PanelOn,
	"/api/v1/server/panel/off":  PanelOff,
	"/api/v1/server/panel/save": PanelSave,
}

// PanelAction reports a change of the public address. All but turning it off ask
// for the password.
func PanelAction(action string) bool {
	return action == PanelOn || action == PanelOff || action == PanelSave
}
func PanelAsksPassword(action string) bool { return action == PanelOn || action == PanelSave }

var panelRefusals = []string{"panel_on", "panel_off", "panel_busy", "panel_silent", "panel_password_short", "panel_password_missing",
	"panel_password", "panel_network", "certificate_failed", "dns_elsewhere", "preview_tunnel", "preview_tunnel_wordpress"}

func PanelRefusal(code string) bool { return slices.Contains(panelRefusals, code) }

// PanelInput is one change. Turning on has a domain, and a save has the rest.
// The password in front is there only if it is a new one.
type PanelInput struct {
	Domain        string   `json:"domain,omitempty"`
	Basic         bool     `json:"basic,omitempty"`
	User          string   `json:"user,omitempty"`
	BasicPassword string   `json:"basicPassword,omitempty"`
	Networks      []string `json:"networks,omitempty"`
	Timeout       int      `json:"timeout,omitempty"`
}

// ParsePanel reads what the API sent on. A list of networks that is missing would
// open the address to everybody, so it has to be there.
func ParsePanel(action string, raw []byte) (PanelInput, bool) {
	in, _, ok := parsePanelBody(action, raw)
	return in, ok
}

func parsePanelBody(action string, raw []byte) (in PanelInput, p proven, ok bool) {
	var body struct {
		proven
		Domain        string   `json:"domain"`
		Basic         bool     `json:"basic"`
		User          string   `json:"user"`
		BasicPassword string   `json:"basicPassword"`
		Networks      []string `json:"networks"`
		Timeout       int      `json:"timeout"`
	}
	got := exactFields(raw, maxPanelBody, &body)
	if got == nil {
		return in, p, false
	}
	in = PanelInput{body.Domain, body.Basic, body.User, body.BasicPassword, body.Networks, body.Timeout}
	p = body.proven
	switch action {
	case PanelOn:
		return in, p, onlyFields(got, []string{"domain"}) && body.Domain != ""
	case PanelOff:
		return in, p, onlyFields(got, nil) && !got["password"]
	}
	want := []string{"basic", "networks", "timeout"}
	if body.Basic {
		want = append(want, "user")
		if got["basicPassword"] {
			want = append(want, "basicPassword")
		}
	}
	if !onlyFields(got, want) || body.Networks == nil || len(body.Networks) > maxPanelNetworks || !slices.Contains([]int{15, 30, 60}, body.Timeout) || body.Basic && !site.ValidVisitor(body.User) {
		return in, p, false
	}
	for _, text := range body.Networks {
		if _, ok := site.ParseNetwork(text); !ok {
			return in, p, false
		}
	}
	return in, p, true
}

func parsePanel(r *http.Request, q *Request) (mine bool) {
	action, ok := panelPaths[r.URL.Path]
	if !ok {
		return false
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Idempotency-Key")) != 0 {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxPanelBody+1))
	defer clear(data)
	if err != nil || len(data) > maxPanelBody {
		return true
	}
	in, p, ok := parsePanelBody(action, data)
	if !ok || len(p.Password) > 1024 || p.Code != "" && !SixDigits.MatchString(p.Code) {
		return true
	}
	body := map[string]any{}
	switch action {
	case PanelOn:
		body["domain"] = in.Domain
	case PanelSave:
		body["basic"], body["networks"], body["timeout"] = in.Basic, in.Networks, in.Timeout
		if in.Basic {
			body["user"] = in.User
		}
		if in.BasicPassword != "" {
			body["basicPassword"] = in.BasicPassword
		}
	}
	if q.Body, err = json.Marshal(body); err != nil {
		return true
	}
	q.Action, q.Password, q.Code = action, []byte(p.Password), []byte(p.Code)
	return true
}

// The cookies of the two addresses have different names, and the agent takes
// none of them at the other one.
type cookieNames struct{ session, challenge string }

var (
	tunnelCookies = cookieNames{sessionCookie, challengeCookie}
	publicCookies = cookieNames{"__Host-keelstead-public", "__Host-keelstead-public-login"}
)

// browserCookie opens nothing. It gives a browser that signed in before a count
// of its own for wrong passwords.
const browserCookie = "__Host-keelstead-browser"

func cookiesFor(r *http.Request) cookieNames {
	if fromPublic(r) {
		return publicCookies
	}
	return tunnelCookies
}

// fromPublic reports whether a request came through the public address. panelHTTP
// takes the header away from every other one.
func fromPublic(r *http.Request) bool { return r.Header.Get(VisitorHeader) != "" }

// describeVisitor tells the agent who connected. It judges that itself.
func describeVisitor(r *http.Request, q *Request) {
	if !fromPublic(r) {
		return
	}
	one := func(name string, limit int) string {
		if v := r.Header.Values(name); len(v) == 1 && len(v[0]) <= limit {
			return v[0]
		}
		return ""
	}
	q.Address, q.Reported = one(VisitorHeader, 64), one("Cf-Connecting-Ip", 64)
	if scheme, value, ok := strings.Cut(one("Authorization", 512), " "); ok && strings.EqualFold(scheme, "Basic") {
		q.Basic = value
	}
	if list := r.CookiesNamed(browserCookie); len(list) == 1 && len(list[0].Value) <= 128 {
		q.Known = list[0].Value
	}
}

const (
	// openVisits is how many requests of the public address can be here at once,
	// panelChecks how many of them ask the agent whether they may come in, and
	// panelCalls how many of those that may ask it for something. The tunnel has
	// places of its own, which strangers cannot take.
	openVisits  = 64
	panelChecks = 4
	panelCalls  = 6
	panelWait   = 3 * time.Second
	// previewVisits is the same for the private previews below that address. A
	// browser asks for up to 250 files of one page at once, and each asks here.
	// Such a question is short, and nobody can send it slowly.
	previewVisits = 512
	// agentPlaces is how many questions the agent takes at once: those of the
	// dashboard in the tunnel, the previews there, who may come in at the public
	// address and at the previews below it, and what those ask for.
	agentPlaces = 8 + previewChecks + 2*panelChecks + panelCalls
)

// shares counts the requests of each customer that are here. One can have half
// of the places.
type shares struct {
	mu   sync.Mutex
	most int
	held map[string]int
}

func (s *shares) take(who string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[who] >= s.most {
		return false
	}
	s.held[who]++
	return true
}

func (s *shares) leave(who string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[who]--; s.held[who] == 0 {
		delete(s.held, who)
	}
}

// places are some for the tunnel and as many for the public address, so that
// strangers never take one away from the tunnel.
type places [2]chan struct{}

func newPlaces(n int) places { return places{make(chan struct{}, n), make(chan struct{}, n)} }

func (p places) of(r *http.Request) chan struct{} {
	if fromPublic(r) {
		return p[1]
	}
	return p[0]
}

func takePlace(r *http.Request, slots chan struct{}) bool {
	wait := time.NewTimer(panelWait)
	defer wait.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-wait.C:
	case <-r.Context().Done():
	}
	return false
}

// entrance has the places of one kind of address.
type entrance struct {
	visits, checks chan struct{}
	customers      shares
}

func newEntrance(visits int) *entrance {
	return &entrance{make(chan struct{}, visits), make(chan struct{}, panelChecks), shares{most: visits / 2, held: map[string]int{}}}
}

// belowPublic is the private name that a name below the public address stands
// for. The agent compares the rest of the name.
func belowPublic(r *http.Request) (string, bool) {
	label, _, below := strings.Cut(r.Host, ".")
	name := label + ".localhost"
	return name, below && fromPublic(r) && site.GuardedHost(name)
}

// panelHTTP stands in front of everything. At the public address no path answers
// before the agent said that this visitor may come in, not even a static file.
func panelHTTP(call func(*Request) Response, next http.Handler) http.Handler {
	dashboard, previews := newEntrance(openVisits), newEntrance(previewVisits)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.Host, ":"+site.PreviewPort) || len(r.Header.Values(VisitorHeader)) == 0 {
			r.Header.Del(VisitorHeader)
			next.ServeHTTP(w, r)
			return
		}
		at := dashboard
		if _, ok := belowPublic(r); ok {
			at = previews
		}
		select {
		case at.visits <- struct{}{}:
			defer func() { <-at.visits }()
		default:
			refuseVisit(w, Response{Code: "busy", Retry: 1})
			return
		}
		res := Response{Code: "busy", Retry: 1}
		if takePlace(r, at.checks) {
			req := Request{Action: PanelCheck, Host: r.Host}
			describeVisitor(r, &req)
			// Only somebody who is signed in may send something slowly.
			if slowPath(r) {
				req.View = PanelSignedIn
				if c := r.CookiesNamed(publicCookies.session); len(c) == 1 {
					req.Session = c[0].Value
				}
			}
			res = call(&req)
			<-at.checks
		}
		if res.Code != "unavailable" {
			w.Header().Set(PanelHeader, "1")
		}
		if res.Code != "panel_ok" {
			refuseVisit(w, res)
			return
		}
		if !at.customers.take(res.Visitor) {
			refuseVisit(w, Response{Code: "busy", Retry: 1})
			return
		}
		defer at.customers.leave(res.Visitor)
		next.ServeHTTP(w, r)
	})
}

// refuseVisit says no more than somebody needs who should be able to come in.
func refuseVisit(w http.ResponseWriter, res Response) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	status, text := http.StatusServiceUnavailable, "The dashboard does not answer. Use the SSH tunnel, or run keelstead doctor on the server."
	switch res.Code {
	case "panel_password":
		h.Set("WWW-Authenticate", `Basic realm="Keelstead", charset="UTF-8"`)
		status, text = http.StatusUnauthorized, "Enter the name and password of your team."
	case "panel_network":
		status, text = http.StatusForbidden, "Your network is not on the list of this dashboard. Use the SSH tunnel."
	case "origin":
		status, text = http.StatusMisdirectedRequest, ""
	case "session":
		status, text = http.StatusUnauthorized, "Sign in again."
	case "throttled":
		status, text = http.StatusTooManyRequests, "Too many wrong passwords. Wait a moment, then try again."
	case "busy":
		text = "Too many requests. Try again in a moment."
	}
	if res.Retry > 0 {
		h.Set("Retry-After", strconv.Itoa(res.Retry))
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

// limitCalls keeps the places of the tunnel free.
func limitCalls(call func(*Request) Response) func(*Request) Response {
	slots := make(chan struct{}, panelCalls)
	return func(r *Request) Response {
		if r == nil || r.Address == "" || r.Action == PanelCheck {
			return call(r)
		}
		wait := time.NewTimer(panelWait)
		defer wait.Stop()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			return call(r)
		case <-wait.C:
			return Response{Code: "busy", Retry: 1}
		}
	}
}
