// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"testing"
)

func TestProcessIdentity(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, ID: "site", ServerID: "host", Active: site.Candidate{ID: "live", Image: "digest", ImageID: "verified"}}
	p := site.Process{Role: "worker", Generation: "command", Args: []string{"/probe", "a b"}, GraceSeconds: 30}
	opts := processOptions(s, p, site.Environment{Postgres: true, UploadDir: "/uploads"}, "bridge-id")
	h := opts.HostConfig
	if len(h.PortBindings) != 0 || len(h.Mounts) != 2 || h.NetworkMode != "bridge-id" || !h.ReadonlyRootfs || h.Privileged || opts.Config.StopSignal != "SIGTERM" || h.RestartPolicy.Name != "unless-stopped" {
		t.Fatal("unsafe process settings")
	}
	c := container.InspectResponse{ID: "id", Image: "verified", Name: "/" + opts.Name, Config: opts.Config, HostConfig: h, State: &container.State{Running: true}}
	if state, err := processState(s, p, c); err != nil || state != "running" {
		t.Fatal(state, err)
	}
	for k, v := range c.Config.Labels {
		c.Config.Labels[k] = "foreign"
		if _, err := processState(s, p, c); err == nil {
			t.Fatal("accepted wrong label", k)
		}
		c.Config.Labels[k] = v
	}
	c.Config.Cmd[0] = "changed"
	if _, err := processState(s, p, c); err == nil {
		t.Fatal("adopted unrelated command")
	}
}
