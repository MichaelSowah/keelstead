// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type routingFixture struct {
	*actionFixture
	saved management.RoutingSave
	fail  error
}

func (f *routingFixture) ManagementRouting(_ context.Context, id string) (management.RoutingState, error) {
	return management.RoutingState{Active: 4, Managed: management.RoutingFacts{Domain: id}}, f.fail
}

func (f *routingFixture) ManagementRoutingVersion(_ context.Context, _ string, n int64) (management.RoutingVersionDetail, error) {
	return management.RoutingVersionDetail{RoutingVersion: management.RoutingVersion{Number: n}}, f.fail
}

func (f *routingFixture) ManagementRoutingDraft(_ context.Context, _ string, in management.RoutingSave) (management.RoutingDraft, error) {
	f.saved = in
	return management.RoutingDraft{Number: in.Number + 1}, f.fail
}

func TestRoutingAccess(t *testing.T) {
	l, h, r := actionLab(t)
	f := &routingFixture{actionFixture: h}
	l.queue.host = f
	r.Action, r.Key, r.Body = management.RoutingSaveAction, "", []byte(`{"number":6,"document":{"access":true}}`)
	if got := l.check(r, "routing_draft").RoutingDraft; got.Number != 7 || f.saved.Number != 6 || string(f.saved.Document) != `{"access":true}` {
		t.Fatalf("%+v %+v", got, f.saved)
	}
	for name, change := range map[string]func(*management.Request){
		"csrf":    func(r *management.Request) { r.Proof = "" },
		"session": func(r *management.Request) { r.Session = "x" },
		"origin":  func(r *management.Request) { r.Origin = "https://other.test" },
		"invalid": func(r *management.Request) { r.Key = uuid.NewString() },
	} {
		f.saved = management.RoutingSave{}
		wrong := r
		change(&wrong)
		l.check(wrong, name)
		if f.saved.Number != 0 {
			t.Error("saved without permission:", name)
		}
	}
	assertCount(t, l.s.db, 0, "requests")

	row := 0
	f.fail = fmt.Errorf("saving: %w", &management.RoutingError{Code: "rule_overlap", Area: "rules", Field: "path", Row: &row})
	if p := l.check(r, "rule_overlap").Problem; p == nil || p.Area != "rules" || p.Row == nil || *p.Row != 0 || p.Field != "path" {
		t.Fatalf("%+v", p)
	}
	f.fail = &management.RoutingError{Code: "upgrade_required", Field: "basicAuth", Command: "run this"}
	if p := l.check(r, "upgrade_required").Problem; p == nil || p.Field != "basicAuth" || p.Command != "run this" {
		t.Fatalf("%+v", p)
	}
	for _, code := range []string{"draft_changed", "needs_32", "route_failed", "rule_health", "rule_overlap", "rule_loop", "not_connected", "https_required", "upgrade_required", "page_outdated", "routing_too_large"} {
		f.fail = Refusal(code)
		l.check(r, code)
		if denialReason(code) != code {
			t.Error("not counted", code)
		}
	}

	f.fail = nil
	read := management.Request{Action: "routing", Host: r.Host, Session: r.Session, Target: r.Target}
	if got := l.check(read, "routing").Routing; got.Active != 4 {
		t.Fatalf("%+v", got)
	}
	l.check(func(r management.Request) management.Request { r.Body = []byte("{}"); return r }(read), "invalid")
	read.Action = "routing_version"
	l.check(read, "invalid")
	number := int64(3)
	read.Revision = &number
	if got := l.check(read, "routing_version").RoutingVersion; got.Number != 3 {
		t.Fatalf("%+v", got)
	}
	f.fail = site.ErrMissing
	l.check(read, "not_found")
	f.fail = errors.New("private detail")
	l.check(read, "unavailable")
	read.Session = "x"
	l.check(read, "session")
}

// Applying needs a review, and neither a password nor the domain.
func TestRoutingApply(t *testing.T) {
	l, _, r := actionLab(t)
	r.Action, r.Key, r.Body = "routing-apply_preview", "", []byte(`{"draft":7}`)
	if p := l.check(r, "deployment_preview").Deployment; len(p.Requires) != 0 {
		t.Fatalf("%+v", p.Requires)
	}
	r.Action, r.Key = "routing-apply", uuid.NewString()
	body := `{"draft":%d,"expectedRevision":3,"planDigest":"` + testDigest + `"}`
	r.Body = fmt.Appendf(nil, body, 7)
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("changed job")
	}
	r.Body = fmt.Appendf(nil, body, 8)
	l.check(r, "conflict")
	j, err := l.s.lookup(id)
	must(t, err)
	reader := &readHost{binding: j.Binding}
	for _, code := range []string{"route_failed", "draft_changed", "stale_plan"} {
		_, err = l.s.db.Exec("UPDATE requests SET state='failed' WHERE id=?", id)
		must(t, err)
		_, err = l.s.db.Exec("UPDATE api_actions SET state='failed',outcome=? WHERE job=?", code, id)
		must(t, err)
		status, err := l.queue.managementJob(t.Context(), reader, everything, id)
		must(t, err)
		if status.Operation != "routing-apply" || status.ResultCode != code {
			t.Fatalf("%+v", status)
		}
	}
}

// A draft that lets somebody in needs the password, also when it is an earlier
// version, and never a code. The review and the submission agree on that.
func TestLooserRoutingNeedsPassword(t *testing.T) {
	l, h, r := actionLab(t)
	h.loosens = []string{"Basic authentication off"}
	r.Action, r.Key, r.Body = "routing-apply_preview", "", []byte(`{"draft":7}`)
	if p := l.check(r, "deployment_preview").Deployment; !slices.Equal(p.Requires, []string{"password"}) || !slices.Equal(p.Loosens, h.loosens) {
		t.Fatalf("%+v", p)
	}
	r.Action, r.Key = "routing-apply", uuid.NewString()
	r.Body = []byte(`{"draft":7,"expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	l.check(r, "reauth_required")
	assertCount(t, l.s.db, 0, "requests")
	l.confirm(r, r.Target, "routing-apply", testDigest)
	l.check(r, "accepted")
}
