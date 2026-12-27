// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// Check only the local TCP listeners needed for initial configuration or
// subsequent site routing. Do not make connections or bind sockets.
func occupiedPorts(table string) []string {
	var occupied []string
	for line := range strings.Lines(table) {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[3] != "0A" {
			continue
		}
		_, hexPort, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(hexPort, 16, 16)
		if err != nil {
			continue
		}
		switch port {
		case 80, 443, 8080, 2019, 5432:
			occupied = append(occupied, fmt.Sprintf("local TCP port %d", port))
		}
	}
	return occupied
}

func conflictingPackages(list string, ownPackages bool) []string {
	var conflicts []string
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] == "not-installed" {
			continue
		}
		name := fields[0]
		switch name {
		case "nginx", "nginx-core", "nginx-full", "nginx-light", "apache2", "lighttpd", "mysql-server", "mariadb-server", "docker.io", "podman-docker", "containerd", "runc":
		case "docker-ce", "docker-ce-cli", "containerd.io", "caddy", "postgresql", "postgresql-16":
			if ownPackages {
				continue
			}
		default:
			if !strings.HasPrefix(name, "mysql-server-") && !strings.HasPrefix(name, "mariadb-server-") && !strings.HasPrefix(name, "postgresql-") {
				continue
			}
			if ownPackages && (name == "postgresql-common" || strings.HasPrefix(name, "postgresql-client-")) {
				continue
			}
		}
		conflicts = append(conflicts, name)
	}
	return conflicts
}

func preflight(current string) error {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("expected an AMD64 or ARM64 server")
	}
	for _, path := range []string{"/run/systemd/system", "/usr/bin/apt-get", "/usr/bin/systemctl", "/etc/ssl/certs/ca-certificates.crt"} {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("missing installer prerequisite: %w", err)
		}
	}
	own := current == "packages" || current == "services" || current == "initialize"
	if own || current == "configuration" {
		if err := verifySetup(own); err != nil {
			return err
		}
	}
	query := exec.Command("/usr/bin/dpkg-query", "-W", "-f=${Package} ${db:Status-Status}\\n")
	query.Env = environment
	output, err := query.Output()
	if err != nil {
		return errors.New("cannot check installed packages")
	}
	conflicts := conflictingPackages(string(output), own)
	paths := []string{"/etc/nginx", "/etc/apache2", "/etc/mysql", "/var/lib/mysql", "/usr/local/bin/caddy", "/usr/local/bin/docker", "/usr/sbin/nginx", "/usr/sbin/apache2", "/usr/local/bin/dockerd"}
	if !own {
		for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) && path == "/proc/net/tcp6" {
				continue
			}
			if err != nil {
				return err
			}
			conflicts = append(conflicts, occupiedPorts(string(data))...)
		}
		paths = append(paths, "/var/lib/docker", "/var/lib/containerd", "/var/lib/postgresql", "/etc/postgresql", "/run/docker.sock", "/usr/bin/docker", "/usr/bin/caddy", "/usr/bin/dockerd", "/etc/apt/sources.list.d/docker.sources", "/etc/apt/sources.list.d/docker.list", "/etc/apt/sources.list.d/caddy-stable.list")
		if current != "configuration" {
			paths = append(paths, "/etc/caddy", "/etc/docker")
		}
	}
	if current != "initialize" {
		paths = append(paths, production.config, production.data, production.sites)
	}
	if current == "" {
		paths = append(paths, policyPath, unitPath, reloadPath)
		for _, r := range sources {
			paths = append(paths, r.keyPath(), r.sourcePath())
		}
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil {
			conflicts = append(conflicts, path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("fresh server required; detected existing components: %s. No removal or adoption attempted", strings.Join(conflicts, ", "))
	}
	return productionNetwork.conflicts(current == "")
}
