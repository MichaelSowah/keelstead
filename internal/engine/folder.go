// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"context"
	_ "embed"
	"errors"
	"io"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	folderCheck  = "folder-check"
	phpServerRun = "/etc/frankenphp/Caddyfile"
)

// The active lines of the configuration in the official FrankenPHP images.
//
//go:embed frankenphp.txt
var phpServer string

// The same with one more rule, in Keelstead's own images only.
//
//go:embed keelstead-php.txt
var ownPHPServer string

var errFolderCheck = errors.New("cannot check the release folder")
var (
	phpVariable = regexp.MustCompile(`\{\$([^:}]*)`)
	phpAddress  = regexp.MustCompile(`^(https?://)?[A-Za-z0-9.*-]*:[0-9]{1,5}$`)
	phpThreads  = regexp.MustCompile(`^(num_threads|max_threads|max_wait_time) [a-z0-9]+$`)
)

type imageFolder struct {
	base string // The image's own working directory.
	args []string
	env  []string
	// volumes are the folders that the image declares for data.
	volumes []string
}

func (d *Docker) imageFolder(ctx context.Context, s site.Site) (f imageFolder, err error) {
	r, err := d.api.ImageInspect(ctx, s.Candidate.ImageID)
	if err != nil || r.ID == "" || r.ID != s.Candidate.ImageID || r.Config == nil {
		return f, errFolderCheck
	}
	f.volumes = slices.Sorted(maps.Keys(r.Config.Volumes))
	if s.Candidate.Folder == "" && s.Candidate.Listed() {
		return f, nil // Nobody asks for the working directory.
	}
	f.base = path.Clean(r.Config.WorkingDir)
	if !path.IsAbs(r.Config.WorkingDir) || f.base == "/" {
		return f, site.FolderUnsupported
	}
	f.args = append(append(f.args, r.Config.Entrypoint...), r.Config.Cmd...)
	f.env = r.Config.Env
	return f, nil
}

// WorkingDir is the folder an active release's image starts in. It is only
// shown to the operator, so one that cannot be used or displayed is empty.
func (d *Docker) WorkingDir(ctx context.Context, s site.Site) string {
	s.Candidate = s.Active
	f, err := d.imageFolder(ctx, s)
	if err != nil || !site.PlainPath(f.base) {
		return ""
	}
	return f.base
}

// folderPath returns the absolute path of a folder which was already
// checked for this immutable image. No folder returns an empty path.
func (d *Docker) folderPath(ctx context.Context, s site.Site) (string, error) {
	if s.Candidate.Folder == "" {
		return "", nil
	}
	if err := site.ValidFolder(s.Candidate.Folder); err != nil {
		return "", err
	}
	if s.Candidate.FromFiles() {
		return path.Join(site.ProjectFolder, s.Candidate.Folder), nil
	}
	f, err := d.imageFolder(ctx, s)
	return path.Join(f.base, s.Candidate.Folder), err
}

// CheckFolder verifies the chosen folder inside the pulled image. Docker
// creates a missing working directory and follows links, so inspect a
// container which has no folder set. It has no network or mounts and never
// starts. Its fixed name keeps at most one per site after a crash.
//
// For a version from files it checks the image alone. The folder is in the
// saved files, where the caller looks for it.
func (d *Docker) CheckFolder(ctx context.Context, s site.Site) (result string, err error) {
	// A type with a start command has no root folder to choose. The command says
	// what is served.
	starts := s.OwnStart() && s.Candidate.FromFiles() || s.Candidate.Listed()
	if !starts || s.Candidate.Folder != "" {
		if err = site.ValidFolder(s.Candidate.Folder); err != nil {
			return "", err
		}
	}
	image, err := d.imageFolder(ctx, s)
	if err != nil {
		return "", err
	}
	if s.Type == "php" && !image.standardPHP() {
		return "", site.FolderUnsupported
	}
	if s.Candidate.FromFiles() && (!own(s.Type, s.Candidate.Image) || image.base != site.ProjectFolder) {
		return "", site.FolderUnsupported
	}
	name := "keelstead-check-" + s.ID
	owner := map[string]string{"dev.keelstead.server": s.ServerID, "dev.keelstead.site": s.ID, "dev.keelstead.role": folderCheck}
	if err = d.removeFolderCheck(ctx, name, owner); err != nil {
		return "", err
	}
	// Docker makes a volume at once for each folder that the image declares,
	// unless something else is mounted there.
	var covered []mount.Mount
	for _, name := range image.volumes {
		covered = append(covered, mount.Mount{Type: mount.TypeTmpfs, Target: name})
	}
	// An image without a command cannot be created. This one never runs.
	r, err := d.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name, Platform: &target,
		Config: &container.Config{Image: s.Candidate.Image, User: "65532:65532", Labels: owner, Entrypoint: []string{"/never-started"},
			Healthcheck: &container.HealthConfig{Test: []string{"NONE"}}},
		HostConfig: &container.HostConfig{NetworkMode: "none", ReadonlyRootfs: true, CapDrop: []string{"ALL"}, Mounts: covered,
			SecurityOpt: []string{"no-new-privileges=true"}, Resources: container.Resources{Memory: 16 << 20, MemorySwap: 16 << 20}},
	})
	defer func() {
		// Clean up after cancellation, a timeout or a lost reply too.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if e := d.removeFolderCheck(ctx, name, owner); e != nil {
			result, err = "", errors.Join(err, e)
		}
	}()
	if err != nil || r.ID == "" {
		return "", errFolderCheck
	}
	inspected, err := d.api.ContainerInspect(ctx, r.ID, client.ContainerInspectOptions{})
	c := inspected.Container
	if err != nil || c.HostConfig == nil || c.Image != s.Candidate.ImageID {
		return "", errFolderCheck
	}
	if s.Candidate.Listed() {
		if err = d.keptPlaces(ctx, c, s.Candidate); err != nil || s.Candidate.Folder == "" {
			return "", err
		}
	}
	if err = d.imageDirectory(ctx, c, "/", image.base, 1); err != nil {
		if errors.Is(err, site.FolderMissing) || errors.Is(err, site.FolderLink) {
			err = site.FolderUnsupported
		}
		return "", err
	}
	if s.Type == "php" {
		if err = d.checkPHPServer(ctx, c, ownPHP(s.Candidate.Image)); err != nil {
			return "", err
		}
	}
	if s.Candidate.FromFiles() {
		return path.Join(image.base, s.Candidate.Folder), nil
	}
	if err = d.imageDirectory(ctx, c, image.base, s.Candidate.Folder, 5); err != nil {
		return "", err
	}
	return path.Join(image.base, s.Candidate.Folder), nil
}

// imageDirectory walks real directories only. Unlike imageFile it never
// follows a link. Every parent needs search permission for the application.
func (d *Docker) imageDirectory(ctx context.Context, c container.InspectResponse, dir, relative string, perm os.FileMode) error {
	parts := strings.Split(strings.Trim(relative, "/"), "/")
	for i, part := range parts {
		dir = path.Join(dir, part)
		if imageMount(c, dir) {
			return site.FolderMissing
		}
		st, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: dir})
		if errdefs.IsNotFound(err) && ctx.Err() == nil {
			return site.FolderMissing
		}
		if err != nil {
			return errFolderCheck
		}
		mode := st.Stat.Mode
		if mode&os.ModeSymlink != 0 || st.Stat.LinkTarget != "" {
			return site.FolderLink
		}
		if !mode.IsDir() {
			return site.FolderMissing
		}
		need := os.FileMode(1)
		if i == len(parts)-1 {
			need = perm
		}
		for _, bit := range []os.FileMode{1, 4} {
			if need&bit != 0 && !d.imagePermission(ctx, c.ID, dir, mode, bit) {
				return errors.Join(site.FolderUnreadable, ctx.Err())
			}
		}
	}
	return nil
}

// standardPHP accepts only the standard server command, and image variables
// which cannot add another website or document root. A working directory with
// a space would turn the root directive into a rule for some paths only.
func (f imageFolder) standardPHP() bool {
	args := f.args
	wrapped := len(args) > 0 && args[0] == "docker-php-entrypoint"
	if wrapped {
		args = args[1:]
	}
	if len(args) > 1 && slices.Contains([]string{"frankenphp", "/usr/local/bin/frankenphp"}, args[0]) && args[1] == "run" {
		args = args[2:]
	} else if !wrapped {
		return false
	}
	standard := []string{"--config", phpServerRun, "--adapter", "caddyfile"}
	return site.PlainPath(f.base) && (slices.Equal(args, standard) || slices.Equal(args, standard[:2])) &&
		!slices.ContainsFunc(f.env, func(v string) bool { return !standardPHPVariable(v) })
}

func standardPHPVariable(v string) bool {
	name, value, _ := strings.Cut(v, "=")
	switch {
	case name == site.FolderVariable: // The saved folder replaces it.
		return true
	case name == "SERVER_NAME":
		names := strings.FieldsFunc(value, func(r rune) bool { return r == ' ' || r == ',' })
		return len(names) > 0 && !slices.ContainsFunc(names, func(v string) bool { return !phpAddress.MatchString(v) })
	case name == "FRANKENPHP_CONFIG":
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); line != "" && !phpThreads.MatchString(line) {
				return false
			}
		}
		return true
	}
	return !site.ServerVariable(name) || value == ""
}

// checkPHPServer compares the configuration with the official one. Finding
// the variable is not enough: an unused snippet may name it while the active
// website serves the whole project.
func (d *Docker) checkPHPServer(ctx context.Context, c container.InspectResponse, own bool) error {
	const limit = 64 << 10
	dir := path.Dir(phpServerRun)
	for _, v := range []string{path.Dir(dir), dir, phpServerRun} {
		if imageMount(c, v) {
			return site.FolderUnsupported
		}
	}
	// The official images have no such directory. Its files are imported.
	_, err := d.api.ContainerStatPath(ctx, c.ID, client.ContainerStatPathOptions{Path: dir + "/Caddyfile.d"})
	if err == nil {
		return site.FolderUnsupported
	}
	if !errdefs.IsNotFound(err) || ctx.Err() != nil {
		return errFolderCheck
	}
	src, err := d.api.CopyFromContainer(ctx, c.ID, client.CopyFromContainerOptions{SourcePath: phpServerRun})
	if errdefs.IsNotFound(err) && ctx.Err() == nil {
		return site.FolderUnsupported
	}
	if err != nil {
		return errFolderCheck
	}
	defer src.Content.Close()
	tr := tar.NewReader(src.Content)
	h, err := tr.Next()
	if err != nil {
		return errFolderCheck
	}
	if h.Typeflag != tar.TypeReg || h.Size > limit {
		return site.FolderUnsupported
	}
	data, err := io.ReadAll(io.LimitReader(tr, limit))
	if err != nil {
		return errFolderCheck
	}
	if !standardPHPServer(string(data), own) {
		return site.FolderUnsupported
	}
	return nil
}

// standardPHPServer ignores comments and indentation. Caddy inserts variables
// before it recognizes comments, so an unknown one there is refused too.
func standardPHPServer(data string, own bool) bool {
	for _, v := range phpVariable.FindAllStringSubmatch(data, -1) {
		if !site.ServerVariable(v[1]) {
			return false
		}
	}
	var active strings.Builder
	for line := range strings.Lines(data) {
		if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
			active.WriteString(line + "\n")
		}
	}
	if own {
		return active.String() == ownPHPServer
	}
	return active.String() == phpServer
}

func (d *Docker) removeFolderCheck(ctx context.Context, id string, owner map[string]string) error {
	r, err := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	c := r.Container
	if err != nil || c.ID == "" || c.Config == nil || c.State == nil || c.State.Running {
		return errors.New("cannot verify the folder check container; run keelstead site reconcile")
	}
	for k, v := range owner {
		if v == "" || c.Config.Labels[k] != v {
			return errors.New("folder check container belongs to another owner; inspect it before retrying")
		}
	}
	if _, err = d.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{RemoveVolumes: true}); err != nil && !errdefs.IsNotFound(err) {
		return errors.New("cannot remove the folder check container; run keelstead site reconcile")
	}
	return nil
}

// SweepFolderChecks removes check containers left by a killed process. The
// caller holds the writer. Sites reserved by another operation are skipped.
func (d *Docker) SweepFolderChecks(ctx context.Context, server string, busy func(string) bool) error {
	owner := map[string]string{"dev.keelstead.server": server, "dev.keelstead.role": folderCheck}
	filters := make(client.Filters).Add("label", "dev.keelstead.server="+server).Add("label", "dev.keelstead.role="+folderCheck)
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return errors.New("cannot list folder check containers")
	}
	for _, c := range list.Items {
		if c.Labels["dev.keelstead.server"] != server || c.Labels["dev.keelstead.role"] != folderCheck || busy(c.Labels["dev.keelstead.site"]) {
			continue
		}
		err = errors.Join(err, d.removeFolderCheck(ctx, c.ID, owner))
	}
	return err
}

// applyFolder sets the folder of a web container after its environment.
func applyFolder(s site.Site, opts *client.ContainerCreateOptions, dir string) error {
	if dir == "" {
		return nil
	}
	if s.Type != "php" {
		opts.Config.WorkingDir = dir
		return nil
	}
	if slices.ContainsFunc(opts.Config.Env, func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		return site.ServerVariable(name)
	}) {
		return site.FolderSetting
	}
	opts.Config.Env = append(slices.Clone(opts.Config.Env), site.FolderVariable+"="+dir)
	return nil
}

// Workers, schedulers and one-off commands of a PHP site stay in the
// application directory.
func applyCommandFolder(s site.Site, opts *client.ContainerCreateOptions, dir string) {
	if s.CommandFolder(s.Candidate) != "" {
		opts.Config.WorkingDir = dir
	}
}

// workerOptions also returns the working directory it chose, if any.
func (d *Docker) workerOptions(ctx context.Context, s site.Site, p site.Process, env site.Environment, bridge string) (client.ContainerCreateOptions, string, error) {
	s.Candidate = s.Active
	opts := processOptions(s, p, env, bridge)
	dir, err := d.folderPath(ctx, s)
	if err != nil {
		return opts, "", err
	}
	applyCommandFolder(s, &opts, dir)
	if err = applyContents(s, &opts); err == nil {
		err = d.applyHome(ctx, s, &opts)
	}
	return opts, opts.Config.WorkingDir, err
}

// verifyCommandFolder checks a created command or worker before it starts.
func (d *Docker) verifyCommandFolder(ctx context.Context, id, dir string) error {
	if dir == "" {
		return nil
	}
	r, err := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil || r.Container.Config == nil || r.Container.Config.WorkingDir != dir {
		return errors.New("command container does not use the saved folder")
	}
	return nil
}

func verifyFolder(s site.Site, c container.InspectResponse, dir string) error {
	if dir == "" {
		return nil
	}
	mismatch := errors.New("container does not use the saved folder; recreate the private candidate")
	if c.Config == nil {
		return mismatch
	}
	if s.Type != "php" {
		if c.Config.WorkingDir != dir {
			return mismatch
		}
		return nil
	}
	found := 0
	for _, v := range c.Config.Env {
		if value, ok := strings.CutPrefix(v, site.FolderVariable+"="); ok {
			if value != dir {
				return mismatch
			}
			found++
		}
	}
	if found != 1 {
		return mismatch
	}
	return nil
}
