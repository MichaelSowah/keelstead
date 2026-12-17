// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/site"
)

// Use the real adapter, except for provisioning the first release exactly
// on the legacy subnet size. Never resize a running network in the test.
type legacyBridgeDocker struct {
	*engine.Docker
	t *testing.T
}

func bridgeCLI(t *testing.T, args ...string) string {
	t.Helper()
	data, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %s: %v", args[0], data, err)
	}
	return strings.TrimSpace(string(data))
}

func (d legacyBridgeDocker) Create(ctx context.Context, s site.Site, env site.Environment) (string, error) {
	if s.Revision != 0 {
		return d.Docker.Create(ctx, s, env)
	}
	labels := []string{"--label", "dev.keelstead.server=" + s.ServerID, "--label", "dev.keelstead.site=" + s.ID, "--label", "dev.keelstead.candidate=" + s.Candidate.ID}
	name := "keelstead-" + s.Candidate.ID
	network := append([]string{"network", "create", "--subnet=10.246.0.0/29", "--opt", "com.docker.network.bridge.name=ks-app-" + s.Candidate.ID[:8]}, labels...)
	id := bridgeCLI(d.t, append(network, name)...)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	port := l.Addr().String()
	if err = l.Close(); err != nil {
		return "", err
	}
	container := append([]string{"create", "--network", id, "--name", name, "--user=65532:65532", "--memory=128m", "--publish", port + ":8080"}, labels...)
	return bridgeCLI(d.t, append(container, s.Candidate.Image)...), nil
}

// Opt in only on a disposable Docker Engine with the two pinned background
// fixture images in a local registry. Caddy is simulated, web probes are real.
func TestDockerWorkerBridges(t *testing.T) {
	first, second := os.Getenv("KEELSTEAD_BRIDGE_FIRST"), os.Getenv("KEELSTEAD_BRIDGE_SECOND")
	if first == "" || second == "" {
		t.Skip("requires two background fixture images on a disposable Docker Engine")
	}
	ctx := t.Context()
	m, _ := backupFixture(t)
	m.services = func() []Check { return nil }
	m.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		return legacyBridgeDocker{d, t}, err
	}
	const domain = "workers.test"
	s, err := m.Create(site.Spec{Domain: domain, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	filter := "label=dev.keelstead.site=" + s.ID
	defer func() {
		for _, id := range strings.Fields(bridgeCLI(t, "ps", "-aq", "--filter", filter)) {
			bridgeCLI(t, "rm", "-f", id)
		}
		for _, id := range strings.Fields(bridgeCLI(t, "network", "ls", "-q", "--filter", filter)) {
			bridgeCLI(t, "network", "rm", id)
		}
	}()
	must(t, m.Authorize(domain, strings.Split(first, "@")[0]))
	must(t, m.SetMemory(domain, 128))
	must(t, m.EnableUploads(domain))
	must(t, m.UpgradeWorkers(ctx))
	deploy := func(image string, rev int64) {
		c, err := m.Launch(ctx, domain, image, rev)
		must(t, err)
		must(t, m.Activate(ctx, domain, c.ID, "local", rev))
	}
	group := func(name string, count int) site.Process {
		p := groupRequest(name, count)
		p.Args = []string{"/app", "worker"}
		return p
	}
	scheduler := schedulerProcess()
	scheduler.Args = []string{"/app", "scheduler"}
	check := func(rev int64, prefix string, n int) string {
		t.Helper()
		live, e := m.recorded(domain)
		must(t, e)
		name := "keelstead-" + live.Active.ID
		got := bridgeCLI(t, "network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}} {{len .Containers}}", name)
		if live.Revision != rev || !strings.HasSuffix(got, fmt.Sprintf("/%s %d", prefix, n)) {
			t.Fatal(live.Revision, got)
		}
		state, e := m.ProcessStatus(ctx, domain, "scheduler")
		must(t, e)
		if state.State != "running" || state.Owner != live.Active.ID {
			t.Fatal(state)
		}
		t.Log("revision", rev, "subnet and endpoint count", got)
		return bridgeCLI(t, "inspect", "-f", "{{.Id}}", "keelstead-"+s.ID+"-scheduler")
	}
	deploy(first, 0)
	must(t, m.SetProcess(ctx, domain, group("reports", 4)))
	full := read(t, m.host.database())
	var exhausted *engine.BridgeCapacityError
	if e := m.SetProcess(ctx, domain, scheduler); !errors.As(e, &exhausted) || !bytes.Equal(full, read(t, m.host.database())) {
		t.Fatalf("scheduler should be refused before saving: %v", e)
	}
	// Bypass admission only in this fixture to exercise Docker's own
	// exhaustion response (e.g. another client claimed the last address).
	live, err := m.recorded(domain)
	must(t, err)
	d, err := engine.Local()
	must(t, err)
	defer d.Close()
	probe := scheduler
	probe.Generation = s.ID
	err = d.StartProcess(ctx, live, probe, site.Environment{})
	if !errors.Is(err, engine.ErrNoAddress) {
		t.Fatalf("expected Docker address error, got %v", err)
	}
	t.Log(err)
	bridgeCLI(t, "rm", "-f", "keelstead-"+s.ID+"-scheduler")
	must(t, m.ScaleWorkers(ctx, domain, "reports", 3))
	must(t, m.SetProcess(ctx, domain, scheduler))
	owner := check(1, "29", 5)
	before := read(t, m.host.database())
	for _, e := range []error{m.ScaleWorkers(ctx, domain, "reports", 4), m.SetProcess(ctx, domain, group("mail", 4))} {
		var capacity *engine.BridgeCapacityError
		if !errors.As(e, &capacity) || capacity.Bits != 29 || !strings.Contains(e.Error(), "Deploy again") {
			t.Fatal(e)
		}
		t.Log(e)
	}
	if !bytes.Equal(before, read(t, m.host.database())) || check(1, "29", 5) != owner {
		t.Fatal("rejected growth changed state")
	}
	deploy(second, 1)
	check(2, "26", 5)
	_, err = m.DisableWorkerGroup(ctx, domain, "reports")
	must(t, err)
	must(t, m.SetProcess(ctx, domain, group("mail", 4)))
	must(t, m.SetProcess(ctx, domain, group("imports", 2)))
	must(t, m.SetProcess(ctx, domain, group("", 1)))
	check(2, "26", 9)
	deploy(first, 2)
	check(3, "26", 9)
	must(t, m.Rollback(ctx, domain, 3))
	owner = check(4, "26", 9)
	must(t, m.Reconcile(ctx))
	if check(4, "26", 9) != owner {
		t.Fatal("reconcile replaced a healthy scheduler")
	}

	// Occupy 21 additional addresses on this real /26. A new 32-slot
	// group would require 62 addresses. Neither RAM nor a simulated
	// Docker implementation should decide this refusal.
	live, err = m.recorded(domain)
	must(t, err)
	var fillers []string
	for range 21 {
		id := bridgeCLI(t, "run", "-d", "--network", "keelstead-"+live.Active.ID,
			"--label", "dev.keelstead.site="+s.ID, "--memory=32m", "--memory-swap=32m", "--user=65532:65532", second)
		fillers = append(fillers, id)
	}
	before = read(t, m.host.database())
	err = m.SetProcess(ctx, domain, group("overflow", 32))
	if !errors.As(err, &exhausted) || exhausted.Bits != 26 || exhausted.Need != 41 || exhausted.Available != 40 {
		t.Fatalf("expected /26 refusal, got %v", err)
	}
	t.Log(err)
	if !bytes.Equal(before, read(t, m.host.database())) || check(4, "26", 30) != owner {
		t.Fatal("rejected /26 growth changed inventory or scheduler")
	}
	bridgeCLI(t, append([]string{"rm", "-f"}, fillers...)...)
	check(4, "26", 9)
}
