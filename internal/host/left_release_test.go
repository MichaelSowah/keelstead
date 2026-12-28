// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// reviewRollback reviews one as the dashboard does.
func (h *setupHost) reviewRollback(t *testing.T, s site.Site) (agent.Job, agent.Request) {
	t.Helper()
	p, b, err := h.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !p.Eligible {
		t.Fatalf("%+v", p)
	}
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: s.Domain, ExpectedRevision: p.CurrentRevision, PlanDigest: p.Digest}
	return agent.Job{ID: r.ID, Domain: s.Domain, Binding: b, Operation: "rollback", ExpectedRevision: p.CurrentRevision}, r
}

// bridgeDocker is asked for the network when a version is ready to switch.
type bridgeDocker struct {
	*setupDocker
	check func()
}

func (d bridgeDocker) CheckBridge(ctx context.Context, s site.Site, p []site.Process, n int) error {
	d.check()
	return d.setupDocker.CheckBridge(ctx, s, p, n)
}

// The agent is killed at every call to the engine before the switch. The older
// version, or the same one again, is removed when the agent starts, and the
// owner can try again at once.
func TestStartedAgainIsKilled(t *testing.T) {
	kill := func() { panic("killed") }
	for _, code := range []string{"files", "image"} {
		h := newFilesLab(t)
		id := h.now().ID
		version := func(name string) site.Release {
			if code == "image" {
				return site.Release{Image: stageRepo + "@" + map[string]string{"one": updateDigest, "two": secondDigest}[name]}
			}
			r := commitOf(t, h.SiteManager, name)
			r.Tree.Commands = site.EncodeCommands([]site.Command{{Text: "php make.php", Limit: 1}})
			return r
		}
		h.deploy(version("one"))
		s := h.deploy(version("two"))
		connect := h.connect
		steps := []string{"container", "start of the web server", "switch"}
		if code == "files" {
			steps = append([]string{"create", "start", "wait", "ended", "output", "remove"}, steps...)
		}
		for _, op := range []string{"rollback", "restart"} {
			for _, step := range steps {
				name := code + " " + op + " " + step
				// So the file commands run again.
				must(t, os.RemoveAll(filepath.Join(h.host.sites, id, id, madeFolders)))
				h.docker.deploy = commandLab{at: func(at, _ string) {
					if at == step {
						kill()
					}
				}}
				switch step {
				case "container":
					h.docker.crash = kill
				case "start of the web server":
					h.docker.starting = func() error { kill(); return nil }
				case "switch":
					h.connect = func() (candidateEngine, error) { return bridgeDocker{h.docker, kill}, nil }
				}
				j, r := h.reviewRollback(t, s)
				if op == "restart" {
					j, r = reviewDeployment(t, h.SiteManager, s, op, management.Selection{})
				}
				h.killed(t, j, r)
				h.docker.crash, h.docker.starting, h.docker.deploy.at, h.connect = nil, nil, nil, connect
				started := len(h.docker.deploy.started)
				out := h.Recover(j)
				if out != (agent.Result{State: agent.Failed, Info: "nothing switched"}) || h.Recover(j) != out {
					t.Error(name, out)
				}
				now := h.now()
				if now.Candidate.Open() || now.Active != s.Active || now.Revision != s.Revision {
					t.Fatalf("%s: %+v", name, now)
				}
				if len(h.docker.deploy.runs) != 0 || len(h.docker.deploy.started) != started {
					t.Fatal(name, "left or started a command")
				}
				must(t, h.CanAcknowledge(j))
			}
		}
		j, r := h.reviewRollback(t, s)
		if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
			t.Fatal(code, out)
		}
	}
}

// awayDocker stops to answer at one of its calls.
type awayDocker struct {
	*setupDocker
	at      string
	away    bool
	removed int // Attempts to remove a web container.
	back    int // After so many questions it answers again.
	asked   func()
}

var errAway = errors.New("cannot connect to Docker")

func (d *awayDocker) gone(step string) error {
	if d.away = d.away || step != "" && d.at == step; d.away {
		return errAway
	}
	return nil
}
func (d *awayDocker) StartCommand(ctx context.Context, s site.Site, env site.Environment, r engine.CommandRun) error {
	return errors.Join(d.setupDocker.StartCommand(ctx, s, env, r), d.gone("file command"))
}
func (d *awayDocker) InspectCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	if err := d.gone(""); err != nil {
		return engine.CommandResult{State: engine.CommandMissing, Code: -1}, err
	}
	return d.setupDocker.InspectCommand(ctx, s, r)
}
func (d *awayDocker) WaitCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	if d.away {
		return d.InspectCommand(ctx, s, r)
	}
	return d.setupDocker.WaitCommand(ctx, s, r)
}
func (d *awayDocker) StopCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	if d.away {
		return d.InspectCommand(ctx, s, r)
	}
	return d.setupDocker.StopCommand(ctx, s, r)
}
func (d *awayDocker) LeftCommands(ctx context.Context, server string) ([]engine.LeftCommand, error) {
	if d.away && d.asked != nil {
		d.asked()
	}
	if d.back--; d.back == 0 {
		d.away = false
	}
	if err := d.gone(""); err != nil {
		return nil, err
	}
	return d.setupDocker.LeftCommands(ctx, server)
}
func (d *awayDocker) RemoveCommand(ctx context.Context, s site.Site, r engine.CommandRun) error {
	if err := d.gone(""); err != nil {
		return err
	}
	return d.setupDocker.RemoveCommand(ctx, s, r)
}
func (d *awayDocker) Start(ctx context.Context, s site.Site) error {
	if err := d.gone("web server"); err != nil {
		return err
	}
	return d.setupDocker.Start(ctx, s)
}
func (d *awayDocker) Remove(ctx context.Context, s site.Site) error {
	d.removed++
	if err := d.gone(""); err != nil {
		return err
	}
	return d.setupDocker.Remove(ctx, s)
}

// Docker goes away while a version starts. The request has an end, the answer
// says why the next one must wait, and once Docker is back the agent removes the
// rest by itself or at the next look.
func TestReleaseIsRemovedLater(t *testing.T) {
	for _, at := range []string{"file command", "web server"} {
		h := newDeployLab(t, site.Command{Text: "php make.php", Limit: 1})
		h.SiteManager = h.forAgent()
		h.save(t, h.domain, site.CommandSet{Files: []site.Command{{Text: "php make.php", Limit: 1}}})
		applyDeployment(t, h.SiteManager, h.now(), "update", management.Selection{Prepared: h.zipped(t, page("two", nil)).ID})
		next := management.Selection{Prepared: h.zipped(t, page("three", nil)).ID}
		docker := &awayDocker{setupDocker: h.docker}
		h.connect = func() (candidateEngine, error) { return docker, nil }
		s := h.now()
		for _, op := range []string{"update", "restart", "rollback"} {
			name := at + " " + op
			in := management.Selection{}
			if op == "update" {
				in = next
			}
			must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders)))
			var j agent.Job
			var r agent.Request
			if op == "rollback" {
				j, r = h.reviewRollback(t, s)
			} else {
				j, r = reviewDeployment(t, h.SiteManager, s, op, in)
			}
			docker.at = at
			out := h.Execute(t.Context(), j, r, func() bool { return true })
			want := "removal_pending"
			if at == "file command" {
				want = string(site.FilesCommand)
			}
			if out.State != agent.Failed || planCode(agent.Refusal(out.Info)) != want || h.Recover(j) != out {
				t.Fatal(name, out)
			}
			now := h.now()
			if now.Candidate.Step != "removing" || now.Active != s.Active || now.Revision != s.Revision {
				t.Fatalf("%s: %+v", name, now)
			}
			// Docker is still away. Nobody holds the host to find that out.
			docker.removed = 0
			if err := h.removeLeft(t.Context()); !errors.Is(err, errAway) || docker.removed != 0 {
				t.Fatal(name, err, docker.removed)
			}
			for _, next := range []string{"update", "restart"} {
				if _, _, err := h.ManagementDeployment(t.Context(), s.ID, next, management.Selection{Prepared: in.Prepared}); planCode(err) != "removal_pending" {
					t.Fatal(name, err)
				}
			}
			if p, _, err := h.ManagementRollback(t.Context(), s.ID); err != nil || p.Refusal != "removal_pending" {
				t.Fatal(name, p.Refusal, err)
			}
			docker.at, docker.away = "", false
			started := len(h.docker.deploy.started)
			if op == "update" {
				must(t, h.removeLeft(t.Context()))
			} else if op == "restart" {
				reviewDeployment(t, h.SiteManager, s, "restart", management.Selection{})
			} else {
				h.reviewRollback(t, s)
			}
			if now = h.now(); now.Candidate.Open() || now.Active != s.Active || len(h.docker.deploy.runs) != 0 || len(h.docker.deploy.started) != started {
				t.Fatalf("%s: %+v", name, now.Candidate)
			}
		}
		if s = applyDeployment(t, h.SiteManager, s, "update", next); s.Revision != 3 {
			t.Fatal(at, s.Revision)
		}
	}
}

// The agent was killed, and Docker is not back yet when it starts again. The
// request waits for it without holding the host, and then ends as if Docker had
// been there. After the limit somebody has to look.
func TestAgentStartsBeforeDocker(t *testing.T) {
	wait, poll := dockerWait, dockerPoll
	t.Cleanup(func() { dockerWait, dockerPoll = wait, poll })
	dockerPoll = time.Millisecond
	command := site.Command{Text: "php make.php", Limit: 1}
	h := newDeployLab(t, command)
	h.SiteManager = h.forAgent()
	applyDeployment(t, h.SiteManager, h.now(), "update", management.Selection{Prepared: h.zipped(t, page("two", nil)).ID})
	next := management.Selection{Prepared: h.zipped(t, page("three", nil)).ID}
	docker := &awayDocker{setupDocker: h.docker}
	h.connect = func() (candidateEngine, error) { return docker, nil }
	s := h.now()
	kill := func(op, at string) agent.Job {
		t.Helper()
		must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ID, s.ID, madeFolders)))
		var j agent.Job
		var r agent.Request
		switch op {
		case "rollback":
			j, r = h.reviewRollback(t, s)
		case "restart":
			j, r = reviewDeployment(t, h.SiteManager, s, op, management.Selection{})
		default:
			j, r = reviewDeployment(t, h.SiteManager, s, op, next)
		}
		if at == "web server" {
			h.docker.starting = func() error { panic("killed") }
		} else {
			h.docker.deploy.at = func(step, _ string) {
				if step == "start" {
					panic("killed")
				}
			}
		}
		h.killed(t, j, r)
		h.docker.starting, h.docker.deploy.at = nil, nil
		return j
	}
	for _, op := range []string{"update", "restart", "rollback"} {
		for _, at := range []string{"file command", "web server"} {
			name := op + " " + at
			j := kill(op, at)
			if h.StillRuns(j) {
				t.Fatal(name, "waits although Docker answers")
			}
			docker.away, docker.back = true, 0
			if !h.StillRuns(j) {
				t.Fatal(name, "does not wait")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			if out, done := h.WaitLate(ctx, j); done {
				t.Fatal(name, "the next agent waits again", out)
			}
			cancel()
			docker.back, docker.asked = 3, func() {
				free, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				must(t, h.inventoryContext(free, true, func(*inventory.Store, inventory.Server) error { return nil }))
			}
			started := len(h.docker.deploy.started)
			out, done := h.WaitLate(t.Context(), j)
			docker.asked = nil
			if now := h.now(); !done || out.State != agent.Failed || now.Candidate.Open() || now.Active != s.Active || len(h.docker.deploy.runs) != 0 || len(h.docker.deploy.started) != started {
				t.Fatalf("%s: %v %+v", name, out, now.Candidate)
			}
			if h.StillRuns(j) {
				t.Fatal(name, "it has ended")
			}
		}
	}
	dockerWait = 10 * time.Millisecond
	j := kill("restart", "web server")
	docker.away, docker.back = true, 0
	if out, done := h.WaitLate(t.Context(), j); !done || out.State != agent.Review {
		t.Fatal(out, done)
	}
}

// The agent is killed while one of the other actions starts a version. That
// request needs a look as before, but the pass removes what it left, and nothing
// else: a version that waits on the other site of the pair stays.
func TestStartingIsKilled(t *testing.T) {
	kill := func() { panic("killed") }
	try := func(h *setupHost, name string, s site.Site, op string, in management.Selection, steps ...string) {
		t.Helper()
		m := h.forAgent()
		all := func() (list []site.Site) {
			must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) { list, err = db.Sites(); return }))
			for i := range list {
				if list[i].ID == s.ID {
					list[i].Candidate = site.Candidate{}
				}
			}
			return
		}
		for _, step := range steps {
			at := name + " " + op + " " + step
			var j agent.Job
			var r agent.Request
			if op == "deploy" {
				r = agent.Request{ID: uuid.NewString(), Operation: op, Domain: s.Domain, Mode: "local", ExpectedRevision: s.Revision, Image: stageRepo + "@" + in.Digest}
				b, err := m.Bind(r)
				must(t, err)
				j = agent.Job{ID: r.ID, Domain: s.Domain, Binding: b, Operation: op, ExpectedRevision: s.Revision}
			} else {
				j, r = reviewDeployment(t, m, s, op, in)
			}
			before, running, trees := all(), maps.Clone(h.docker.running), stored(t, m)
			switch step {
			case "image":
				h.docker.pull = func() error { kill(); return nil }
			case "container":
				h.docker.crash = kill
			case "web server":
				h.docker.starting = func() error { kill(); return nil }
			default:
				must(t, os.RemoveAll(filepath.Join(h.host.sites, s.ApplicationID, s.ID, madeFolders)))
				h.docker.deploy.at = func(at, _ string) {
					if at == step {
						kill()
					}
				}
			}
			h.killed(t, j, r)
			h.docker.pull, h.docker.crash, h.docker.starting, h.docker.deploy.at = nil, nil, nil, nil
			started := len(h.docker.deploy.started)
			if out := m.Recover(j); out.State != agent.Review {
				t.Fatal(at, out)
			}
			left, err := m.recorded(s.Domain)
			must(t, err)
			if !left.Candidate.Open() {
				t.Fatal(at, "left nothing")
			}
			must(t, m.removeLeft(t.Context()))
			now, err := m.recorded(s.Domain)
			must(t, err)
			if now.Candidate.Open() || now.Candidate.ID != left.Candidate.ID || len(h.docker.deploy.runs) != 0 || len(h.docker.deploy.started) != started {
				t.Fatalf("%s: %+v", at, now.Candidate)
			}
			if !reflect.DeepEqual(all(), before) || !reflect.DeepEqual(h.docker.running, running) || !slices.Equal(stored(t, m), trees) {
				t.Fatal(at, "changed something else")
			}
			must(t, m.CanAcknowledge(j))
		}
	}
	engine := []string{"image", "container", "web server"}

	// Finished images. A version of production waits while staging is killed, and
	// the other way round.
	h, prod, st := stagedLab(t)
	st = h.stageLaunch(t, st, secondDigest)
	st = applyDeployment(t, h.SiteManager, st, "stage-activate", onStage(st))
	next := management.Selection{Digest: stagedDigests[1]}
	prod = applyDeployment(t, h.SiteManager, prod, "launch", next)
	try(h, "image", st, "stage-launch", next, engine...)
	try(h, "image", st, "stage-root", management.Selection{Folder: choose("web")}, engine[1:]...)
	prod = applyDeployment(t, h.SiteManager, prod, "discard", management.Selection{Candidate: prod.Candidate.ID})
	h.stageLaunch(t, st, stagedDigests[1])
	try(h, "image", prod, "launch", next, engine...)
	try(h, "image", prod, "deploy", next, engine...)

	// Versions from files, with a command that creates files.
	x := newDeployLab(t, oldCache)
	x.staged(t)
	st = x.stageOnline(t, management.Selection{Prepared: x.zipped(t, page("two", nil)).ID})
	try(x.setupHost, "files", st, "stage-launch", management.Selection{Prepared: x.zipped(t, page("three", nil)).ID},
		append(engine[1:], "create", "start", "ended", "output", "remove")...)
}

// stored lists the versions in the shared folder, without what is on its way.
func stored(t *testing.T, m SiteManager) (names []string) {
	t.Helper()
	list, err := os.ReadDir(m.host.treeRoot())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Name()[0] != '.' {
			names = append(names, e.Name())
		}
	}
	return
}

// What waits for somebody is no rest, and no reason to ask Docker every time.
func TestReadyReleaseStays(t *testing.T) {
	h := newFilesLab(t)
	h.SiteManager = h.forAgent()
	h.deploy(commitOf(t, h.SiteManager, "one"))
	c, err := h.launch(commitOf(t, h.SiteManager, "two"))
	must(t, err)
	h.connect = func() (candidateEngine, error) { return &awayDocker{setupDocker: h.docker, away: true}, nil }
	must(t, h.removeLeft(t.Context()))
	if now := h.now(); now.Candidate.ID != c.ID || now.Candidate.Step != "ready" {
		t.Fatalf("%+v", now.Candidate)
	}
}
