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

func TestMigratedWorkerIdentity(t *testing.T) {
	s := site.Site{ID: "prod", ServerID: "host", Active: site.Candidate{ID: "active", Image: "digest", ImageID: "sha"}}
	p := site.Process{Role: "worker", Generation: "old", Args: []string{"work"}, GraceSeconds: 60}
	original := processOptions(s, p, site.Environment{}, "bridge")
	c := container.InspectResponse{ID: "original", Name: "/" + original.Name, Image: "sha", Config: original.Config, HostConfig: original.HostConfig, State: &container.State{Running: true}}
	p.GroupID, p.Group, p.Slot, p.Legacy = "group", "default", 1, true
	if state, err := processState(s, p, c); err != nil || state != "running" {
		t.Fatal(state, err)
	}
	p.Generation = "foreign"
	if _, err := processState(s, p, c); err == nil {
		t.Fatal("adopted wrong generation")
	}
	p.Generation = "old"
	p.ContainerID, p.DeploymentID = "different", "active"
	if _, err := processState(s, p, c); err == nil {
		t.Fatal("adopted different container")
	}
	p.ContainerID, p.DeploymentID = "", ""
	p.Legacy = false
	if _, err := processState(s, p, c); err == nil {
		t.Fatal("reused old name")
	}
	next := processOptions(s, p, site.Environment{}, "bridge")
	c.Name, c.Config, c.HostConfig = "/"+next.Name, next.Config, next.HostConfig
	c.State = &container.State{Status: "created"}
	if state, err := processState(s, p, c); err != nil || state != "stopped" {
		t.Fatal(state, err)
	}
	labels := c.Config.Labels
	if labels["dev.keelstead.group"] != "group" || labels["dev.keelstead.slot"] != "1" {
		t.Fatal(labels)
	}
	items := []container.Summary{{ID: "renamed", Labels: labels}}
	for _, expected := range []string{"", "original"} {
		if processSlot(items, s, site.Process{Role: "worker"}, expected) == nil {
			t.Fatal("missed renamed or extra worker")
		}
	}
	labels["dev.keelstead.slot"] = "2"
	if _, err := processState(s, p, c); err == nil {
		t.Fatal("accepted wrong slot")
	}
}

func TestWorkerPeerOwnership(t *testing.T) {
	s := site.Site{ID: "site", ServerID: "host", Active: site.Candidate{ID: "live"}}
	p := site.Process{Role: "worker", GroupID: "group", Slot: 1, Generation: "gen"}
	peer := p
	peer.Slot = 2
	name := peer.ContainerName(s)
	p.Peers = map[string]site.WorkerIdentity{name: {GroupID: "group", Slot: 2, Generation: "gen", ContainerID: "two"}}
	s.Candidate = s.Active
	l := labels(s)
	l["dev.keelstead.role"] = "worker"
	l["dev.keelstead.group"] = "group"
	l["dev.keelstead.slot"] = "2"
	l["dev.keelstead.generation"] = "gen"
	items := []container.Summary{{ID: "two", Names: []string{"/" + name}, Labels: l}}
	if err := processSlot(items, s, p, ""); err != nil {
		t.Fatal(err)
	}
	for k, v := range l {
		if k == "dev.keelstead.site" || k == "dev.keelstead.role" {
			continue
		}
		l[k] = "wrong"
		if processSlot(items, s, p, "") == nil {
			t.Fatal(k)
		}
		l[k] = v
	}
	items[0].ID = "replacement"
	if processSlot(items, s, p, "") == nil {
		t.Fatal("unverified sibling")
	}
}

func TestWorkerLegacySlotIsNotItsOwnPeer(t *testing.T) {
	s := site.Site{ID: "prod", ServerID: "host", Active: site.Candidate{ID: "active"}}
	s.Candidate = s.Active
	p := site.Process{Role: "worker", GroupID: "group", Slot: 1, Generation: "old"}
	p.Peers = map[string]site.WorkerIdentity{"keelstead-prod-worker": {GroupID: "group", Slot: 1, Generation: "old", Legacy: true}}
	l := labels(s)
	l["dev.keelstead.role"] = "worker"
	l["dev.keelstead.generation"] = "old"
	items := []container.Summary{{ID: "old-id", Names: []string{"/keelstead-prod-worker"}, Labels: l}}
	if processSlot(items, s, p, "") == nil {
		t.Fatal("accepted two names for one slot")
	}
}
