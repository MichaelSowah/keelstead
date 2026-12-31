// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// packageRequest asks for the packages of one project, from Composer or, with
// an image of Python, from PyPI.
type packageRequest struct {
	Site site.Site
	// Origin is as in FileSource.
	Origin string
	// Project is the unpacked project, in a private folder of root. Composer
	// gets a copy, never the folder itself.
	Project string
	// Image is the one that the site will use.
	Image engine.OwnImage
	// Groups are extras and groups of a Python project.
	Groups []string
	// Job is a new UUID.
	Job string
	// Hosts tells what the operator saved for a host as a secret of Composer. All
	// of GitHub is github.com. It is asked for hosts that the project needs, and
	// for one that a package host sends Composer to. It never returns the token
	// that fetches a repository from GitHub: packages of strangers run beside it.
	Hosts func(ctx context.Context, host string) (access packageAccess, ok bool, err error)
}

// packageAccess is an entry of the operator. Secret is empty for a host that is
// only allowed. It is overwritten when the packages are installed, so give a
// copy of its own.
type packageAccess struct {
	User   string
	Secret []byte
}

// packageReport is what the review names. Plugins and Scripts did not run.
type packageReport struct {
	Count            int
	Plugins, Scripts []string
	// Notices are composer.MalwareUnchecked, or nothing.
	Notices []string
	// List is the file with the packages of a Python project, and Unpinned says
	// that it leaves versions open.
	List     string
	Unpinned bool
}

// errCIPackages means that a check let files of CI through that need Composer.
var errCIPackages = errors.New("Composer never runs for files that CI sent")

// installPackages installs the packages of a project and adds their folder to the
// draft, and nothing else. It waits until no other Composer runs on this server
// and tells step where it is: wait, check, download, finish. Its refusals are a
// composer.Refusal together with its code as an agent.Refusal. Whatever
// happens, no container, network, open address or secret of it stays behind. A
// draft that got only a part of the packages is of no use any more.
func (m SiteManager) installPackages(ctx context.Context, d *tree.Draft, in packageRequest, step func(string)) (packageReport, error) {
	if in.Origin == "ci" {
		return packageReport{}, errCIPackages
	}
	if install := m.tools.packages.install; install != nil {
		return install(ctx, d, in, step)
	}
	if in.Image.Python != "" {
		return m.pythonPackages(ctx, d, in, step)
	}
	return m.composerPackages(ctx, d, in, step)
}

var environment = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "DEBIAN_FRONTEND=noninteractive"}

type repository struct{ name, keyURL, sha, uri, suite, component string }

// Pin the complete ASCII-armored keys. Review rotations before updating these
// hashes. The Signed-By field confines each trust anchor to its own source.
var sources = []repository{
	{"docker", "https://download.docker.com/linux/ubuntu/gpg", "1500c1f56fa9e26b9b8f42452a553675796ade0807cdce11975eb98170b3a570", "https://download.docker.com/linux/ubuntu", "noble", "stable"},
	{"caddy", "https://dl.cloudsmith.io/public/caddy/stable/gpg.key", "783dfee04b19e851a928cd87b34710213ebbe7628f98d9f34595ab83be578c00", "https://dl.cloudsmith.io/public/caddy/stable/deb/debian", "any-version", "main"},
}

func (r repository) keyPath() string { return "/etc/apt/keyrings/keelstead-" + r.name + ".asc" }
func (r repository) sourcePath() string {
	return "/etc/apt/sources.list.d/keelstead-" + r.name + ".sources"
}
func (r repository) source() []byte {
	return fmt.Appendf(nil, "Types: deb\nURIs: %s\nSuites: %s\nComponents: %s\nArchitectures: %s\nSigned-By: %s\n", r.uri, r.suite, r.component, runtime.GOARCH, r.keyPath())
}

func fetch(r repository) ([]byte, error) {
	client := http.Client{Timeout: 60 * time.Second}
	response, err := client.Get(r.keyURL)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	b, err := io.ReadAll(io.LimitReader(response.Body, 1024*1024))
	if err != nil || response.StatusCode != 200 || fmt.Sprintf("%x", sha256.Sum256(b)) != r.sha {
		return nil, fmt.Errorf("cannot verify %s repository key; review the signing key before retrying", r.name)
	}
	return b, nil
}

// Installer-owned files are immutable on retry. Never overwrite a changed file.
func safeInstallDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return fmt.Errorf("unsafe installation directory %s", dir)
	}
	return nil
}

func managedFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	// A restrictive caller umask must not prevent Caddy or APT from
	// traversing new configuration directories. Leave existing modes alone.
	if err := os.Mkdir(dir, 0755); err == nil {
		if err := os.Chmod(dir, 0755); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := safeInstallDir(dir); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return publish(path, func(tmp string) error {
			if err := os.WriteFile(tmp, data, 0600); err != nil {
				return err
			}
			return os.Chmod(tmp, 0644)
		})
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0644 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return fmt.Errorf("unexpected permissions or file type at %s", path)
	}
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(old, data) {
		return fmt.Errorf("refusing to overwrite changed file %s", path)
	}
	return nil
}

func repositories() error {
	for _, r := range sources {
		key, err := fetch(r)
		if err != nil {
			return err
		}
		if err = managedFile(r.keyPath(), key); err != nil {
			return err
		}
		if err = managedFile(r.sourcePath(), r.source()); err != nil {
			return err
		}
	}
	return nil
}

var serviceFiles = []struct{ path, content string }{
	{"/etc/docker/daemon.json", "{\"live-restore\":true}\n"},
	{"/etc/caddy/Caddyfile", routing.Bootstrap},
}

func configure() error {
	for _, file := range serviceFiles {
		if err := managedFile(file.path, []byte(file.content)); err != nil {
			return err
		}
	}
	return nil
}

// Validate previously committed phases on resume without repairing drift or
// downloading anything during a preview.
func verifyManaged(path, digest string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0644 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return fmt.Errorf("unexpected permissions or file type at %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return fmt.Errorf("managed file changed at %s; inspect before retrying", path)
	}
	return nil
}

func verifySetup(configured bool) error {
	for _, r := range sources {
		if err := verifyManaged(r.keyPath(), r.sha); err != nil {
			return err
		}
		if err := verifyManaged(r.sourcePath(), fmt.Sprintf("%x", sha256.Sum256(r.source()))); err != nil {
			return err
		}
	}
	if configured {
		for _, f := range serviceFiles {
			if err := verifyManaged(f.path, fmt.Sprintf("%x", sha256.Sum256([]byte(f.content)))); err != nil {
				return err
			}
		}
	}
	return nil
}

func system(out io.Writer, path string, args ...string) error {
	cmd := exec.Command(path, args...)
	cmd.Env = environment
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", path, err)
	}
	return nil
}

func packages(out io.Writer) error {
	if err := system(out, "/usr/bin/apt-get", "-o", "APT::Update::Error-Mode=any", "update"); err != nil {
		return err
	}
	return system(out, "/usr/bin/apt-get", "-y", "--no-remove", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "install", "docker-ce", "docker-ce-cli", "containerd.io", "caddy", "postgresql-16", "iproute2", "nftables")
}
