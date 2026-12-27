// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const ownLine = `php glueful queue:work "two words"`

func ownWorker(group, command string, n int) management.Selection {
	return management.Selection{Group: group, Definition: management.OwnWorker, Command: command, Replicas: n, Drain: 20}
}

// group reads a worker group as the screens do.
func (h *setupHost) group(t *testing.T, s site.Site, name string) management.ProcessGroup {
	t.Helper()
	out, e := h.ManagementProcesses(t.Context(), s.ID, 1, 25, name)
	must(t, e)
	return out.Groups[0]
}

// running lists what the live containers of a group run.
func (h *setupHost) runningWorkers(name string) string {
	h.docker.mu.Lock()
	defer h.docker.mu.Unlock()
	var out []string
	for k := range h.docker.live {
		if p := h.docker.identities[k]; p.Role == "worker" && p.Group == name {
			out = append(out, fmt.Sprint(p.Slot, ":", strings.Join(p.Args[2:], " ")))
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestOwnWorker(t *testing.T) {
	h, s := commandsLab(t)
	in := ownWorker("mail", ownLine, 2)
	p, _, e := h.ManagementDeployment(t.Context(), s.ID, management.SaveWorker, in)
	must(t, e)
	if !slices.Equal(p.Command, []string{"php", "glueful", "queue:work", "two words"}) || !slices.Equal(management.Requires(p), []string{"password"}) || p.Delta != 2*p.Memory {
		t.Fatalf("%+v", p)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, in)
	if g := h.group(t, s, "mail"); g.Definition != "own" || g.Hidden || !slices.Equal(g.Command, p.Command) || g.Running != 2 || g.Drain != 20 {
		t.Fatalf("%+v", g)
	}
	generation := func() (g string) {
		must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			ps, e := db.Processes(s)
			for _, p := range ps {
				if p.Group == "mail" {
					g = p.Generation
				}
			}
			return e
		}))
		return
	}
	first := generation()
	// Another command, another size and another time, in one job.
	before := len(h.docker.starts)
	h.docker.drains = nil
	in = ownWorker("mail", "php glueful queue:work --fast", 3)
	in.Drain = 30
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, in)
	if got := h.runningWorkers("mail"); got != "1:queue:work --fast 2:queue:work --fast 3:queue:work --fast" || len(h.docker.drains) != 2 || len(h.docker.starts) != before+3 {
		t.Fatal(got, h.docker.drains, h.docker.starts)
	}
	// Nothing takes an old worker for a new one.
	if generation() == first {
		t.Fatal("the same generation runs another command")
	}
	in.Replicas = 1
	in.Command = "php glueful queue:work --slow"
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, in)
	if got := h.runningWorkers("mail"); got != "1:queue:work --slow" {
		t.Fatal(got)
	}
	// Only the size: nobody else is interrupted.
	h.docker.drains = nil
	in.Replicas = 2
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, in)
	if h.runningWorkers("mail") != "1:queue:work --slow 2:queue:work --slow" || h.docker.drains != nil {
		t.Fatal(h.runningWorkers("mail"), h.docker.drains)
	}
	// Only the last command is one that the screens may show.
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		shown, e := db.ShownWorkers(s)
		if len(shown) != 1 {
			t.Error(shown)
		}
		return e
	}))
	// To a template.
	template := management.Selection{Group: "mail", Definition: "laravel-queue-v1", Queues: "high,default", Replicas: 1, Drain: 30}
	p, _, e = h.ManagementDeployment(t.Context(), s.ID, management.SaveWorker, template)
	must(t, e)
	if len(management.Requires(p)) != 0 {
		t.Fatal("a template asks for the password")
	}
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, template)
	if g := h.group(t, s, "mail"); g.Definition != "laravel-queue-v1" || g.Queues != "high,default" || g.Command != nil || g.Hidden {
		t.Fatalf("%+v", g)
	}
	if g := h.group(t, s, "default"); g.Hidden || g.Definition != "laravel-queue-v1" || g.Running != 2 {
		t.Fatalf("another group changed: %+v", g)
	}
}

// What the terminal saved stays hidden until the screen saves it again.
func TestHiddenWorker(t *testing.T) {
	h, s := commandsLab(t)
	must(t, h.SetProcess(t.Context(), s.Domain, site.Process{Role: "worker", Group: "mail", Args: []string{"php", "glueful", "work", "token"}, GraceSeconds: 20, Enabled: true}))
	must(t, h.SetProcess(t.Context(), s.Domain, site.Process{Role: "worker", Group: "queue", Args: []string{"php", "artisan", "queue:work", "--queue=high"}, GraceSeconds: 20, Enabled: true}))
	for _, name := range []string{"mail", "queue"} {
		if g := h.group(t, s, name); !g.Hidden || g.Command != nil || g.Queues != "" || g.Definition == "own" {
			t.Fatalf("%+v", g)
		}
	}
	h.docker.drains = nil
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful work token", 1))
	if g := h.group(t, s, "mail"); g.Hidden || len(g.Command) != 4 || h.docker.drains != nil {
		t.Fatalf("%+v %v", g, h.docker.drains)
	}
	// A group that the terminal makes again is a new one, and a review of the
	// old one no longer counts.
	j, r := reviewDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful work other", 1))
	applyDeployment(t, h.SiteManager, s, "worker-disable", management.Selection{Group: "mail"})
	must(t, h.SetProcess(t.Context(), s.Domain, site.Process{Role: "worker", Group: "mail", Args: []string{"php", "glueful", "work", "token"}, GraceSeconds: 20, Enabled: true}))
	if g := h.group(t, s, "mail"); !g.Hidden || g.Command != nil {
		t.Fatalf("%+v", g)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || h.runningWorkers("mail") != "1:work token" {
		t.Fatal(out, h.runningWorkers("mail"))
	}
}

func TestOwnWorkerRefusals(t *testing.T) {
	h, s := commandsLab(t)
	review := func(in management.Selection) error {
		_, _, e := h.ManagementDeployment(t.Context(), s.ID, management.SaveWorker, in)
		return e
	}
	if e := review(ownWorker("mail", "php 'open", 1)); site.RefusedField(e) != "command" || !errors.Is(e, agent.Refusal("invalid")) {
		t.Fatal(e)
	}
	h.docker.definition = "definition_missing"
	if e := review(ownWorker("mail", "bin/none", 1)); !errors.Is(e, agent.Refusal("definition_missing")) {
		t.Fatal(e)
	}
	h.docker.definition = ""
	// A worker that does not finish keeps its command, and the others go on.
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful old", 2))
	h.docker.stuck["mail/2"], h.docker.drains = true, nil
	j, r := reviewDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful new", 2))
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "drain_pending"}) || h.Recover(j) != out {
		t.Fatal(out)
	}
	if len(h.docker.drains) != 2 {
		t.Fatal("waited twice for the same worker", h.docker.drains)
	}
	if g := h.group(t, s, "mail"); h.runningWorkers("mail") != "1:old 2:old" || g.Draining != 1 || g.Command[2] != "old" {
		t.Fatalf("%s %+v", h.runningWorkers("mail"), g)
	}
	if e := review(ownWorker("mail", "php glueful new", 2)); !errors.Is(e, agent.Refusal("drain_pending")) {
		t.Fatal(e)
	}
	// The same rule holds without the review.
	if e := h.saveWorker(t.Context(), s.Domain, processSelection(management.SaveWorker, ownWorker("mail", "php glueful new", 2))); processCode(e) != "drain_pending" {
		t.Fatal(e)
	}
	h.docker.stuck["mail/2"] = false
	must(t, h.Reconcile(t.Context()))
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful new", 2))
	if got := h.runningWorkers("mail"); got != "1:new 2:new" {
		t.Fatal(got)
	}
	// Without room for more of them the old ones never stop.
	open := h.connect
	h.connect = func() (candidateEngine, error) { return fullBridge{h.docker}, nil }
	h.docker.drains = nil
	if e := h.saveWorker(t.Context(), s.Domain, processSelection(management.SaveWorker, ownWorker("mail", "php glueful more", 3))); !errors.Is(e, errFull) || h.docker.drains != nil {
		t.Fatal(e, h.docker.drains)
	}
	h.connect = open
	// Nor do they without the services that the new ones need.
	services := h.services
	h.services = func() []Check { return []Check{{Name: "docker", Err: errFull}} }
	if e := h.saveWorker(t.Context(), s.Domain, processSelection(management.SaveWorker, ownWorker("mail", "php glueful more", 2))); e == nil || h.docker.drains != nil {
		t.Fatal(e, h.docker.drains)
	}
	h.services = services
	if got := h.runningWorkers("mail"); got != "1:new 2:new" {
		t.Fatal(got)
	}
	must(t, h.Lifecycle(t.Context(), s.Domain, "stop", 0))
	if e := review(ownWorker("mail", "php glueful new", 2)); !errors.Is(e, agent.Refusal("site_stopped")) {
		t.Fatal(e)
	}
}

// A kill at every write leaves the group with the old command or the new one.
func TestReplaceWorkerCrash(t *testing.T) {
	h, s := commandsLab(t)
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful old", 2))
	after := func(want string) {
		t.Helper()
		must(t, h.Reconcile(t.Context()))
		if got := h.runningWorkers("mail"); got != want {
			t.Fatal(got)
		}
		if g := h.group(t, s, "mail"); g.Hidden || g.Running != g.Desired || g.Draining != 0 {
			t.Fatalf("%+v", g)
		}
	}
	mail := func(db *inventory.Store) (out []site.Process) {
		ps, e := db.Processes(s)
		must(t, e)
		for _, p := range ps {
			if p.Group == "mail" {
				out = append(out, p)
			}
		}
		return
	}
	// The intent is written and nothing has drained.
	must(t, h.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error { return db.SetDrainIntent(s, mail(db), true) }))
	after("1:old 2:old")
	// All of them are gone.
	must(t, h.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
		must(t, db.SetDrainIntent(s, mail(db), true))
		return drainWorkers(t.Context(), db, h.docker, s, mail(db))
	}))
	// The new command never replaces one whose workers are still there.
	after("1:old 2:old")
	must(t, h.writeSite(s.Domain, func(db *inventory.Store, s site.Site) error {
		p := mail(db)[0]
		next := p
		next.Args = []string{"php", "glueful", "new"}
		if db.ReplaceWorker(s, p, next) == nil {
			t.Error("replaced a running worker")
		}
		return nil
	}))
	// The new command is saved, and none or one of its workers runs.
	for i, line := range []string{"new", "newer"} {
		starts := 0
		h.docker.crash = func() {
			if starts++; starts > i {
				panic("killed")
			}
		}
		j, r := reviewDeployment(t, h.SiteManager, s, management.SaveWorker, ownWorker("mail", "php glueful "+line, 2))
		killedIn(t, func() { h.Execute(t.Context(), j, r, func() bool { return true }) })
		h.docker.crash = nil
		if out := h.Recover(j); out.State != agent.Review {
			t.Fatal(out)
		}
		after("1:" + line + " 2:" + line)
	}
}

// Everything but an own command works as before on an older server.
func TestSaveWorkerOnOlderInventory(t *testing.T) {
	h := setupHostLab(t, 30)
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	s := h.online(t, id)
	if _, _, e := h.ManagementDeployment(t.Context(), id, management.SaveWorker, ownWorker("mail", ownLine, 1)); !errors.Is(e, errNeeds32) {
		t.Fatal(e)
	}
	applyDeployment(t, h.SiteManager, s, management.SaveWorker, management.Selection{Group: "default", Definition: "laravel-queue-v1", Queues: "high", Replicas: 1, Drain: 30})
	if h.runningWorkers("default") != "1:queue:work --queue=high" {
		t.Fatal(h.runningWorkers("default"))
	}
	out, e := h.ManagementProcesses(t.Context(), id, 1, 25, "")
	if e != nil || out.Upgrade != "keelstead inventory upgrade --to=31" || !out.Groups[0].Hidden {
		t.Fatal(out, e)
	}
}

var errFull = errors.New("no address left")

type fullBridge struct{ *setupDocker }

func (fullBridge) CheckBridge(context.Context, site.Site, []site.Process, int) error { return errFull }
