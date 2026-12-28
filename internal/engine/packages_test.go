// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

func packageRun() PackageRun {
	return PackageRun{Server: "host", Job: uuid.NewString(), Image: "php", ImageID: "id", Args: []string{"php", "x"}, WorkingDir: "/app",
		Folders: []site.Mount{{Source: "/a", Target: "/app", Writable: true}, {Source: "/b", Target: "/composer"}},
		Hosts:   map[string][]netip.Addr{"b.example.com": {netip.MustParseAddr("93.184.215.2")}, "a.example.com": {netip.MustParseAddr("93.184.215.1")}}, Limit: 10 * time.Minute}
}

func TestPackageContainer(t *testing.T) {
	run := packageRun()
	made := func() (client.ContainerCreateOptions, container.InspectResponse) {
		o := packageOptions(run, "net")
		h := *o.HostConfig
		return o, container.InspectResponse{ID: "c", Image: "id", Config: o.Config, HostConfig: &h, Mounts: make([]container.MountPoint, 2)}
	}
	o, c := made()
	h := o.HostConfig
	if o.Config.User != "65532:65532" || !h.ReadonlyRootfs || !slices.Equal(h.CapDrop, []string{"ALL"}) || !slices.Equal(h.SecurityOpt, []string{"no-new-privileges=true"}) || h.Memory != 512<<20 || h.MemorySwap != h.Memory || *h.PidsLimit != 128 || h.LogConfig.Type != "none" || h.RestartPolicy.Name != "no" {
		t.Fatalf("%+v", h)
	}
	// It is of no site and no command, so nothing else ends or serves it.
	if len(o.Config.Labels) != 2 || o.Config.Labels["dev.keelstead.server"] != "host" || o.Config.Labels[packageLabel] != run.Job {
		t.Fatal(o.Config.Labels)
	}
	if !slices.Equal(h.ExtraHosts, []string{"a.example.com:93.184.215.1", "b.example.com:93.184.215.2"}) || !slices.Equal(h.DNS, []netip.Addr{loopback}) {
		t.Fatal(h.ExtraHosts, h.DNS)
	}
	if !slices.Equal(o.Config.Entrypoint, []string{"/usr/bin/timeout", "-s", "KILL", "615"}) || h.Mounts[0].ReadOnly || !h.Mounts[1].ReadOnly {
		t.Fatal(o.Config.Entrypoint, h.Mounts)
	}
	if err := verifyPackages(run, o, c); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*container.InspectResponse){
		"image": func(c *container.InspectResponse) { c.Image = "other" }, "network": func(c *container.InspectResponse) { c.HostConfig.NetworkMode = "bridge" },
		"DNS": func(c *container.InspectResponse) { c.HostConfig.DNS = nil }, "hosts": func(c *container.InspectResponse) { c.HostConfig.ExtraHosts = []string{"x:1.1.1.1"} },
		"rights": func(c *container.InspectResponse) { c.HostConfig.Privileged = true }, "capability": func(c *container.InspectResponse) { c.HostConfig.CapAdd = []string{"NET_ADMIN"} },
		"folder": func(c *container.InspectResponse) { c.HostConfig.Binds = []string{"/:/x"} }, "volume": func(c *container.InspectResponse) { c.Mounts = append(c.Mounts, container.MountPoint{}) },
		"system": func(c *container.InspectResponse) { c.HostConfig.ReadonlyRootfs = false }, "log": func(c *container.InspectResponse) { c.HostConfig.LogConfig.Type = "json-file" },
	} {
		o, c := made()
		change(&c)
		if verifyPackages(run, o, c) == nil {
			t.Error("accepted another", name)
		}
	}
	if o := packageOptions(run, "none"); o.HostConfig.NetworkMode != "none" || len(o.HostConfig.ExtraHosts) != 0 {
		t.Error("hosts without a network")
	}
}

func TestPackageOutput(t *testing.T) {
	var in bytes.Buffer
	in.Write(frame(1, "[1,\n2]"))
	in.Write(frame(2, "fine\nuse my-secret here\nlast"))
	var answer head
	var raw, masked tail
	if err := packageOutput(&in, &answer, &raw, &masked, []string{"my-secret"}); err != nil {
		t.Fatal(err)
	}
	all, _ := raw.last()
	safe, _ := masked.last()
	if string(answer.buf) != "[1,\n2]\n" || !strings.Contains(all, "my-secret") || strings.Contains(safe, "my-secret") || !strings.Contains(safe, "fine\n[redacted]\n") {
		t.Fatalf("%q %q %q", answer.buf, all, safe)
	}
}

// Only what is Composer's own on this server is removed.
func TestSweepPackages(t *testing.T) {
	var removed []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mine := map[string]string{"dev.keelstead.server": "host", packageLabel: "job"}
		other := map[string]string{"dev.keelstead.server": "other", packageLabel: "job"}
		switch path := r.URL.Path[strings.Index(r.URL.Path[1:], "/")+1:]; {
		case r.Method == "DELETE":
			removed = append(removed, path)
			w.WriteHeader(http.StatusNoContent)
		case path == "/containers/json":
			_ = json.NewEncoder(w).Encode([]container.Summary{{ID: "a", Labels: mine}, {ID: "b", Labels: other}, {ID: "c", Labels: map[string]string{"dev.keelstead.server": "host"}}})
		case path == "/networks":
			_ = json.NewEncoder(w).Encode([]network.Summary{{Network: network.Network{ID: "n", Labels: mine}}, {Network: network.Network{ID: "m", Labels: other}}})
		default:
			t.Error(r.Method, path)
		}
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost(srv.URL), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Docker{api: api}).SweepPackages(t.Context(), "host"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{"/containers/a", "/networks/n"}) {
		t.Fatal(removed)
	}
}
