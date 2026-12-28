// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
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
