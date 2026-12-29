// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// draftLab adds the check of a review to the router.
type draftLab struct {
	*routeLab
	tried  int
	refuse error
}

func (d *draftLab) Try(context.Context, routing.Config) error { d.tried++; return d.refuse }

func (d *draftLab) TryProtected(context.Context, routing.Config, routing.Protection) error {
	d.tried++
	return d.refuse
}

func newDraftLab(t *testing.T) (SiteManager, *draftLab, site.Site) {
	t.Helper()
	return newDraftLabAt(t, 32)
}

func newDraftLabAt(t *testing.T, schema int) (SiteManager, *draftLab, site.Site) {
	t.Helper()
	m, lab, s := newRouteLabAt(t, schema)
	d := &draftLab{routeLab: lab}
	m.router = d
	return m, d, s
}

func (d *draftLab) state(t *testing.T, m SiteManager, id string) management.RoutingState {
	t.Helper()
	out, err := m.ManagementRouting(t.Context(), id)
	must(t, err)
	return out
}

func save(t *testing.T, m SiteManager, id string, number int64, d management.RoutingDocument) (management.RoutingDraft, error) {
	t.Helper()
	raw, err := json.Marshal(d)
	must(t, err)
	return m.ManagementRoutingDraft(t.Context(), id, management.RoutingSave{Number: number, Document: raw})
}

// run executes a reviewed draft and survives a stop, as a new process does.
func (d *draftLab) run(t *testing.T, m SiteManager, j agent.Job, r agent.Request) (out agent.Result, cut bool) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(stopped); !ok {
				panic(p)
			}
			cut = true
		}
	}()
	return m.Execute(t.Context(), j, r, func() bool { return true }), false
}

func fullDocument(d management.RoutingDocument) management.RoutingDocument {
	limit := 20
	d.HTTPS, d.Redirect, d.Limit = false, "307", &limit
	d.Rules = []management.RoutingRule{{Type: "Redirect", Path: "/old/*", Dest: "/new", Code: "302"}, {Type: "Rewrite", Path: "/in", Dest: "/out"}}
	d.Headers = []management.RoutingHeader{{Type: "Response", Name: "X-Robots-Tag", Value: "noindex"}, {Type: "Request", Name: "X-From", Value: "caddy"}}
	d.RealIP, d.Forward, d.Compression, d.Access, d.Format, d.Keep = true, true, "gzip", true, "Console", 30
	return d
}

func TestRoutingDraft(t *testing.T) {
	m, lab, s := newDraftLab(t)
	first := lab.state(t, m, s.ID)
	if first.Refusal != "" || first.Active != 1 || len(first.History) != 1 || !first.History[0].Active || first.Draft.Document != nil || len(first.Lines) == 0 {
		t.Fatalf("%+v", first)
	}
	want := fullDocument(first.Document)
	loads := lab.reloads
	draft, err := save(t, m, s.ID, first.Draft.Number, want)
	must(t, err)
	if draft.Number <= first.Draft.Number || draft.Document == nil || !draft.Document.Same(want) || len(draft.Changes) == 0 || draft.Saved == "" || !strings.Contains(strings.Join(draft.Lines, "\n"), "/old/*") {
		t.Fatalf("%+v", draft)
	}
	if again := lab.state(t, m, s.ID); !reflect.DeepEqual(again.Draft, draft) || !again.Document.Same(first.Document) || lab.reloads != loads {
		t.Fatalf("a draft changed the site: %+v", again)
	}
	// The answer of a save was lost, and the browser sends it again.
	if again, err := save(t, m, s.ID, first.Draft.Number, want); err != nil || again.Number != draft.Number {
		t.Fatal(again.Number, err)
	}
	// A second tab still has the old number.
	other := want
	other.Keep = 7
	if _, err = save(t, m, s.ID, first.Draft.Number, other); !errors.Is(err, draftChanged) {
		t.Fatal(err)
	}
	// Saving what is in use discards the draft, and its number is over.
	none, err := save(t, m, s.ID, draft.Number, first.Document)
	must(t, err)
	if none.Document != nil || none.Number <= draft.Number || len(none.Changes) != 0 {
		t.Fatalf("%+v", none)
	}
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, management.Selection{RoutingDraft: draft.Number}); !errors.Is(err, draftChanged) {
		t.Fatal(err)
	}
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, management.Selection{RoutingDraft: none.Number}); !errors.Is(err, draftChanged) {
		t.Fatal("nothing to apply", err)
	}

	// The health path belongs to the application.
	bad := want
	bad.Rules = append(slices.Clone(want.Rules), management.RoutingRule{Type: "Rewrite", Path: "/up", Dest: "/x"})
	var wrong *management.RoutingError
	if _, err = save(t, m, s.ID, none.Number, bad); !errors.As(err, &wrong) || wrong.Code != "rule_health" || wrong.Area != "rules" || wrong.Row == nil || *wrong.Row != 2 {
		t.Fatalf("%+v", err)
	}
	if after := lab.state(t, m, s.ID); after.Draft.Number != none.Number || lab.reloads != loads {
		t.Fatal("a refused draft was saved")
	}
}

func TestApplyDraft(t *testing.T) {
	m, lab, s := newDraftLab(t)
	first := lab.state(t, m, s.ID)
	want := fullDocument(first.Document)
	draft, err := save(t, m, s.ID, 0, want)
	must(t, err)
	in := management.Selection{RoutingDraft: draft.Number}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, in)
	must(t, err)
	if !p.Reload || lab.tried != 1 || p.RoutingDraft != draft.Number || !reflect.DeepEqual(p.Changes, draft.Changes) || !slices.Equal(p.Lines, draft.Lines) || !slices.Equal(p.CurrentLines, first.Lines) {
		t.Fatalf("%+v", p)
	}
	loads := lab.reloads
	s = applyDeployment(t, m, s, management.RoutingApply, in)
	if lab.reloads != loads+1 || lab.tried != 2 {
		t.Fatal("reloads", lab.reloads-loads, "checks", lab.tried)
	}
	now := lab.state(t, m, s.ID)
	if !now.Document.Same(want) || now.Active != 2 || now.Draft.Document != nil || !slices.Equal(now.Lines, draft.Lines) || len(now.History) != 2 || now.History[0].Label == "" {
		t.Fatalf("%+v", now)
	}

	// Neither a deployment nor a rollback touches the settings or Caddy.
	c, err := m.Launch(t.Context(), s.Domain, strings.Replace(sourceImage, sourceImage[len(sourceImage)-4:], "abcd", 1), 1)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 1))
	must(t, m.Rollback(t.Context(), s.Domain, 2))
	if after := lab.state(t, m, s.ID); lab.reloads != loads+1 || !after.Document.Same(want) || after.Active != 2 {
		t.Fatal("reloads", lab.reloads-loads)
	}

	// Revert loads an old version as the draft. That alone changes nothing.
	old, err := m.ManagementRoutingVersion(t.Context(), s.ID, 1)
	must(t, err)
	if old.Active || len(old.Changes) == 0 || len(old.Lines) == 0 {
		t.Fatalf("%+v", old)
	}
	if _, err = m.ManagementRoutingVersion(t.Context(), s.ID, 9); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	draft, err = save(t, m, s.ID, now.Draft.Number, old.Document)
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	if now = lab.state(t, m, s.ID); now.Active != 3 || !now.Document.Same(old.Document) || len(now.History) != 3 {
		t.Fatalf("%+v", now)
	}
}

// Names and certificates belong to Domains. A revert never brings them back.
func TestApplyDraftKeepsNames(t *testing.T) {
	m, lab, s := newDraftLab(t)
	_, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.names", route: &site.Route{Names: []site.Name{{Name: "www.shop.test"}}, Code: 301, Rules: s.Route.Rules}})
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	d := lab.state(t, m, s.ID)
	if len(d.Names) != 1 || d.Names[0].Name != "www.shop.test" {
		t.Fatalf("%+v", d.Names)
	}
	d.Document.Redirect = "308"
	draft, err := save(t, m, s.ID, d.Draft.Number, d.Document)
	must(t, err)
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	if len(s.Route.Names) != 1 || s.Route.Code != 308 {
		t.Fatalf("%+v", s.Route)
	}
}

func TestApplyDraftRefusals(t *testing.T) {
	m, lab, s := newDraftLab(t)
	state := lab.state(t, m, s.ID)
	want := state.Document
	want.Keep, want.Access = 7, true
	draft, err := save(t, m, s.ID, 0, want)
	must(t, err)
	in := management.Selection{RoutingDraft: draft.Number}

	lab.refuse = routing.ErrRejected
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, in); !errors.Is(err, routeFailed) {
		t.Fatal(err)
	}
	lab.refuse = nil

	// Between the review and the change another tab saves the draft again.
	j, r := reviewDeployment(t, m, s, management.RoutingApply, in)
	other := want
	other.Keep = 30
	next, err := save(t, m, s.ID, draft.Number, other)
	must(t, err)
	loads := lab.reloads
	if out, _ := lab.run(t, m, j, r); out.State != agent.Failed || out.Info != "draft_changed" {
		t.Fatalf("%+v", out)
	}
	// Or the site itself changes.
	j, r = reviewDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: next.Number})
	_, err = lab.apply(t, m, s.Domain, routeEdit{operation: "site.names", route: &site.Route{Names: []site.Name{{Name: "www.shop.test"}}, Code: 301, Rules: s.Route.Rules}})
	must(t, err)
	if out, _ := lab.run(t, m, j, r); out.State != agent.Failed || out.Info != "stale_plan" {
		t.Fatalf("%+v", out)
	}
	if lab.reloads != loads+1 {
		t.Fatal("a refused change reloads")
	}
}

func TestApplyDraftFails(t *testing.T) {
	m, lab, s := newDraftLab(t)
	state := lab.state(t, m, s.ID)
	draft, err := save(t, m, s.ID, 0, fullDocument(state.Document))
	must(t, err)
	before := lab.file
	j, r := reviewDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	lab.rules = errors.New("wrong answer")
	out, _ := lab.run(t, m, j, r)
	if out.State != agent.Failed || out.Info != "route_failed" || m.Recover(j) != out {
		t.Fatalf("%+v", out)
	}
	after := lab.state(t, m, s.ID)
	if !equal(before, lab.file) || !after.Document.Same(state.Document) || after.Active != 1 || !reflect.DeepEqual(after.Draft, draft) {
		t.Fatalf("a failed change left something, or lost the draft: %+v", after)
	}
	lab.rules = nil
	applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
}

// The agent can end at any write. The next one leaves the old or the new
// settings, never a mix, and says which.
func TestApplyDraftStops(t *testing.T) {
	for _, stop := range []string{"before install", "after install", "before restore", "after restore"} {
		t.Run(stop, func(t *testing.T) {
			m, lab, s := newDraftLab(t)
			state := lab.state(t, m, s.ID)
			draft, err := save(t, m, s.ID, 0, fullDocument(state.Document))
			must(t, err)
			before := lab.file
			in := management.Selection{RoutingDraft: draft.Number}
			j, r := reviewDeployment(t, m, s, management.RoutingApply, in)
			lab.stop = stop
			if strings.Contains(stop, "restore") {
				lab.rules = errors.New("wrong answer")
			}
			if _, cut := lab.run(t, m, j, r); !cut {
				t.Fatal("missed the stop")
			}
			lab.stop, lab.rules = "", nil
			out := m.Recover(j)
			if out.State != agent.Failed || out.Info != "route_failed" || m.Recover(j) != out {
				t.Fatalf("%+v", out)
			}
			after := lab.state(t, m, s.ID)
			if !equal(before, lab.file) || !after.Document.Same(state.Document) || !reflect.DeepEqual(after.Draft, draft) {
				t.Fatalf("%+v", after)
			}
			applyDeployment(t, m, s, management.RoutingApply, in)
		})
	}
}

// The last two writes are the commit and the discard of the draft.
func TestApplyDraftEnds(t *testing.T) {
	m, lab, s := newDraftLab(t)
	state := lab.state(t, m, s.ID)
	want := fullDocument(state.Document)
	draft, err := save(t, m, s.ID, 0, want)
	must(t, err)
	before := lab.file
	stop := true
	apply := func() {
		defer func() { _ = recover() }()
		_ = m.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
			c, err := m.draftChange(db, s, draft.Number)
			if err != nil {
				return err
			}
			_, err = m.applyRoute(t.Context(), db, s, routeEdit{operation: inventory.RoutingOperation, route: c.route, commit: func(tx *sql.Tx) error {
				if e := inventory.SetRedirectCode(tx, s.ID, c.code); e != nil || !stop {
					return e
				}
				panic(stopped{})
			}})
			return err
		})
	}
	apply()
	must(t, m.Reconcile(t.Context()))
	if after := lab.state(t, m, s.ID); !equal(before, lab.file) || !after.Document.Same(state.Document) || !reflect.DeepEqual(after.Draft, draft) {
		t.Fatalf("stopped inside the commit: %+v", after)
	}
	stop = false
	apply()
	after := lab.state(t, m, s.ID)
	if !after.Document.Same(want) || after.Draft.Document != nil || len(after.Draft.Changes) != 0 || after.Draft.Number != draft.Number {
		t.Fatalf("a draft that is in use counts as discarded: %+v", after)
	}
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, management.Selection{RoutingDraft: draft.Number}); !errors.Is(err, draftChanged) {
		t.Fatal(err)
	}
	other := want
	other.Keep = 90
	if _, err = save(t, m, s.ID, draft.Number, other); err != nil {
		t.Fatal("the next draft", err)
	}
}

// Before the upgrade everything can be seen and nothing changed.
func TestRoutingBeforeUpgrade(t *testing.T) {
	m, _ := deploymentLabAt(t, 30)
	s, err := m.Create(site.Spec{Domain: "shop.test", Type: "docker", Health: "/up", Port: 8080})
	must(t, err)
	state, err := m.ManagementRouting(t.Context(), s.ID)
	must(t, err)
	if state.Refusal != "needs_32" || state.Upgrade != "keelstead inventory upgrade --to=31" || state.Active != 0 || state.Document.Access || state.Document.Compression != "Off" {
		t.Fatalf("%+v", state)
	}
	if _, err = save(t, m, s.ID, 0, state.Document); !errors.Is(err, errNeeds32) {
		t.Fatal(err)
	}
	if _, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, management.Selection{RoutingDraft: 1}); !errors.Is(err, errNeeds32) {
		t.Fatal(err)
	}
	must(t, checkHealthPath(s, "/anything"))
}

func TestCheckHealthPath(t *testing.T) {
	s := site.Site{Route: &site.Route{Rules: &site.Routing{Format: 1, Redirects: []site.Redirect{{From: "/old/*", To: "/new", Code: 301}}, Rewrites: []site.Rewrite{{From: "/in", To: "/out"}}}}}
	for path, want := range map[string]error{"/up": nil, "/old": nil, "/old/up": agent.Refusal("rule_health"), "/in": agent.Refusal("rule_health"), "/in/x": nil} {
		if got := checkHealthPath(s, path); !errors.Is(got, want) {
			t.Error(path, got)
		}
	}
	must(t, checkHealthPath(site.Site{}, "/up"))
}

// The terminal goes back to a version without the draft of the dashboard.
func TestRevertRouting(t *testing.T) {
	m, lab, s := newDraftLab(t)
	state := lab.state(t, m, s.ID)
	draft, err := save(t, m, s.ID, 0, fullDocument(state.Document))
	must(t, err)
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	other := fullDocument(state.Document)
	other.Keep = 7
	draft, err = save(t, m, s.ID, lab.state(t, m, s.ID).Draft.Number, other)
	must(t, err)

	loads := lab.reloads
	p, err := m.PreviewRoutingRevert(s.Domain, 1)
	must(t, err)
	if p.Active != 2 || p.Number != 1 || len(p.Changes) == 0 || len(p.Lines) == 0 || !p.Reload || p.Token == "" || lab.reloads != loads {
		t.Fatalf("%+v", p)
	}
	if err = m.RevertRouting(t.Context(), s.Domain, 1, "wrong"); err == nil || lab.reloads != loads {
		t.Fatal("reverted without a confirmation")
	}
	for _, number := range []int64{2, 9} {
		if _, err = m.PreviewRoutingRevert(s.Domain, number); err == nil {
			t.Error("version", number)
		}
	}
	must(t, m.RevertRouting(t.Context(), s.Domain, 1, p.Token))
	now, err := m.Routing(t.Context(), s.Domain)
	must(t, err)
	want := state.Document
	want.Redirect = "307" // It belongs to the further names, which stay.
	if now.Active != 3 || !now.Document.Same(want) || now.Draft.Number != draft.Number || now.Draft.Document == nil {
		t.Fatalf("%+v", now)
	}
	if err = m.RevertRouting(t.Context(), s.Domain, 1, p.Token); err == nil {
		t.Fatal("a confirmation works twice")
	}
}

// A staging copy and a site restored on its own answer as their source did.
func TestRoutingOfCopies(t *testing.T) {
	m, d, key := deploymentLabKey(t, 32)
	process := &processDocker{stageDocker: &stageDocker{testDocker: d}, owners: map[string]string{}}
	m.connect = func() (candidateEngine, error) { return process, nil }
	lab := &draftLab{routeLab: &routeLab{testRoutes: m.router.(*testRoutes)}}
	m.router = lab
	s := liveSite(t, m, stageSource)
	want := fullDocument(lab.state(t, m, s.ID).Document)
	draft, err := save(t, m, s.ID, 0, want)
	must(t, err)
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})

	b, err := m.CloneBaseline(s.Domain, stageTarget, 1, "")
	must(t, err)
	stage, err := m.AllocateStaging(t.Context(), s.Domain, stageTarget, b.ID)
	must(t, err)
	copied := lab.state(t, m, stage.ID)
	if !copied.Document.Same(want) || copied.Active != 1 || len(copied.Names) != 0 || copied.Draft.Document != nil {
		t.Fatalf("staging: %+v", copied)
	}
	other := want
	other.Keep = 7
	draft, err = save(t, m, stage.ID, 0, other)
	must(t, err)
	applyDeployment(t, m, stage, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	if now := lab.state(t, m, stage.ID); !now.Document.Same(other) || !lab.state(t, m, s.ID).Document.Same(want) {
		t.Fatalf("staging settings: %+v", now)
	}

	r, _, data := openBackup(t, m, key, s.Domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	restore := func(token string) (ImportPlan, error) {
		return m.RestoreSite(t.Context(), r.ID, path, "copy.test", token, bytes.NewReader(read(t, m.host.key())))
	}
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	restored, err := m.recorded("copy.test")
	must(t, err)
	back := lab.state(t, m, restored.ID)
	if !back.Document.Same(want) || !restored.Recovery {
		t.Fatalf("restored: %+v", back)
	}
	if _, err = save(t, m, restored.ID, back.Draft.Number, other); !errors.Is(err, agent.Refusal("invalid")) {
		t.Fatal("changed before it is online", err)
	}
}
