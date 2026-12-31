// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func TestImageIdentity(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	image := "docker.io/team/demo" + digest
	var res client.ImageInspectResult
	if err := json.Unmarshal([]byte(`{"Config":{}}`), &res); err != nil {
		t.Fatal(err)
	}
	res.Architecture = target.Architecture
	res.ID = strings.TrimPrefix(digest, "@")
	res.Os = "linux"
	res.RepoDigests = []string{"team/demo" + digest}
	if err := verifyImage(image, res, nil); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"docker.io/other/demo" + digest, image[:len(image)-1] + "b"} {
		if verifyImage(invalid, res, nil) == nil {
			t.Fatal("accepted incorrect repository digest")
		}
	}
	res.Architecture = "unknown"
	if verifyImage(image, res, nil) == nil {
		t.Fatal("accepted wrong architecture")
	}
	res.Architecture = target.Architecture
	res.Config.Volumes = map[string]struct{}{"/data": {}}
	if verifyImage(image, res, nil) == nil {
		t.Fatal("allowed an anonymous volume")
	}
	kept := &keeps{folders: []site.Folder{{Path: "/data", Kept: true}}}
	if err := verifyImage(image, res, kept); err != nil {
		t.Fatal(err)
	}
	res.Config.Volumes["/data/x"] = struct{}{}
	var wrong site.VolumeError
	if err := verifyImage(image, res, kept); !errors.As(err, &wrong) || wrong.Path != "/data/x" {
		t.Fatal(err)
	}
}

func TestPrivateBinding(t *testing.T) {
	s := site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Port: 8080}, Candidate: site.Candidate{ID: "job", ContainerID: "container", Image: "image"}}
	opts := createOptions(s, "bridge-id", "32768")
	h := opts.HostConfig
	if h.Privileged || !h.ReadonlyRootfs || len(h.Binds) != 0 || h.PublishAllPorts || len(h.PortBindings) != 1 || h.PortBindings[backend(s)][0].HostIP != loopback ||
		len(h.CapDrop) != 1 || h.CapDrop[0] != "ALL" || h.Memory == 0 || h.NanoCPUs == 0 || h.PidsLimit == nil || !h.RestartPolicy.IsUnlessStopped() || opts.Config.User != "65532:65532" {
		t.Fatal("invalid launch restrictions")
	}
	c := container.InspectResponse{ID: "container", State: &container.State{Running: true}, Config: opts.Config, NetworkSettings: &container.NetworkSettings{Ports: h.PortBindings}}
	b := h.PortBindings[backend(s)]
	c.Image = "verified-id"
	s.Candidate.ImageID = c.Image
	if _, err := binding(s, c); err == nil {
		t.Fatal("missing persistent binding accepted")
	}
	c.HostConfig = h
	c.Image = "sibling-id"
	if _, err := binding(s, c); !errors.Is(err, ErrImagePull) {
		t.Fatal("image mismatch lost its fixed failure", err)
	}
	c.Image = s.Candidate.ImageID
	if port, err := binding(s, c); err != nil || port != 32768 {
		t.Fatal(port, err)
	}
	s.Candidate.Port = 32768
	c.HostConfig.Memory = 512 << 20
	if state, err := runtimeState(s, c); err != nil || state.MemoryMiB != 512 {
		t.Fatal(state, err)
	}
	b[0].HostIP = netip.MustParseAddr("0.0.0.0")
	if _, err := binding(s, c); err == nil {
		t.Fatal("accepted public listener")
	}
	b[0].HostIP = loopback
	c.NetworkSettings.Ports[network.MustParsePort("8888/tcp")] = b
	if _, err := binding(s, c); err == nil {
		t.Fatal("accepted extra listener")
	}
	delete(c.NetworkSettings.Ports, network.MustParsePort("8888/tcp"))
	c.Config.Labels["dev.keelstead.site"] = "other"
	if _, err := binding(s, c); err == nil {
		t.Fatal("accepted different owner")
	}
}

func TestMemoryAdmission(t *testing.T) {
	s := site.Site{Spec: site.Spec{Type: "php", Port: 8080}}
	if s.ValidateMemory(128) == nil || s.ValidateMemory(65537) == nil || s.MemoryLimit() != 256 {
		t.Fatal("invalid PHP limits")
	}
	s.MemoryMiB = 512
	h := createOptions(s, "net", "45000").HostConfig
	if h.Memory != 512<<20 || h.MemorySwap != h.Memory {
		t.Fatal("incorrect limit")
	}
	mem := "MemTotal: 1048576 kB\nMemAvailable: 819200 kB"
	if capacity(mem, 256, 512) != nil || capacity(mem, 512, 512) == nil || capacity(mem, 0, 768) == nil {
		t.Fatal("incorrect admission")
	}
}

func TestBridgePool(t *testing.T) {
	used := []netip.Prefix{netip.MustParsePrefix("10.246.0.0/24"), netip.MustParsePrefix("10.246.1.2/32")}
	for range 80 {
		p, err := chooseSubnet(used)
		if err != nil || p.Bits() != 26 {
			t.Fatal(p, err)
		}
		for _, u := range used {
			if u.Overlaps(p) {
				t.Fatal("overlap", p, u)
			}
		}
		used = append(used, p)
	}
	released := used[2]
	p, err := chooseSubnet(append(used[:2], used[3:]...))
	if err != nil || p != released {
		t.Fatal("failed reuse", p, err)
	}
	if _, err = chooseSubnet([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}); err == nil {
		t.Fatal("ignored exhaustion")
	}
}

func TestStageBridge(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, Candidate: site.Candidate{ID: "01234567-abcd-4000-8000-123456789012"}}
	for _, environment := range []string{"production", "staging"} {
		s.EnvironmentName = environment
		name, err := bridgeName(s)
		h := createOptions(s, "net", "31000").HostConfig
		if err != nil || len(name) != 15 || !strings.HasPrefix(name, "ks-app-") {
			t.Fatal(name, err)
		}
		if environment == "staging" {
			if name != "ks-app-s0123456" || len(h.DNS) != 1 || h.DNS[0] != loopback || labels(s)["dev.keelstead.environment"] != "staging" {
				t.Fatal(name, h.DNS)
			}
			run := commandOptions(s, site.Environment{}, []string{"test"}).HostConfig
			if run.NetworkMode != "none" || len(run.DNS) != 0 {
				t.Fatal("one-off networking")
			}
		} else if name != "ks-app-01234567" || len(h.DNS) != 0 {
			t.Fatal("changed production networking")
		}
	}
}

func TestCreatedRecoveryBinding(t *testing.T) {
	s := site.Site{Recovery: true, Stopped: true, ID: "site", ServerID: "host", Spec: site.Spec{Port: 8080}, Candidate: site.Candidate{ID: "job", ContainerID: "container", Image: "image", ImageID: "local"}}
	opts := createOptions(s, "bridge", "32768")
	c := container.InspectResponse{ID: "container", Image: "local", State: &container.State{Status: "created"}, Config: opts.Config, HostConfig: opts.HostConfig}
	if port, err := createdBinding(s, c); err != nil || port != 32768 {
		t.Fatal(port, err)
	}
	c.State.Status = "exited"
	if _, err := createdBinding(s, c); err == nil {
		t.Fatal("accepted a previously started container")
	}
	c.State.Status = "created"
	c.HostConfig.PortBindings[backend(s)][0].HostIP = netip.MustParseAddr("0.0.0.0")
	if _, err := createdBinding(s, c); err == nil {
		t.Fatal("accepted public binding")
	}
}

func TestReleaseBridgeLimits(t *testing.T) {
	used := []netip.Prefix{netip.MustParsePrefix("10.246.0.24/29"), netip.MustParsePrefix("10.246.0.99/32")}
	if got, err := chooseSubnet(used); err != nil || got.String() != "10.246.0.128/26" {
		t.Fatal(got, err)
	}
	if got, err := findSubnets(nil, 1024); err != nil || got.String() != "10.246.255.192/26" {
		t.Fatal(got, err)
	}
	if _, err := findSubnets(nil, 1025); err != ErrBridgePool {
		t.Fatal(err)
	}
	if CheckReleaseSize(60) != nil || CheckReleaseSize(61) == nil {
		t.Fatal("expected room for web plus 60 processes")
	}
}

func TestContainerPortReservation(t *testing.T) {
	for _, p := range []int{9999, 10000, 15555, 19999, 20000, 32768} {
		if containerPortAllowed(p) != (p < 10000 || p > 19999) {
			t.Fatal(p)
		}
	}
}
