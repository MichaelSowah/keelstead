// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// given checks what the version of each command was given, and its image.
func (x *privateLab) given(t *testing.T, commands int, image string, want site.Serving) {
	t.Helper()
	if len(x.docker.deploy.versions) != commands {
		t.Fatal(len(x.docker.deploy.versions), "commands ran, want", commands)
	}
	for _, c := range x.docker.deploy.versions {
		if c.Image != image || c.Serving != want {
			t.Errorf("%s\n%+v\nwant %+v", c.Image, c.Serving, want)
		}
	}
	x.docker.deploy.versions = nil
}

// Every command runs in the image of a private registry, with the limits of the
// version that it belongs to.
func TestCommandsOfPrivateImage(t *testing.T) {
	x := newPrivateLab(t, 32)
	x.add(t)
	form := laravelForm()
	form.Digest = x.first
	if _, out := x.run(t, uuid.NewString(), "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	x.pg.tables = true
	x.save(t, form.Domain, projectSet())
	prod := recordedSite(t, x.SiteManager, form.Domain)
	prod = applyDeployment(t, x.SiteManager, prod, "runtime", management.Selection{Memory: 1024, Grace: 40})
	x.daemon.Forget()
	prod = applyDeployment(t, x.SiteManager, prod, "update", management.Selection{Digest: x.second, Backup: true, Port: 3000, Health: "/up"})
	x.given(t, 3, stageRepo+"@"+x.second, site.Serving{Port: 3000, Health: "/up", MemoryMiB: 1024, GraceSeconds: 40})
	if prod.Port != 3000 || prod.Health != "/up" {
		t.Fatal(prod)
	}

	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, x.SiteManager, prod, "stage-create", in)
	st := applyDeployment(t, x.SiteManager, recordedSite(t, x.SiteManager, stageTarget), "stage-approve-repository", management.Selection{Repository: stageRepo})
	st = x.stageLaunch(t, st, x.second)
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", onStage(st))
	st = applyDeployment(t, x.SiteManager, st, "stage-runtime", management.Selection{Memory: 256, Grace: 20})
	third := x.registry.Push(t, "team/shop", "3.0", nil)
	x.docker.deploy.versions = nil
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", management.Selection{Digest: third, Port: 4000, Health: "/"})
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", onStage(st))
	x.given(t, 3, stageRepo+"@"+third, site.Serving{Port: 4000, Health: "/", MemoryMiB: 256, GraceSeconds: 20})

	// Without the login the promotion stops before its first command.
	x.daemon.Forget()
	x.registry.Account(registryUser, "renewed")
	j, r := reviewDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Review || x.docker.deploy.versions != nil {
		t.Fatal(out, x.docker.deploy.versions)
	}
	if now := recordedSite(t, x.SiteManager, prod.Domain); now.Active.ID != prod.Active.ID || now.Candidate.Open() || x.saved(t)[0].LastCheck != "refused" {
		t.Fatal(now, x.saved(t))
	}
	x.registry.Account(registryUser, registryToken)
	// The promoted version takes the port of staging and the limits of its own site.
	applyDeployment(t, x.SiteManager, prod, "stage-promote", management.Selection{})
	x.given(t, 3, stageRepo+"@"+third, site.Serving{Port: 4000, Health: "/", MemoryMiB: 1024, GraceSeconds: 40})
	noToken(t, labRoot(x.SiteManager))
}

// A cron job runs beside the version that is online, and has the limits of that
// one. Limits that were saved for later wait for the next version.
func TestCronHasLimitsOfVersion(t *testing.T) {
	h := cronLab(t)
	job := h.job(t, "Reports", true)
	var seen []site.Serving
	h.engine.seen = func(s site.Site, _ engine.CommandRun, _ site.Environment) { seen = append(seen, s.Candidate.Serving) }
	run := func(at time.Duration) {
		t.Helper()
		_, err := h.start(t, job, time.Now().Add(at), true)
		must(t, err)
		for _, id := range h.engine.running() {
			h.engine.end(id, 0)
		}
		_, err = h.settleRuns(t.Context(), h.engine, h.site.ID, false)
		must(t, err)
	}
	h.site = applyDeployment(t, h.SiteManager, h.site, "runtime", management.Selection{Memory: 1024, Grace: 40})
	run(0)
	h.site = applyDeployment(t, h.SiteManager, h.site, "restart", management.Selection{})
	run(time.Minute)
	if want := []site.Serving{{Port: 8080, Health: "/", MemoryMiB: 512, GraceSeconds: 15}, {Port: 8080, Health: "/", MemoryMiB: 1024, GraceSeconds: 40}}; !slices.Equal(seen, want) {
		t.Fatal(seen)
	}
}
