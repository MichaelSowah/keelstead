// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func plannedSetup(id string) PlannedChange {
	return PlannedChange{SiteID: id, Kind: "setup", Image: "registry.test/shop@sha256:" + strings.Repeat("a", 64),
		Options: `{"workers":1}`, Digest: strings.Repeat("d", 64),
		Stages: []PlannedStage{{Name: "register"}, {Name: "repository"}, {Name: "variables"}, {Name: "check"}, {Name: "online"}}}
}

func setupRequest(t *testing.T, s *Store, op, target string) string {
	t.Helper()
	id := uuid.NewString()
	s.request = ""
	workerCheck(t, s.BeginRequest(id, op, target, [32]byte{}))
	return id
}

func stageStates(c PlannedChange) string {
	var out []string
	for _, v := range c.Stages {
		out = append(out, v.State)
	}
	return strings.Join(out, " ")
}

// The site and its approved stages exist together or not at all.
func TestRegisterSetup(t *testing.T) {
	spec := site.Spec{Type: "php", Domain: "shop.test", Health: "/up", Port: 8080}
	s, _, old := setupFixture(t, 28)
	id := uuid.NewString()
	setupRequest(t, s, "setup", id)
	before := inventoryRows(t, s.db)
	if err := s.RegisterSetup(old.ServerID, spec, plannedSetup(id)); !errors.Is(err, site.SetupUpgrade) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal(err)
	}

	s, _, old = setupFixture(t, 29)
	taken := spec
	taken.Domain = approvedSite(t, s, old.ServerID, "taken.test").Domain
	request := setupRequest(t, s, "setup", id)
	before = inventoryRows(t, s.db)
	if err := s.RegisterSetup(old.ServerID, taken, plannedSetup(id)); !errors.Is(err, site.ErrConflict) || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal(err)
	}
	workerCheck(t, s.RegisterSetup(old.ServerID, spec, plannedSetup(id)))
	item, err := s.Site(spec.Domain)
	workerCheck(t, err)
	if item.ID != id || item.EnvironmentName != "production" || item.Private {
		t.Fatal(item)
	}
	c, err := s.OpenChange(id)
	workerCheck(t, err)
	if c.ID != request || c.Kind != "setup" || c.Options != `{"workers":1}` || !c.Open || stageStates(c) != "done planned planned planned planned" || c.Next() != "repository" {
		t.Fatal(c)
	}
	jobs, err := s.RequestJobs(request)
	workerCheck(t, err)
	if len(jobs) != 1 || jobs[0].Operation != "site.create" {
		t.Fatal(jobs)
	}
	other, err := s.OpenChange(uuid.NewString())
	workerCheck(t, err)
	if other.ID != "" {
		t.Fatal(other)
	}
	// A preview address makes the site private in the same step.
	id = uuid.NewString()
	setupRequest(t, s, "setup", id)
	spec.Domain = privateName
	workerCheck(t, s.RegisterSetup(old.ServerID, spec, plannedSetup(id)))
	if item, err = s.Site(privateName); err != nil || item.ID != id || !item.Private {
		t.Fatal(item, err)
	}
}

// Each stage moves forward once. A later request takes over only what is
// left, and the change closes with its last stage.
func TestPlannedStages(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	id := uuid.NewString()
	first := setupRequest(t, s, "setup", id)
	workerCheck(t, s.RegisterSetup(old.ServerID, site.Spec{Type: "php", Domain: "shop.test", Health: "/up", Port: 8080}, plannedSetup(id)))
	if s.AdvanceStage(first, "repository", "done") == nil {
		t.Fatal("finished a stage that never started")
	}
	workerCheck(t, s.AdvanceStage(first, "repository", "started"))
	workerCheck(t, s.AdvanceStage(first, "repository", "done"))
	if s.AdvanceStage(first, "repository", "started") == nil || s.AdvanceStage(first, "unknown", "started") == nil {
		t.Fatal("repeated a finished stage")
	}
	workerCheck(t, s.AdvanceStage(first, "variables", "started"))
	workerCheck(t, s.AdvanceStage(first, "variables", "failed"))

	second := setupRequest(t, s, "setup-continue", id)
	workerCheck(t, s.ResumeChange(first))
	c, err := s.RequestChange(second)
	workerCheck(t, err)
	if c.ID != first || stageStates(c) != "done done planned planned planned" || c.Stages[1].Request != first || c.Stages[2].Request != second {
		t.Fatal(c)
	}
	for _, name := range []string{"variables", "check", "online"} {
		workerCheck(t, s.AdvanceStage(first, name, "started"))
		workerCheck(t, s.AdvanceStage(first, name, "done"))
	}
	c, err = s.RequestChange(first)
	workerCheck(t, err)
	if c.Open || c.Next() != "" {
		t.Fatal(c)
	}
	if s.ResumeChange(first) == nil {
		t.Fatal("resumed a finished setup")
	}
	c, err = s.OpenChange(id)
	workerCheck(t, err)
	if c.ID != "" {
		t.Fatal(c)
	}
	c, err = s.RequestChange(uuid.NewString())
	workerCheck(t, err)
	if c.ID != "" {
		t.Fatal(c)
	}
}

// An update with migrations is planned for an existing site. It closes with
// its request, whatever the result, because it is never continued as a plan.
func TestPlannedUpdate(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	request := setupRequest(t, s, "update", item.ID)
	plan := plannedSetup(item.ID)
	plan.Kind = "update"
	plan.Stages = []PlannedStage{{Name: "backup"}, {Name: "check"}, {Name: "migrate"}, {Name: "online"}}
	workerCheck(t, s.PlanChange(plan))
	workerCheck(t, s.AdvanceStage(request, "backup", "started"))
	workerCheck(t, s.AdvanceStage(request, "backup", "failed"))
	setupRequest(t, s, "update", item.ID)
	if s.PlanChange(plan) == nil {
		t.Fatal("two open changes")
	}
	workerCheck(t, s.FinishInterrupted(request, "failed", UpdateNotSwitched))
	workerCheck(t, s.PlanChange(plan))
	c, err := s.RequestChange(request)
	workerCheck(t, err)
	if c.Open || stageStates(c) != "failed planned planned planned" {
		t.Fatal(c)
	}
}

// Saving the variables and recording it is one write. A repeat after a crash
// can never replace a generated key.
func TestVariablesFinishTheirStage(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	id := uuid.NewString()
	change := setupRequest(t, s, "setup", id)
	workerCheck(t, s.RegisterSetup(old.ServerID, site.Spec{Type: "php", Domain: "shop.test", Health: "/up", Port: 8080}, plannedSetup(id)))
	item, err := s.Site("shop.test")
	workerCheck(t, err)
	key := vault.Generate()
	srv, err := s.Server()
	workerCheck(t, err)
	sealed, err := vault.SealVersion(key, Proof(srv.ID), []byte("check"), vault.Version)
	workerCheck(t, err)
	workerCheck(t, put(s.db, Proof(srv.ID), sealed))
	batch := map[string]site.Setting{"APP_KEY": {Value: "one", Secret: true}}
	before := inventoryRows(t, s.db)
	if err = s.SaveSetupVariables(item, key, batch, change); err == nil || !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("saved outside the stage", err)
	}
	workerCheck(t, s.AdvanceStage(change, "repository", "started"))
	workerCheck(t, s.AdvanceStage(change, "repository", "done"))
	workerCheck(t, s.AdvanceStage(change, "variables", "started"))
	workerCheck(t, s.SaveSetupVariables(item, key, batch, change))
	c, err := s.OpenChange(id)
	workerCheck(t, err)
	if c.Next() != "check" {
		t.Fatal(c)
	}
	item, err = s.Site("shop.test")
	workerCheck(t, err)
	batch["APP_KEY"] = site.Setting{Value: "two", Secret: true}
	if s.SaveSetupVariables(item, key, batch, change) == nil {
		t.Fatal("replaced the key")
	}
	values, err := s.Settings(item, item.Config, key)
	workerCheck(t, err)
	if values["APP_KEY"].Value != "one" {
		t.Fatal("wrong key")
	}
}

// A killed setup is failed and can be continued, except while a step is
// still open. One that never registered leaves nothing behind.
func TestSetupOutcome(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	id := uuid.NewString()
	first := setupRequest(t, s, "setup", id)
	outcome := func(request, state, result string) {
		t.Helper()
		got, info, err := s.SetupOutcome(request)
		workerCheck(t, err)
		if got != state || info != result {
			t.Fatal(got, info)
		}
	}
	outcome(first, "failed", "unavailable")
	workerCheck(t, s.RegisterSetup(old.ServerID, site.Spec{Type: "php", Domain: "shop.test", Health: "/up", Port: 8080}, plannedSetup(id)))
	workerCheck(t, s.AdvanceStage(first, "repository", "started"))
	outcome(first, "failed", SetupInterrupted)
	_, err := s.db.Exec("INSERT INTO jobs(id,operation,target,step,request_id) VALUES(?,'site.activate',?,'switching',?)", uuid.NewString(), id, first)
	workerCheck(t, err)
	if state, _, _ := s.SetupOutcome(first); state != "review" {
		t.Fatal(state)
	}
	_, err = s.db.Exec("UPDATE jobs SET finished_at=CURRENT_TIMESTAMP WHERE finished_at IS NULL")
	workerCheck(t, err)
	s.request = ""
	if s.FinishInterrupted(first, "succeeded", "complete") == nil || s.FinishInterrupted(first, "failed", "unavailable") == nil {
		t.Fatal("accepted another outcome")
	}
	workerCheck(t, s.FinishInterrupted(first, "failed", SetupInterrupted))
	c, err := s.SetupChange(id, first)
	workerCheck(t, err)
	if stageStates(c) != "done failed planned planned planned" || !c.Open {
		t.Fatal(c)
	}
	// The page of each request sees which stages came before and after it.
	second := setupRequest(t, s, "setup-continue", id)
	workerCheck(t, s.ResumeChange(first))
	order := func(request string) (out []int) {
		c, err := s.SetupChange(id, request)
		workerCheck(t, err)
		for _, v := range c.Stages {
			out = append(out, v.Order)
		}
		return
	}
	if !reflect.DeepEqual(order(first), []int{0, 1, 1, 1, 1}) || !reflect.DeepEqual(order(second), []int{-1, 0, 0, 0, 0}) || !reflect.DeepEqual(order(uuid.NewString()), []int{-1, -1, -1, -1, -1}) {
		t.Fatal(order(first), order(second))
	}
	for _, name := range []string{"repository", "variables", "check", "online"} {
		workerCheck(t, s.AdvanceStage(first, name, "started"))
		workerCheck(t, s.AdvanceStage(first, name, "done"))
	}
	outcome(second, "succeeded", "complete")
	s.request = ""
	workerCheck(t, s.FinishInterrupted(second, "succeeded", "complete"))
}
