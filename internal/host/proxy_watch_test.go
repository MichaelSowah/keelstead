// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// watchLab runs what the check asks for at once.
type watchLab struct {
	*proxyLab
	paused bool
	asked  []agent.Request
	failed error
	time   time.Time
}

func newWatchLab(t *testing.T) *watchLab {
	w := &watchLab{proxyLab: newProxyLab(t), time: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)}
	w.tools.clock = func() time.Time { return w.time }
	return w
}

func (w *watchLab) Accepts() bool { return !w.paused }
func (w *watchLab) SubmitFollow(r agent.Request) (agent.Job, error) {
	w.asked = append(w.asked, r)
	if r.ID = uuid.NewString(); r.Validate() != nil {
		w.t.Error("invalid request", r)
	}
	w.failed = w.followAddress(w.t.Context(), r.Domain, r.Upstream, r.ExpectedRevision)
	return agent.Job{}, nil
}

// check is the next round after five minutes.
func (w *watchLab) check() (asked int) {
	w.t.Helper()
	before := len(w.asked)
	w.time = w.time.Add(proxyPeriod)
	must(w.t, w.checkProxies(w.t.Context(), w))
	return len(w.asked) - before
}

func (w *watchLab) found(s site.Site) *management.FoundAddress {
	w.t.Helper()
	info, err := w.ManagementSettings(w.t.Context(), s.ID)
	must(w.t, err)
	return info.Runtime.Proxy.Found
}

func TestPinnedAddressNews(t *testing.T) {
	w := newWatchLab(t)
	s := w.online("shop.example.org", "https://example.com")
	w.check()
	if got := w.found(s); got != nil {
		t.Fatal(got)
	}
	// Another order, or one more address, says nothing.
	w.names["example.com"] = []string{"93.184.216.33", "93.184.216.34"}
	w.check()
	if got := w.found(s); got != nil {
		t.Fatal(got)
	}
	// A pinned site only says what it saw, and since when.
	w.names["example.com"] = []string{"93.184.216.36", "93.184.216.35"}
	w.check()
	since := w.time.Format(time.RFC3339)
	w.check()
	if got := w.found(s); got == nil || got.Address != "93.184.216.35:443" || got.Current != "93.184.216.34:443" || got.Since != since || got.Problem != "" || got.Host != "example.com" {
		t.Fatalf("%+v", got)
	}
	// DNS that fails changes nothing, not even that.
	delete(w.names, "example.com")
	w.check()
	if got := w.found(s); got == nil || got.Since != since || w.site(s.Domain).Revision != 1 || len(w.asked) != 0 {
		t.Fatal(got)
	}
	// An address that the rules refuse is never offered or connected to.
	w.names["example.com"] = []string{"93.184.216.35", "169.254.169.254"}
	dialed := len(w.dialed)
	w.check()
	if got := w.found(s); got == nil || got.Address != "" || got.Problem != string(site.OriginForbidden) || len(w.dialed) != dialed {
		t.Fatalf("%+v %v", got, w.dialed[dialed:])
	}
	// The operator takes the new one, and the notice goes.
	w.names["example.com"] = []string{"93.184.216.35"}
	w.check()
	s = w.change(s, management.ProxyChange{Address: "93.184.216.35"})
	if got := w.found(s); got != nil || s.Active.Origin.Address != "93.184.216.35:443" {
		t.Fatal(got, s.Active.Origin)
	}
	w.check()
	if got := w.found(s); got != nil {
		t.Fatal(got)
	}
}

// A name that moves into a private network is not the approved service, whoever
// answers there. Nothing connects to it, also if its certificate would fit.
func TestWatchOtherNetwork(t *testing.T) {
	w := newWatchLab(t)
	s := w.follow(w.online("shop.example.org", "https://example.com"), true)
	pinned := w.online("pinned.example.org", "https://example.com")
	private := w.online("nas.example.org", "http://nas.home.arpa:3000")
	w.names["example.com"] = []string{"10.0.0.9"}
	w.names["nas.home.arpa"] = []string{"10.0.0.6"}
	dialed := len(w.dialed)
	if w.check()+w.check() != 0 {
		t.Fatal("asked for", w.asked)
	}
	for _, s := range []site.Site{s, pinned} {
		if got := w.found(s); got == nil || got.Problem != string(site.OriginNetwork) || got.Address != "" {
			t.Errorf("%s %+v", s.Domain, got)
		}
	}
	if got := w.found(private); got == nil || got.Address != "10.0.0.6:3000" || got.Problem != "" {
		t.Errorf("%+v", got)
	}
	for _, address := range w.dialed[dialed:] {
		if address != "10.0.0.5:3000" {
			t.Error("connected to", address)
		}
	}
	if err := w.followAddress(t.Context(), s.Domain, "10.0.0.9:443", s.Revision); !errors.Is(err, agent.Refusal(site.OriginNetwork)) {
		t.Fatal(err)
	}
	if got := w.site(s.Domain); got.Revision != 1 {
		t.Fatal(got.Active)
	}
}

func TestWatchLeavesAlone(t *testing.T) {
	w := newWatchLab(t)
	w.online("a.example.org", "http://127.0.0.1:3000")
	w.online("b.example.org", "http://10.0.0.5:3000")
	w.online("d.example.org", "https://example.com")
	w.paused = true
	w.names["example.com"] = []string{"93.184.216.35"}
	dialed := len(w.dialed)
	w.check()
	if len(w.dialed) != dialed || w.found(w.site("d.example.org")) != nil {
		t.Fatal("worked while the queue was paused")
	}
	w.paused = false
	w.check()
	for _, address := range w.dialed[dialed:] {
		if address != "93.184.216.34:443" && address != "93.184.216.35:443" {
			t.Error("asked", address)
		}
	}
	if w.found(w.site("d.example.org")) == nil {
		t.Fatal("not checked")
	}
}

func TestFollowAddress(t *testing.T) {
	w := newWatchLab(t)
	s := w.online("shop.example.org", "https://example.com")
	s = w.follow(s, true)
	if s.Revision != 1 || !s.Follows {
		t.Fatal(s)
	}
	// The one in use still answers: the new one has to be there twice.
	w.names["example.com"] = []string{"93.184.216.35"}
	if w.check() != 0 || w.found(s) != nil {
		t.Fatal("too early")
	}
	if w.check() != 1 || w.failed != nil {
		t.Fatal(w.failed)
	}
	s = w.site(s.Domain)
	if s.Revision != 2 || s.Active.Origin.Address != "93.184.216.35:443" || !s.Follows || s.Active.Label != "New address 93.184.216.35:443" {
		t.Fatalf("%+v", s)
	}
	if w.check() != 0 {
		t.Fatal("changed again")
	}
	info, err := w.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	if info.Runtime.Proxy.Previous != "93.184.216.34:443" || info.Runtime.Proxy.ChangedAt == "" {
		t.Fatalf("%+v", info.Runtime.Proxy)
	}

	// Nothing is taken unless every answer obeys the rules.
	w.names["example.com"] = []string{"93.184.216.36", "10.0.0.5"}
	w.check()
	w.check()
	if got := w.found(s); len(w.asked) != 1 || got == nil || got.Problem != string(site.OriginMixed) {
		t.Fatalf("%+v", got)
	}
	// Nor if the service does not answer 200 there.
	w.names["example.com"] = []string{"93.184.216.36"}
	w.status.Store(503)
	w.check()
	w.check()
	if got := w.found(s); len(w.asked) != 1 || got == nil || got.Problem != string(site.OriginStatus) || got.Address != "93.184.216.36:443" {
		t.Fatalf("%+v", got)
	}
	w.status.Store(200)

	// The job itself trusts nothing: DNS can say something else a second later.
	r := agent.Request{Domain: s.Domain, Upstream: "93.184.216.36:443", ExpectedRevision: s.Revision}
	w.names["example.com"] = []string{"127.0.0.1"}
	if err := w.followAddress(t.Context(), r.Domain, r.Upstream, r.ExpectedRevision); !errors.Is(err, agent.Refusal(site.OriginForbidden)) {
		t.Fatal(err)
	}
	w.names["example.com"] = []string{"93.184.216.37"}
	if err := w.followAddress(t.Context(), r.Domain, r.Upstream, r.ExpectedRevision); !errors.Is(err, agent.Refusal(site.OriginAddress)) {
		t.Fatal(err)
	}
	s = w.follow(s, false)
	w.names["example.com"] = []string{"93.184.216.36"}
	if err := w.followAddress(t.Context(), r.Domain, r.Upstream, r.ExpectedRevision); err == nil {
		t.Fatal("took an address after the switch was off")
	}
	if got := w.site(s.Domain); got.Revision != 2 || got.Active.Origin != s.Active.Origin {
		t.Fatal(got.Active)
	}
	if w.check() != 0 || w.check() != 0 {
		t.Fatal("still follows")
	}
}

// Some names give other addresses each minute.
func TestFollowUnsteadyDNS(t *testing.T) {
	w := newWatchLab(t)
	s := w.online("shop.example.org", "https://example.com")
	w.follow(s, true)
	addresses := []string{"93.184.216.35", "93.184.216.36", "93.184.216.37", "93.184.216.38"}
	for i := range 12 {
		w.names["example.com"] = addresses[i%4 : i%4+1]
		w.check()
	}
	if len(w.asked) != 0 {
		t.Fatal("changed for an address that did not stay", len(w.asked))
	}
	for i := range 12 {
		w.names["example.com"] = addresses[i/2%4 : i/2%4+1]
		w.check()
	}
	s = w.site(s.Domain)
	if got := w.found(s); len(w.asked) != steadyChanges || s.Revision != 1+steadyChanges || got == nil || got.Problem != string(site.OriginUnsteady) {
		t.Fatalf("%d %+v", len(w.asked), got)
	}
	// A day later it may again.
	w.time = w.time.Add(24 * time.Hour)
	w.names["example.com"] = []string{"93.184.216.39"}
	if w.check()+w.check() != 1 || w.site(s.Domain).Revision != 2+steadyChanges {
		t.Fatal("still waits")
	}
}

func TestFollowThroughAgent(t *testing.T) {
	w := newWatchLab(t)
	s := w.online("shop.example.org", "https://example.com")
	s = w.follow(s, true)
	a, _ := labAgent(t, w.SiteManager)
	w.names["example.com"] = []string{"93.184.216.35"}
	j := a.success(agent.Request{Operation: agent.FollowAddress, Domain: s.Domain, ExpectedRevision: 1, Upstream: "93.184.216.35:443"})
	if s = w.site(s.Domain); s.Active.Origin.Address != "93.184.216.35:443" || s.Revision != 2 {
		t.Fatal(s.Active, j)
	}
	// A refusal changes nothing and holds nothing.
	r := agent.Request{ID: uuid.NewString(), Operation: agent.FollowAddress, Domain: s.Domain, ExpectedRevision: 2, Upstream: "10.0.0.5:443"}
	a.call("submit", "", &r)
	if j := a.wait(r.ID, agent.Failed); w.site(s.Domain).Revision != 2 {
		t.Fatal(j)
	}
	if st := a.call("status", "", nil).Status; len(st.Holds) != 0 || st.BlockReason != "" {
		t.Fatalf("%+v", st)
	}
}
