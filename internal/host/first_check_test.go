// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// answering replaces the application of the lab. Its health page answers what
// the test wants at that moment, and any other path does not exist.
func (h *setupHost) answering(t *testing.T) *atomic.Int32 {
	t.Helper()
	code := &atomic.Int32{}
	code.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/up" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(int(code.Load()))
	}))
	t.Cleanup(srv.Close)
	h.docker.replicaDocker.port = uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
	return code
}

// runBriefly does not wait the full time for a page that stays broken.
func (h *setupHost) runBriefly(t *testing.T, id, op string, form *management.Setup) (agent.Job, agent.Result) {
	t.Helper()
	old := site.ReadyTime
	site.ReadyTime = 600 * time.Millisecond
	t.Cleanup(func() { site.ReadyTime = old })
	return h.run(t, id, op, form)
}

// An application whose pages need its tables answers 500 until they exist.
func TestSetupChecksHealthAfterMigration(t *testing.T) {
	for name, form := range map[string]func() *management.Setup{"laravel": laravelForm, "commands": commandsForm} {
		t.Run(name, func(t *testing.T) {
			h := setupHostLab(t, 32)
			code := h.answering(t)
			code.Store(500)
			h.docker.migrated = func() error { code.Store(200); return nil }
			h.docker.deploy.did = func(string) engine.CommandResult { code.Store(200); return ended(0) }
			id := uuid.NewString()
			j, out := h.runBriefly(t, id, "setup", form())
			if out.State != agent.Success {
				got, _ := h.stages(t, j, out)
				t.Fatal(out, got)
			}
			h.online(t, id)
		})
	}
}

// Nothing goes online that still fails with its tables, and the page says
// what the application answered.
func TestSetupStopsWhatStaysBroken(t *testing.T) {
	for name, form := range map[string]func() *management.Setup{"laravel": laravelForm, "commands": commandsForm} {
		t.Run(name, func(t *testing.T) {
			h := setupHostLab(t, 32)
			code := h.answering(t)
			code.Store(500)
			id := uuid.NewString()
			j, out := h.runBriefly(t, id, "setup", form())
			got, next := h.stages(t, j, out)
			if out != (agent.Result{State: agent.Failed, Info: "readiness_failed"}) || h.Recover(j) != out || next != "continue" || !strings.Contains(got, "check=done migrate=failed:readiness_failed online=skipped") {
				t.Fatal(out, got, next)
			}
			s, e := h.recorded("store.test")
			must(t, e)
			if s.Revision != 0 || s.Candidate.Open() {
				t.Fatal(s)
			}
			_, tried, e := h.ManagementRuntime(t.Context(), j.ID)
			must(t, e)
			if tried.Port != 8080 || tried.Health != "/" || tried.Status != 500 {
				t.Fatalf("%+v", tried)
			}
			code.Store(200)
			if _, out = h.runBriefly(t, id, "setup-continue", nil); out.State != agent.Success {
				t.Fatal(out)
			}
			h.online(t, id)
		})
	}
}

// A page that does not exist, or an application without anything to run, is
// wrong before any migration.
func TestSetupFirstCheckStaysStrict(t *testing.T) {
	wrong := laravelForm()
	wrong.Health = "/missing"
	plain := laravelForm()
	plain.Migrate = false
	for name, tc := range map[string]struct {
		form   *management.Setup
		answer int32
		status int
	}{"no such page": {wrong, 200, 404}, "nothing to run": {plain, 500, 500}} {
		t.Run(name, func(t *testing.T) {
			h := setupHostLab(t, 32)
			h.answering(t).Store(tc.answer)
			j, out := h.runBriefly(t, uuid.NewString(), "setup", tc.form)
			got, _ := h.stages(t, j, out)
			if out.Info != "readiness_failed" || !strings.Contains(got, "check=failed:readiness_failed") || h.docker.migrations != 0 {
				t.Fatal(out, got)
			}
			if _, tried, e := h.ManagementRuntime(t.Context(), j.ID); e != nil || tried.Status != tc.status {
				t.Fatalf("%+v %v", tried, e)
			}
		})
	}
}

// A new copy has an empty database until its first version goes online.
func TestStagingChecksHealthAfterMigration(t *testing.T) {
	h, prod := commandsLab(t)
	code := h.answering(t)
	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, e := h.ManagementStaging(t.Context(), prod.ID)
	must(t, e)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	st, e := h.recorded(stageTarget)
	must(t, e)
	st = applyDeployment(t, h.SiteManager, st, "stage-approve-repository", management.Selection{Repository: prod.Repository})

	code.Store(500)
	st = h.stageLaunch(t, st, updateDigest)
	if st.Candidate.Step != "ready" {
		t.Fatal(st.Candidate)
	}
	old := site.ReadyTime
	site.ReadyTime = 600 * time.Millisecond
	defer func() { site.ReadyTime = old }()
	j, r := reviewDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "readiness_failed"}) {
		t.Fatal("a broken copy went online", out)
	}
	st, e = h.recorded(stageTarget)
	must(t, e)
	if st.Revision != 0 || st.Candidate.Open() {
		t.Fatal(st)
	}
	st = h.stageLaunch(t, st, updateDigest)
	h.docker.deploy.did = func(string) engine.CommandResult { code.Store(200); return ended(0) }
	in = onStage(st)
	in.Migrate = true
	if st = applyDeployment(t, h.SiteManager, st, "stage-activate", in); st.Revision != 1 {
		t.Fatal(st)
	}
	// The next version of the copy has its tables and must be well at once.
	code.Store(500)
	j, r = reviewDeployment(t, h.SiteManager, st, "stage-launch", management.Selection{Digest: secondDigest})
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "readiness_failed" {
		t.Fatal(out)
	}
}

// firstCopy is a staging copy without a version, and its baseline.
func firstCopy(t *testing.T) (*setupHost, site.Site, string) {
	h, prod := commandsLab(t)
	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, h.SiteManager, prod, "stage-prepare", in)
	facts, e := h.ManagementStaging(t.Context(), prod.ID)
	must(t, e)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, h.SiteManager, prod, "stage-create", in)
	st, e := h.recorded(stageTarget)
	must(t, e)
	applyDeployment(t, h.SiteManager, st, "stage-approve-repository", management.Selection{Repository: prod.Repository})
	return h, prod, facts.BaselineID
}

// A push that goes online at once has no migration in between, so nothing may
// reach the route before its health page answers 200.
func TestCIFirstVersionMustBeWell(t *testing.T) {
	h, prod, _ := firstCopy(t)
	h.answering(t).Store(500)
	old := site.ReadyTime
	site.ReadyTime = 600 * time.Millisecond
	defer func() { site.ReadyTime = old }()
	st, e := h.recorded(stageTarget)
	must(t, e)
	r := h.router.(*testRoutes)
	before := r.reloads
	_, e = h.DeployCI(t.Context(), Grant{Domain: st.Domain, SiteID: st.ID, Mode: "local", Actor: "SHA256:test"}, prod.Repository+"@"+updateDigest, 0)
	if e == nil || !strings.Contains(e.Error(), "HTTP 500") || r.reloads != before {
		t.Fatal(e, r.reloads-before)
	}
	if st, e = h.recorded(stageTarget); e != nil || st.Revision != 0 || st.Candidate.Open() {
		t.Fatal(st, e)
	}
}

func TestCopyStartsWithItsOwnHealthPath(t *testing.T) {
	h, prod, baseline := firstCopy(t)
	h.answering(t)
	must(t, h.ChangeRuntime(t.Context(), stageTarget, site.Serving{Health: "/up"}, false, 0))
	_, e := h.LaunchStaging(t.Context(), prod.Domain, stageTarget, baseline)
	must(t, e)
	st, e := h.recorded(stageTarget)
	must(t, e)
	if got := st.Serve(st.Candidate.Serving); got.Health != "/up" || got.Port != prod.Port {
		t.Fatal(got.Port, got.Health)
	}
}
