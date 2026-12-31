// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type upstreamFixture struct {
	*actionFixture
	asked int
	fail  error
}

func (f *upstreamFixture) CheckUpstream(_ context.Context, in management.UpstreamInput) (management.UpstreamCheck, error) {
	f.asked++
	return management.UpstreamCheck{Host: in.Upstream}, f.fail
}

func TestUpstreamCheckAccess(t *testing.T) {
	l, h, r := actionLab(t)
	host := &upstreamFixture{actionFixture: h}
	l.queue.host = host
	r.Action, r.Target, r.Key, r.Revision, r.Body = management.UpstreamCheckAction, "", "", nil, []byte(`{"upstream":"https://a.test"}`)
	for code, change := range map[string]func(*management.Request){
		"session": func(r *management.Request) { r.Session = "" },
		"csrf":    func(r *management.Request) { r.Proof = "" },
		"origin":  func(r *management.Request) { r.Origin = "" },
		"invalid": func(r *management.Request) { r.Body = []byte(`{"upstream":""}`) },
	} {
		wrong := r
		change(&wrong)
		l.check(wrong, code)
	}
	if host.asked != 0 {
		t.Fatal("asked without a session")
	}
	if got := l.check(r, management.UpstreamCheckAction); got.Upstream.Host != "https://a.test" {
		t.Fatal(got.Upstream)
	}
	host.fail = site.InField("upstream", Refusal(site.OriginForbidden))
	if got := l.check(r, "upstream_forbidden"); got.Field != "upstream" {
		t.Fatal(got)
	}
	if denialReason("upstream_forbidden") != "upstream_forbidden" {
		t.Fatal("not counted")
	}
	l.lookups.Add(2)
	l.check(r, "busy")
	l.lookups.Add(-2)

	// It is no tool to look for open ports.
	for range upstreamChecks - 3 {
		l.check(r, "upstream_forbidden")
	}
	asked := host.asked
	if got := l.check(r, "throttled"); got.Retry < 1 || got.Retry > 61 || host.asked != asked {
		t.Fatal(got.Retry)
	}
	now := l.now
	l.now = func() time.Time { return now().Add(upstreamPeriod) }
	l.check(r, "upstream_forbidden")
}
