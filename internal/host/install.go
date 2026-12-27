// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

const journalDir = "/var/lib/keelstead-installer"

type InstallConfig struct {
	Recipient   string `yaml:"recipient"`
	RecoveryDir string `yaml:"recovery_dir"`
}

func ParseInstallConfig(path string) (Options, error) {
	f, err := os.Open(path)
	if err != nil {
		return Options{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(data) > 16384 {
		return Options{}, errors.New("cannot read install config or file exceeds 16 KiB")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	var cfg InstallConfig
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF || cfg.Recipient == "" {
		return Options{}, errors.New("expected one YAML document with recipient and optional recovery_dir")
	}
	o := Options{cfg.Recipient, cfg.RecoveryDir}
	// A completed installation must still be verifiable with the mount offline.
	// Only validate the destination if there is provisioning work left.
	return o, o.validate(func(path string) error {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("recovery_dir must be a clean absolute path")
		}
		return nil
	})
}

// Each phase records intent before modifying the host. A crash repeats only
// the current phase, using the original public recovery settings.
type installJournal struct {
	Format  int
	Options Options
	Phase   string
}

type phase struct {
	name, description string
	run               func() error
}

func loadJournal(dir string) (installJournal, error) {
	var j installJournal
	if err := private(dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return j, nil
		}
		return j, err
	}
	path := filepath.Join(dir, "install.json")
	if err := private(path, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return j, nil
		}
		return j, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return j, err
	}
	if json.Unmarshal(data, &j) != nil || j.Format != 1 || j.Phase == "" || j.Options.Recipient == "" {
		return j, errors.New("invalid installation journal; inspect before retrying")
	}
	return j, nil
}

func saveJournal(dir string, j installJournal) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	f, err := os.CreateTemp(dir, ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = json.NewEncoder(f).Encode(j); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, "install.json")); err != nil {
		return err
	}
	return d.Sync()
}

func phaseIndex(phases []phase, j installJournal) (int, error) {
	if j.Format == 0 {
		return 0, nil
	}
	if j.Phase == "done" {
		return len(phases), nil
	}
	for i, p := range phases {
		if p.name == j.Phase {
			return i, nil
		}
	}
	return 0, errors.New("unsupported installer phase")
}

func apply(dir string, j installJournal, phases []phase, out io.Writer) error {
	i, err := phaseIndex(phases, j)
	if err != nil {
		return err
	}
	if i == len(phases) {
		return nil
	}
	j.Format = 1
	for _, p := range phases[i:] {
		j.Phase = p.name
		if err = saveJournal(dir, j); err != nil {
			return err
		}
		fmt.Fprintln(out, "Running:", p.description)
		if err = p.run(); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
	}
	j.Phase = "done"
	return saveJournal(dir, j)
}

func activateServices(enable func() error, checks func() []Check) error {
	if err := enable(); err != nil {
		return err
	}
	// A successful multi-unit systemctl invocation can hide a failed unit.
	// Keep the journal at services until each dependency is ready.
	for _, check := range checks() {
		if check.Err != nil {
			return fmt.Errorf("%s: %w", check.Name, check.Err)
		}
	}
	return nil
}

func steps(o Options, out io.Writer) []phase {
	return []phase{
		{"repositories", "Configure signed Docker and Caddy stable APT sources", repositories},
		{"configuration", "Enable Docker live restore and configure a loopback-only Caddy listener", configure},
		{"packages", "Install Docker Engine, Caddy and Ubuntu PostgreSQL 16", func() error { return packages(out) }},
		{"services", "Enable and start docker, caddy and postgresql", func() error {
			if err := NetworkProtection(out, true); err != nil {
				return err
			}
			return activateServices(func() error {
				return system(out, "/usr/bin/systemctl", "enable", "--now", "docker.service", "caddy.service", "postgresql.service")
			}, Services)
		}},
		{"initialize", "Initialize inventory and encrypted key recovery", func() error { _, err := Init(o); return err }},
	}
}

// Install runs the same checks for preview and apply. Only apply creates the
// journal directory. Re-check after taking the lock to exclude a racing writer.
func Install(o Options, dry bool, out io.Writer, confirm func(bool) (string, error)) error {
	if err := Supported(); err != nil {
		return err
	}
	return installAt(journalDir, o, dry, out, confirm, preflight)
}

// installAt keeps the control flow testable without elevated privileges.
func installAt(dir string, o Options, dry bool, out io.Writer, confirm func(bool) (string, error), check func(string) error) error {
	j, err := loadJournal(dir)
	if err != nil {
		return err
	}
	if j.Format != 0 {
		if o.Recipient != "" && o != j.Options {
			return errors.New("recovery settings differ from the installation journal")
		}
		o = j.Options
	}
	plan := steps(o, out)
	i, err := phaseIndex(plan, j)
	if err != nil {
		return err
	}
	if i == len(plan) {
		fmt.Fprintln(out, "Installation already complete. No changes planned.")
		return nil
	}
	if j.Format != 0 {
		fmt.Fprintln(out, "Resuming recorded phase:", j.Phase)
	}
	for _, p := range plan[i:] {
		fmt.Fprintln(out, "Plan:", p.description)
	}
	fmt.Fprintln(out, "Journal:", filepath.Join(dir, "install.json"))
	if o.RecoveryDir == "" {
		fmt.Fprintln(out, "Recovery: download the encrypted export over SSH and confirm from your workstation.")
	} else {
		if err := checkDestination(o.RecoveryDir); err != nil {
			return err
		}
		fmt.Fprintln(out, "Recovery: verify the export on mounted storage at", o.RecoveryDir)
	}
	fmt.Fprintln(out, "Keelstead leaves SSH and UFW unchanged. New ks-app-* bridges block new connections to the host and cloud metadata via nftables.")
	fmt.Fprintln(out, "It turns on one Linux setting for the whole server, net.ipv4.tcp_migrate_req. Fewer visitors are then dropped when routes change. A new HTTP/1.1 connection can still be dropped.")
	fmt.Fprintln(out, "The setting affects every program that shares a port between several listeners. Such listeners need the same settings. Check yours if this server runs other services.")
	if err = check(j.Phase); err != nil {
		return err
	}
	if dry {
		return nil
	}
	recipient, err := confirm(o.Recipient == "")
	if err != nil {
		return err
	}
	if o.Recipient == "" {
		o.Recipient = recipient
	}
	if err = o.validate(checkDestination); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err = private(dir, true); err != nil {
		return err
	}
	guard, err := lock(dir)
	if err != nil {
		return err
	}
	defer guard.Close()
	current, err := loadJournal(dir)
	if err != nil {
		return err
	}
	if current != j {
		return errors.New("another installation made progress; run install again")
	}
	if err = check(j.Phase); err != nil {
		return err
	}
	j.Options = o
	return apply(dir, j, steps(o, out), out)
}
