// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	// PackageBridge is the interface of the one network that Composer gets. The
	// rules of host/package_network.go name it. It never matches ks-app-*.
	PackageBridge = "ks-composer"
	// PackageMemory is the memory limit of Composer, in MiB.
	PackageMemory = 512

	packageLabel = "dev.keelstead.packages"
	packageNet   = "keelstead-packages"
)

// PackageRun is one run of Composer. It belongs to no version of the site: the
// container has no variable, socket, upload or network of it.
type PackageRun struct {
	Server, Job    string
	Image, ImageID string
	Args, Env      []string
	Folders        []site.Mount
	WorkingDir     string
	// Hosts are the only names that the container knows, with the addresses
	// that the caller has checked and opened. Without them it has no network.
	Hosts map[string][]netip.Addr
	Limit time.Duration
	Mask  []string
}

type PackageResult struct {
	Code int
	// Raw and Answer can hold a secret. They are only for reading, never for a
	// person: Answer is what the program wrote to its standard output, and Raw
	// the end of everything.
	Raw    string
	Answer []byte
	// Output is Raw with every secret masked.
	Output                string
	Cut                   bool
	TimedOut, OutOfMemory bool
}

func packageOptions(run PackageRun, bridge string) client.ContainerCreateOptions {
	limit := int64(128)
	opts := client.ContainerCreateOptions{
		Name: "keelstead-packages-" + run.Job, Platform: &target,
		Config: &container.Config{
			Image: run.Image, User: "65532:65532", Env: run.Env, WorkingDir: run.WorkingDir,
			Labels: map[string]string{"dev.keelstead.server": run.Server, packageLabel: run.Job},
			// The program ends by itself, also when no agent is left to end it.
			Entrypoint:   []string{"/usr/bin/timeout", "-s", "KILL", strconv.Itoa(int(run.Limit/time.Second) + 15)},
			Cmd:          run.Args,
			AttachStdout: true, AttachStderr: true,
			Healthcheck: &container.HealthConfig{Test: []string{"NONE"}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(bridge),
			CapDrop:     []string{"ALL"}, SecurityOpt: []string{"no-new-privileges=true"},
			ReadonlyRootfs: true, Tmpfs: temporary(), Init: new(true),
			Resources: container.Resources{Memory: PackageMemory << 20, MemorySwap: PackageMemory << 20, NanoCPUs: 1_000_000_000, PidsLimit: &limit},
			// Its output goes to the agent and to no file.
			LogConfig:     container.LogConfig{Type: "none"},
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyDisabled},
		},
	}
	for _, f := range run.Folders {
		opts.HostConfig.Mounts = append(opts.HostConfig.Mounts, mount.Mount{Type: mount.TypeBind, Source: f.Source, Target: f.Target, ReadOnly: !f.Writable})
	}
	if bridge != "none" {
		// Docker's own resolver answers in every network, and asks this address
		// for other names. It is the container itself, where nobody answers.
		opts.HostConfig.DNS = []netip.Addr{loopback}
		for name, all := range run.Hosts {
			for _, a := range all {
				opts.HostConfig.ExtraHosts = append(opts.HostConfig.ExtraHosts, name+":"+a.String())
			}
		}
		slices.Sort(opts.HostConfig.ExtraHosts)
	}
	return opts
}

// verifyPackages compares the container with what was asked, before it starts.
func verifyPackages(run PackageRun, want client.ContainerCreateOptions, c container.InspectResponse) error {
	bad := errors.New("the container for packages is not as it was asked for")
	if c.ID == "" || c.Config == nil || c.HostConfig == nil || c.Image != run.ImageID || c.Config.User != want.Config.User || !slices.Equal(c.Config.Cmd, want.Config.Cmd) || !slices.Equal(c.Config.Entrypoint, want.Config.Entrypoint) {
		return bad
	}
	h, w := c.HostConfig, want.HostConfig
	if h.NetworkMode != w.NetworkMode || !slices.Equal(h.DNS, w.DNS) || !slices.Equal(h.ExtraHosts, w.ExtraHosts) || !reflect.DeepEqual(h.Mounts, w.Mounts) || len(h.Binds) != 0 || len(h.VolumesFrom) != 0 || len(h.Devices) != 0 ||
		h.Privileged || len(h.CapAdd) != 0 || !slices.Equal(h.CapDrop, w.CapDrop) || !slices.Equal(h.SecurityOpt, w.SecurityOpt) || !h.ReadonlyRootfs || h.LogConfig.Type != "none" || h.Memory != w.Memory || h.MemorySwap != w.MemorySwap || len(h.PortBindings) != 0 || len(c.Mounts) != len(w.Mounts) {
		return bad
	}
	return nil
}

// RunPackages runs Composer and waits for its end. Container and network are
// gone when it returns, whatever happened. The caller has the lock for the one
// run on this server, and removed what an earlier one left.
func (d *Docker) RunPackages(ctx context.Context, run PackageRun) (result PackageResult, err error) {
	if run.Server == "" || uuid.Validate(run.Job) != nil || len(run.Args) == 0 || run.Limit < time.Second {
		return result, errors.New("invalid installation of packages")
	}
	info, err := os.ReadFile(meminfo)
	if err != nil {
		return result, err
	}
	_, available := memoryMiB(string(info))
	if err = availableForStart(available, PackageMemory, 0); err != nil {
		return result, err
	}
	defer func() {
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		err = errors.Join(err, d.SweepPackages(done, run.Server))
	}()
	bridge := "none"
	if len(run.Hosts) > 0 {
		if bridge, err = d.packageNetwork(ctx, run); err != nil {
			return result, err
		}
	}
	opts := packageOptions(run, bridge)
	made, err := d.api.ContainerCreate(ctx, opts)
	if err != nil || made.ID == "" || len(made.Warnings) != 0 {
		return result, containerError(err, "cannot create the container for packages")
	}
	r, err := d.api.ContainerInspect(ctx, made.ID, client.ContainerInspectOptions{})
	if err != nil {
		return result, errors.New("cannot inspect the container for packages")
	}
	if err = verifyPackages(run, opts, r.Container); err != nil {
		return result, err
	}
	stream, err := d.api.ContainerAttach(ctx, made.ID, client.ContainerAttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return result, errors.New("cannot read the output of the installation")
	}
	defer stream.Close()
	var raw, masked tail
	var answer head
	read := make(chan error, 1)
	go func() { read <- packageOutput(stream.Reader, &answer, &raw, &masked, maskLines(run.Mask)) }()

	ctx, cancel := context.WithTimeout(ctx, run.Limit)
	defer cancel()
	if _, err = d.api.ContainerStart(ctx, made.ID, client.ContainerStartOptions{}); err != nil {
		return result, containerError(err, "cannot start the installation of packages")
	}
	c, err := d.packagesEnd(ctx, made.ID)
	if err != nil {
		return result, err
	}
	select {
	case <-read:
	case <-time.After(10 * time.Second):
		return result, errors.New("the output of the installation does not end")
	}
	result.Raw, result.Cut = raw.last()
	result.Output, _ = masked.last()
	result.Answer = answer.buf
	result.Code, result.OutOfMemory = c.State.ExitCode, c.State.OOMKilled
	result.TimedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	if errors.Is(ctx.Err(), context.Canceled) {
		return result, ctx.Err()
	}
	return result, nil
}

// packagesEnd waits for the end of the container, and ends it with the context.
func (d *Docker) packagesEnd(ctx context.Context, id string) (container.InspectResponse, error) {
	for failed := 0; ; {
		if ctx.Err() != nil {
			kill, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_, _ = d.api.ContainerKill(kill, id, client.ContainerKillOptions{Signal: "SIGKILL"})
			cancel()
		}
		look, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		r, err := d.api.ContainerInspect(look, id, client.ContainerInspectOptions{})
		cancel()
		if err == nil && r.Container.State != nil && !r.Container.State.Running && !r.Container.State.Paused {
			return r.Container, nil
		}
		if err != nil || ctx.Err() != nil {
			// Docker may be restarting.
			if failed++; failed > 60 {
				return r.Container, errors.New("the container for packages does not end")
			}
			time.Sleep(500 * time.Millisecond)
			continue
		}
		w := d.api.ContainerWait(ctx, id, client.ContainerWaitOptions{})
		select {
		case <-w.Result:
		case <-w.Error:
			pause(ctx, 500*time.Millisecond)
		}
	}
}

// head keeps the start of what is written to it.
type head struct{ buf []byte }

func (h *head) Write(p []byte) (int, error) {
	h.buf = append(h.buf, p[:min(len(p), max(0, 1<<20-len(h.buf)))]...)
	return len(p), nil
}

func packageOutput(src io.Reader, answer, raw, masked io.Writer, mask []string) error {
	lines := func(first bool) *logLines {
		return &logLines{each: func(line []byte, overflow bool) error {
			if first {
				_, _ = answer.Write(append(slices.Clone(line), '\n'))
			}
			_, _ = raw.Write(append(slices.Clone(line), '\n'))
			_, err := io.WriteString(masked, redact(line, overflow, mask)+"\n")
			return err
		}}
	}
	return demux(src, lines(true), lines(false))
}

func (d *Docker) packageNetwork(ctx context.Context, run PackageRun) (string, error) {
	used, err := d.usedSubnets(ctx)
	if err != nil {
		return "", err
	}
	subnet, err := chooseSubnet(used)
	if err != nil {
		return "", err
	}
	made, err := d.api.NetworkCreate(ctx, packageNet, client.NetworkCreateOptions{
		Driver: "bridge", EnableIPv6: new(false),
		Labels:  map[string]string{"dev.keelstead.server": run.Server, packageLabel: run.Job},
		Options: map[string]string{"com.docker.network.bridge.name": PackageBridge},
		IPAM:    &network.IPAM{Driver: "default", Config: []network.IPAMConfig{{Subnet: subnet}}},
	})
	if err != nil || made.ID == "" {
		return "", containerError(err, "cannot create the network for packages")
	}
	r, err := d.api.NetworkInspect(ctx, made.ID, client.NetworkInspectOptions{})
	// Under another name the rules of the server would not see it.
	if err != nil || r.Network.Options["com.docker.network.bridge.name"] != PackageBridge || r.Network.EnableIPv6 {
		return "", errors.New("the network for packages is not as it was asked for")
	}
	return made.ID, nil
}

// SweepPackages ends and removes every container and network of Composer on
// this server. The caller has the lock, so nobody waits for them.
func (d *Docker) SweepPackages(ctx context.Context, server string) error {
	filters := make(client.Filters).Add("label", "dev.keelstead.server="+server).Add("label", packageLabel)
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return errors.New("cannot list the containers for packages")
	}
	mine := func(l map[string]string) bool {
		return server != "" && l["dev.keelstead.server"] == server && l[packageLabel] != ""
	}
	for _, c := range list.Items {
		if c.ID == "" || !mine(c.Labels) {
			continue
		}
		if _, e := d.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true}); e != nil && !errdefs.IsNotFound(e) && !strings.Contains(e.Error(), "already in progress") {
			err = errors.Join(err, errors.New("cannot remove the container for packages; run keelstead site reconcile"))
		}
	}
	nets, e := d.api.NetworkList(ctx, client.NetworkListOptions{Filters: filters})
	if e != nil {
		return errors.Join(err, errors.New("cannot list the networks for packages"))
	}
	for _, n := range nets.Items {
		if n.ID == "" || !mine(n.Labels) {
			continue
		}
		if _, e := d.api.NetworkRemove(ctx, n.ID, client.NetworkRemoveOptions{}); e != nil && !errdefs.IsNotFound(e) {
			err = errors.Join(err, errors.New("cannot remove the network for packages; run keelstead site reconcile"))
		}
	}
	return err
}
