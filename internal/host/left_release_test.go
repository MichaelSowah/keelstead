// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
