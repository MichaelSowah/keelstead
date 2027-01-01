// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package engine owns the local Docker Engine adapter. The CLI never reads a
// Docker context, registry credentials or daemon address from the environment.
package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/keelstead/keelstead/internal/site"
)

type Docker struct {
	api    *client.Client
	logins Logins
}

func Local() (*Docker, error) { return Open("unix:///var/run/docker.sock") }

// Open uses the Docker service at another address, for tests.
func Open(address string) (*Docker, error) {
	api, err := client.New(client.WithHost(address))
	if err != nil {
		return nil, err
	}
	return &Docker{api: api}, nil
}

func (d *Docker) Close() error { return d.api.Close() }

// ImageBytes is the disk space Docker reports for all its images.
func (d *Docker) ImageBytes(ctx context.Context) (int64, error) {
	r, err := d.api.DiskUsage(ctx, client.DiskUsageOptions{Images: true})
	if err != nil {
		return 0, err
	}
	return r.Images.TotalSize, nil
}

// ImageSizes has the size of each image by its ID. Images can share layers, so the
// sum can be more than ImageBytes.
func (d *Docker) ImageSizes(ctx context.Context) (map[string]int64, error) {
	r, err := d.api.ImageList(ctx, client.ImageListOptions{All: true})
	if err != nil {
		return nil, err
	}
	sizes := make(map[string]int64, len(r.Items))
	for _, image := range r.Items {
		sizes[image.ID] = image.Size
	}
	return sizes, nil
}

var target = ocispec.Platform{OS: "linux", Architecture: runtime.GOARCH}
var loopback = netip.MustParseAddr("127.0.0.1")

var ErrImagePull = errors.New("Docker image pull failed")
var imageID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (d *Docker) Pull(ctx context.Context, image string) (string, error) {
	if err := site.Image(image); err != nil {
		return "", err
	}
	repository, _, _ := strings.Cut(image, "@")
	login, header, err := d.login(ctx, repository)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrImagePull, err)
	}
	response, err := d.api.ImagePull(ctx, image, client.ImagePullOptions{Platforms: []ocispec.Platform{target}, RegistryAuth: header})
	if err != nil {
		return "", d.pullFailure(ctx, image, header, login, ErrImagePull)
	}
	defer response.Close()
	if err = response.Wait(ctx); err != nil {
		return "", d.pullFailure(ctx, image, header, login, fmt.Errorf("Docker image transfer failed: %w", ErrImagePull))
	}
	d.used(ctx, login, false)
	// Docker 29.10.2 can resolve a platform-filtered inspection to a
	// sibling in the same repository. Select the platform on pull only.
	return d.verifiedID(ctx, image)
}

// pullFailure asks once more without downloading, because Docker does not say
// in every case that the registry refused.
func (d *Docker) pullFailure(ctx context.Context, image, header string, l Login, failure error) error {
	check, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := d.api.DistributionInspect(check, image, client.DistributionInspectOptions{EncodedRegistryAuth: header})
	if !refused(err) {
		return failure
	}
	d.used(ctx, l, true)
	return fmt.Errorf("%w: %w", failure, l.denial())
}

// LocalImage succeeds only if the image is already on this server, passes
// the checks of a fresh pull and still has the recorded ID.
func (d *Docker) LocalImage(ctx context.Context, image, recorded string) error {
	if err := site.Image(image); err != nil {
		return err
	}
	id, err := d.verifiedID(ctx, image)
	if err == nil && id != recorded {
		err = errors.New("the image on this server is not the recorded one")
	}
	return err
}

// HasImage reports an image that is on this server and passes the checks of a
// fresh pull.
func (d *Docker) HasImage(ctx context.Context, image string) (bool, error) {
	if err := site.Image(image); err != nil {
		return false, err
	}
	if _, err := d.api.ImageInspect(ctx, image); err != nil {
		if errdefs.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	_, err := d.verifiedID(ctx, image)
	return err == nil, err
}

func (d *Docker) verifiedID(ctx context.Context, image string) (string, error) {
	result, err := d.inspectPulled(ctx, image, image)
	if err != nil {
		return "", err
	}
	// The classic store identifies an image by its config digest. When
	// the ID differs, verify the reverse mapping before recording it.
	_, digest, _ := strings.Cut(image, "@")
	if result.ID != digest {
		byID, err := d.inspectPulled(ctx, image, result.ID)
		if err != nil {
			return "", err
		}
		if byID.ID != result.ID {
			return "", fmt.Errorf("%w: inconsistent local image ID", ErrImagePull)
		}
	}
	return result.ID, nil
}

func (d *Docker) inspectPulled(ctx context.Context, image, ref string) (client.ImageInspectResult, error) {
	result, err := d.api.ImageInspect(ctx, ref)
	if err != nil {
		return result, fmt.Errorf("%w: cannot inspect pulled image", ErrImagePull)
	}
	if err = verifyImage(image, result, keptIn(ctx)); err != nil {
		return result, fmt.Errorf("%w: %w", ErrImagePull, err)
	}
	return result, nil
}

func verifyImage(image string, result client.ImageInspectResult, kept *keeps) error {
	if result.Os != target.OS || result.Architecture != target.Architecture {
		return errors.New("image platform does not match this host")
	}
	if !imageID.MatchString(result.ID) || result.Config == nil || kept == nil && len(result.Config.Volumes) > 0 {
		return errors.New("missing image metadata or unsupported image volumes")
	}
	if kept != nil {
		if err := site.TakesVolumes(slices.Collect(maps.Keys(result.Config.Volumes)), kept.folders, kept.uploads); err != nil {
			return err
		}
	}
	_, digest, _ := strings.Cut(image, "@")
	if result.Descriptor != nil && result.Descriptor.Digest.String() != digest {
		return errors.New("image descriptor does not match requested digest")
	}
	// Docker Hub can omit the registry and library namespace on inspection.
	for _, value := range result.RepoDigests {
		named, err := reference.ParseNormalizedNamed(value)
		if err == nil && named.String() == image {
			return nil
		}
	}
	return errors.New("pulled repository digest does not match the requested image")
}

func labels(s site.Site) map[string]string {
	l := map[string]string{"dev.keelstead.server": s.ServerID, "dev.keelstead.site": s.ID, "dev.keelstead.candidate": s.Candidate.ID}
	if s.Isolated() {
		l["dev.keelstead.environment"] = "staging"
	}
	return l
}

func owned(s site.Site, actual map[string]string) bool {
	for k, v := range labels(s) {
		if v == "" || actual[k] != v {
			return false
		}
	}
	return true
}

func name(s site.Site) string { return "keelstead-" + s.Candidate.ID }

// backend is the port of the version in Candidate, not of the site. A version
// that waits, or that a rollback returns to, can listen on another one.
func backend(s site.Site) network.Port {
	return network.MustParsePort(fmt.Sprintf("%d/tcp", s.As(s.Candidate).Port))
}

// temporary is the small folder in memory that every container has.
func temporary() map[string]string {
	return map[string]string{"/tmp": "rw,nosuid,nodev,noexec,size=32m,mode=1777"}
}

func createOptions(s site.Site, networkID, hostPort string) client.ContainerCreateOptions {
	port := backend(s)
	limit := int64(128)
	opts := client.ContainerCreateOptions{
		Name: name(s), Platform: &target,
		Config: &container.Config{
			Image: s.Candidate.Image, User: "65532:65532", Labels: labels(s),
			ExposedPorts: network.PortSet{port: {}},
			Healthcheck:  &container.HealthConfig{Test: []string{"NONE"}},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:  container.NetworkMode(networkID),
			PortBindings: network.PortMap{port: {{HostIP: loopback, HostPort: hostPort}}},
			CapDrop:      []string{"ALL"}, SecurityOpt: []string{"no-new-privileges=true"},
			ReadonlyRootfs: true, Tmpfs: temporary(),
			Resources:     container.Resources{Memory: s.MemoryLimit() << 20, MemorySwap: s.MemoryLimit() << 20, NanoCPUs: 500_000_000, PidsLimit: &limit},
			LogConfig:     container.LogConfig{Type: "local", Config: map[string]string{"max-size": "5m", "max-file": "2"}},
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped},
		},
	}
	// Never let Docker forward a stage lookup to the host resolver.
	if s.Isolated() && networkID != "none" {
		opts.HostConfig.DNS = []netip.Addr{loopback}
	}
	return opts
}

func (d *Docker) Create(ctx context.Context, s site.Site, env site.Environment) (string, error) {
	s = s.As(s.Candidate)
	if err := s.Spec.Validate(); err != nil {
		return "", err
	}
	if err := s.Allows(s.Candidate.Image); err != nil {
		return "", err
	}
	if err := d.checkMemory(ctx, s); err != nil {
		return "", err
	}
	dir, err := d.folderPath(ctx, s)
	if err != nil {
		return "", err
	}
	options, err := d.bridgeOptions(ctx, s)
	if err != nil {
		return "", err
	}
	// Keep an explicit port in Docker's persistent HostConfig so a restart
	// still agrees with Caddy. If another process claims it after Close,
	// Docker start fails and only the new candidate is cleaned up.
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return "", errors.New("cannot allocate loopback port")
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err = listener.Close(); err != nil {
		return "", err
	}
	// Loopback proxy origins are never container endpoints, even if the
	// kernel's ephemeral range changes after an origin was approved.
	if !containerPortAllowed(port) {
		return "", errors.New("allocated port reserved for loopback origins")
	}
	bridge, err := d.api.NetworkCreate(ctx, name(s), options)
	if err != nil || bridge.ID == "" {
		return "", containerError(err, "cannot create candidate bridge")
	}
	opts := createOptions(s, bridge.ID, strconv.Itoa(port))
	applyEnvironment(&opts, env)
	if err = applyFolder(s, &opts, dir); err != nil {
		return "", err
	}
	if err = applyContents(s, &opts); err != nil {
		return "", err
	}
	if err = d.applyHome(ctx, s, &opts); err != nil {
		return "", err
	}
	res, err := d.api.ContainerCreate(ctx, opts)
	if err != nil || res.ID == "" {
		return "", containerError(err, "cannot create candidate container")
	}
	if len(res.Warnings) != 0 {
		return res.ID, errors.New("Docker reported warnings for candidate settings")
	}
	if dir != "" || s.Candidate.Listed() {
		r, err := d.api.ContainerInspect(ctx, res.ID, client.ContainerInspectOptions{})
		if err != nil {
			return res.ID, errors.New("cannot inspect candidate before start")
		}
		if err = errors.Join(verifyFolder(s, r.Container, dir), verifyContents(s, r.Container)); err != nil {
			return res.ID, err
		}
	}
	return res.ID, nil
}

// Docker clears live endpoint IDs when a container stops. Its configured
// network mode still holds the bridge ID across stop and start.
func (d *Docker) verifyStageNetwork(ctx context.Context, s site.Site, c container.InspectResponse) error {
	if c.ID != s.Candidate.ContainerID || c.Config == nil || !owned(s, c.Config.Labels) || c.HostConfig == nil || len(c.HostConfig.DNS) != 1 || c.HostConfig.DNS[0] != loopback || c.NetworkSettings == nil || len(c.NetworkSettings.Networks) != 1 {
		return errors.New("unexpected staging network or resolver")
	}
	if err := s.VerifyIntegrations(c.Config.Env); err != nil {
		return err
	}
	id := string(c.HostConfig.NetworkMode)
	want, err := bridgeName(s)
	if err != nil || id == "" {
		return errors.New("missing staging bridge")
	}
	n, err := d.api.NetworkInspect(ctx, id, client.NetworkInspectOptions{})
	if err != nil || n.Network.ID != id || n.Network.Driver != "bridge" || !owned(s, n.Network.Labels) || n.Network.Options["com.docker.network.bridge.name"] != want {
		return errors.New("unexpected staging bridge")
	}
	for _, ep := range c.NetworkSettings.Networks {
		if ep == nil || ep.NetworkID != id && (ep.NetworkID != "" || c.State == nil || c.State.Running) {
			return errors.New("unexpected staging endpoint")
		}
	}
	return nil
}

func (d *Docker) Start(ctx context.Context, s site.Site) error {
	if s.Isolated() {
		r, err := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
		if err != nil {
			return errors.New("cannot inspect stage before start")
		}
		if err = d.verifyStageNetwork(ctx, s, r.Container); err != nil {
			return err
		}
	}
	if err := d.checkContents(ctx, s, s.Candidate.ContainerID); err != nil {
		return err
	}
	if err := checkAvailable(s.As(s.Candidate)); err != nil {
		return err
	}

	_, err := d.api.ContainerStart(ctx, s.Candidate.ContainerID, client.ContainerStartOptions{})
	if err != nil {
		return containerError(err, "cannot start candidate")
	}
	return nil
}

func (d *Docker) Binding(ctx context.Context, s site.Site) (uint16, error) {
	res, err := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
	if err != nil {
		return 0, errors.New("cannot inspect candidate")
	}
	if s.Isolated() {
		if err = d.verifyStageNetwork(ctx, s, res.Container); err != nil {
			return 0, err
		}
	}
	dir, err := d.folderPath(ctx, s)
	if err != nil {
		return 0, err
	}
	if err = verifyFolder(s, res.Container, dir); err != nil {
		return 0, err
	}
	// A stopped recovery site needs its saved port for a future explicit
	// start. No process has run yet and there is no live binding to probe.
	if s.Recovery && s.Stopped && s.Candidate.Port == 0 {
		return createdBinding(s, res.Container)
	}
	return binding(s, res.Container)
}

func createdBinding(s site.Site, c container.InspectResponse) (uint16, error) {
	if c.State == nil || c.State.Status != "created" || c.HostConfig == nil {
		return 0, errors.New("expected an unstarted recovery container")
	}
	b := c.HostConfig.PortBindings[backend(s)]
	if len(b) != 1 {
		return 0, errors.New("missing recovery port")
	}
	port, err := strconv.ParseUint(b[0].HostPort, 10, 16)
	if err != nil || port == 0 {
		return 0, errors.New("invalid recovery port")
	}
	s.Candidate.Port = uint16(port)
	state, err := runtimeState(s, c)
	if err != nil || state.State != "stopped" {
		return 0, errors.New("unexpected recovery container identity or port")
	}
	return s.Candidate.Port, nil
}

func binding(s site.Site, c container.InspectResponse) (uint16, error) {
	if c.Config == nil || c.ID != s.Candidate.ContainerID || !owned(s, c.Config.Labels) {
		return 0, errors.New("candidate identity mismatch")
	}
	if c.Config.Image != s.Candidate.Image || c.Image == "" || c.Image != s.Candidate.ImageID {
		return 0, fmt.Errorf("%w: candidate image identity mismatch", ErrImagePull)
	}
	if c.State == nil || !c.State.Running || c.State.Restarting || c.NetworkSettings == nil {
		return 0, errors.New("candidate identity or running state mismatch")
	}
	if err := verifyContents(s, c); err != nil {
		return 0, err
	}
	port := backend(s)
	var found uint16
	for exposed, bindings := range c.NetworkSettings.Ports {
		for _, b := range bindings {
			n, err := strconv.ParseUint(b.HostPort, 10, 16)
			if err != nil || n == 0 || found != 0 || b.HostIP != loopback || exposed != port {
				return 0, errors.New("unexpected candidate port binding")
			}
			found = uint16(n)
		}
	}
	if found == 0 {
		return 0, errors.New("missing loopback binding")
	}
	if c.HostConfig == nil {
		return 0, errors.New("missing persistent port configuration")
	}
	saved := c.HostConfig.PortBindings[port]
	if len(saved) != 1 || saved[0].HostIP != loopback || saved[0].HostPort != strconv.Itoa(int(found)) {
		return 0, errors.New("persistent backend binding differs; recreate the private candidate")
	}
	return found, nil
}

// Remove tolerates a crash between resource creation and recording the ID.
// Resolve by the generated name, verify ownership and remove by immutable ID.
func (d *Docker) Remove(ctx context.Context, s site.Site) error {
	key := name(s)
	lookup := s.Candidate.ContainerID
	if lookup == "" {
		lookup = key
	}
	res, err := d.api.ContainerInspect(ctx, lookup, client.ContainerInspectOptions{})
	if err == nil {
		c := res.Container
		if c.Config == nil || c.ID == "" || strings.TrimPrefix(c.Name, "/") != key || !owned(s, c.Config.Labels) ||
			(s.Candidate.ContainerID != "" && c.ID != s.Candidate.ContainerID) {
			return errors.New("candidate ownership mismatch")
		}
		if s.Candidate.Step == "draining" && c.State != nil && c.State.Running {
			timeout := s.Candidate.Grace()
			if _, err = d.api.ContainerStop(ctx, c.ID, client.ContainerStopOptions{Timeout: &timeout}); err != nil && !errdefs.IsNotFound(err) {
				return errors.New("old container did not stop cleanly")
			}
		}
		_, err = d.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: s.Candidate.Step != "draining" && s.Candidate.Step != "command", RemoveVolumes: s.Candidate.Listed()})
	}
	if err != nil && !errdefs.IsNotFound(err) {
		return errors.New("cannot remove candidate container")
	}
	if s.Candidate.Step == "command" {
		return nil
	}
	n, err := d.api.NetworkInspect(ctx, key, client.NetworkInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	if err != nil || n.Network.Name != key || n.Network.ID == "" || !owned(s, n.Network.Labels) {
		return errors.New("cannot verify candidate network")
	}
	_, err = d.api.NetworkRemove(ctx, n.Network.ID, client.NetworkRemoveOptions{})
	if err != nil && !errdefs.IsNotFound(err) {
		return errors.New("cannot remove candidate network")
	}
	return nil
}

func applyEnvironment(opts *client.ContainerCreateOptions, env site.Environment) {
	opts.Config.Env = env.Values
	for folder, wanted := range map[string]bool{site.Socket: env.Postgres, site.MySQLSocket: env.MySQL} {
		if wanted {
			opts.HostConfig.Mounts = append(opts.HostConfig.Mounts, mount.Mount{Type: mount.TypeBind, Source: folder, Target: folder, ReadOnly: true})
		}
	}
	if env.UploadDir != "" {
		opts.HostConfig.Mounts = append(opts.HostConfig.Mounts, mount.Mount{Type: mount.TypeBind, Source: env.UploadDir, Target: "/uploads"})
	}
}

func containerPortAllowed(port int) bool { return port < 10000 || port > 19999 }
