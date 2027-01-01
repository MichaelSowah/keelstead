// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

const platform = "ubuntu-24.04"

func Supported() error {
	if runtime.GOOS != "linux" {
		return errors.New("Keelstead requires an Ubuntu 24.04 LTS host")
	}
	if os.Geteuid() != 0 {
		return errors.New("run this command as root on Ubuntu 24.04 LTS")
	}
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return err
	}
	if !ubuntu24(string(b)) {
		return errors.New("unsupported distribution; use Ubuntu 24.04 LTS")
	}
	return nil
}

func ubuntu24(release string) bool {
	fields := make(map[string]string)
	for line := range strings.Lines(release) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			fields[k] = strings.Trim(v, "\"'")
		}
	}
	return fields["ID"] == "ubuntu" && fields["VERSION_ID"] == "24.04"
}

type Check struct {
	Name string
	Err  error
}

func Doctor() []Check {
	if err := Supported(); err != nil {
		return []Check{{"Host", err}}
	}
	checks := []Check{{"Ubuntu 24.04 LTS", nil}, {"Private host directories", production.directories(false)}}
	if checks[1].Err == nil {
		checks = append(checks, Check{"Inventory, configuration and key", production.inspect()})
	}
	if len(checks) == 3 && checks[2].Err == nil {
		checks = append(checks, Sites().backupHealth(time.Now()), Sites().processHealth(), managementHealth())
		checks = append(checks, Sites().archiveHealth(probe("/usr/bin/systemctl", "is-active", "--quiet", archive.Unit))...)
		checks = append(checks, Sites().filesHealth(probe("/usr/bin/systemctl", "is-active", "--quiet", sitefiles.Unit))...)
		checks = append(checks, Sites().sftpHealth()...)
		checks = append(checks, firewallHealth(probe("/usr/bin/systemctl", "cat", "keelstead-firewall-undo.service", "keelstead-firewall-undo.timer")))
	}
	checks = append(checks, Services()...)
	return append(checks, Check{"Connections during route changes", reloadReady(reloadPath, reloadLive)}, composerHealth(), uvHealth(pythonProgramPath), wordpressHealth(wordpressProgramPath),
		Check{"Time synchronisation", clockHealth(kernelClockError)})
}

// ErrArchiveWarning stops no site. Only new files cannot be checked.
var ErrArchiveWarning = errors.New("PHP files cannot be unpacked")

// archiveHealth looks at the helper once this server can have versions from
// files. Active is the answer of systemd about its socket.
func (m SiteManager) archiveHealth(active error) []Check {
	ready := false
	err := m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
		ready, e = db.FilesReady()
		return e
	})
	if err == nil && !ready {
		return nil
	}
	c := Check{Name: "Archive helper"}
	if err == nil && active != nil {
		err = archive.ErrHelper
	}
	if err != nil {
		c.Err = fmt.Errorf("%w: %w", ErrArchiveWarning, err)
	}
	return []Check{c}
}

// ErrFilesWarning stops no site. Only the page Files does not open.
var ErrFilesWarning = errors.New("the page Files cannot open")

// schema35 reports if the inventory has what v0.4.7 added.
func (m SiteManager) schema35() (ready bool, err error) {
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) (e error) {
		ready, e = db.ProtectionReady()
		return e
	})
	return ready, err
}

// filesHealth does so for the helper of the page Files.
func (m SiteManager) filesHealth(active error) []Check {
	ready, err := m.schema35()
	if err == nil && !ready {
		return nil
	}
	c := Check{Name: "File helper"}
	if err == nil && active != nil {
		err = sitefiles.ErrHelper
	}
	if err != nil {
		c.Err = fmt.Errorf("%w: %w", ErrFilesWarning, err)
	}
	return []Check{c}
}

var ErrProcessWarning = errors.New("background process needs attention")

// Observe enabled production processes without changing their desired state.
// Bound the entire Docker inspection pass, including hosts with many sites.
func (m SiteManager) processHealth() Check {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var issues []string
	err := m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		items, err := db.Sites()
		if err != nil {
			return err
		}
		var ops processEngine
		for _, s := range items {
			if s.ServerID != h.ID {
				return errors.New("foreign process environment")
			}
			if s.Stopped || !s.CanRunProcesses() {
				continue
			}
			ps, err := db.Processes(s)
			if err != nil {
				return err
			}
			if ops == nil {
				d, err := m.connect()
				if err != nil {
					return err
				}
				defer d.Close()
				var ok bool
				ops, ok = d.(processEngine)
				if !ok {
					return errors.New("process inspection unavailable")
				}
			}
			hasWorker := false
			var blocked []string
			waiting := false
			for _, p := range ps {
				hasWorker = hasWorker || p.Role == "worker"
				if !p.Enabled && !p.Draining {
					continue
				}
				state, e := ops.InspectProcessHealth(ctx, s, p)
				if e != nil {
					state = "inspection failed: " + e.Error()
				} else if p.Draining {
					state = "draining"
				}
				if state != "running" {
					label := processLabel(p)
					issues = append(issues, s.Domain+" "+label+" "+state)
					if p.Enabled && p.Role == "worker" {
						blocked = append(blocked, label)
					}
					if schedulerAwaitingStart(p, state) {
						waiting = true
					}
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
			if !hasWorker {
				if e := ops.CheckNoWorker(ctx, s); e != nil {
					issues = append(issues, s.Domain+" "+e.Error())
				}
			}
			if waiting && len(blocked) > 0 {
				issues = append(issues, s.Domain+" scheduler waiting for "+strings.Join(blocked, ", "))
			}
		}
		return nil
	})
	if err != nil {
		issues = append(issues, err.Error())
	}
	check := Check{Name: "Production workers and schedulers"}
	if len(issues) > 0 {
		check.Err = fmt.Errorf("%w: %s", ErrProcessWarning, strings.Join(issues, ", "))
	}
	return check
}

func (l layout) inspect() error {
	if err := l.checkRestore(); err != nil {
		return err
	}
	if err := private(l.database(), false); err != nil {
		return err
	}
	s, err := inventory.Open(l.database(), true)
	if err != nil {
		return err
	}
	defer s.Close()
	h, err := s.Server()
	if err != nil {
		return err
	}
	if err = activity.Check(l.activity()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	switch h.Step {
	case "complete":
		return l.verify(s, h)
	case "awaiting_confirmation":
		if err := l.verify(s, h); err != nil {
			return err
		}
		return ErrPending
	default:
		return errors.New("recovery export unfinished; retry keelstead init with the original settings")
	}
}

func probe(path string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/", "LANG=C"}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed; check the installation and service status", path)
	}
	return nil
}

func Services() []Check {
	list := []Check{
		{"Application bridge isolation", networkReady()},
		{"Docker Engine", probe("/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "info", "--format", "{{.ServerVersion}}")},
		{"Caddy", probe("/usr/bin/systemctl", "is-active", "--quiet", "caddy.service")},
		{"PostgreSQL", probe("/usr/bin/pg_isready", "-q", "-h", "/var/run/postgresql", "-t", "3")},
	}
	if mysqlInstalled() {
		list = append(list, Check{"MySQL", mysqlReady()})
	}
	return list
}
