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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const policyPath = "/etc/keelstead-network.nft"
const unitPath = "/etc/systemd/system/keelstead-network.service"

// Only Keelstead's dedicated bridge interfaces match. Replies to inbound
// proxied requests traverse INPUT as established connections.
const stageRule = `  iifname "ks-app-s*" drop
`
const bridgeRules = `destroy table inet keelstead_apps
table inet keelstead_apps {
 chain protect_host {
  type filter hook input priority -10; policy accept;
  iifname "ks-app-*" ct state established,related accept
  iifname "ks-app-*" drop
 }
 chain protect_metadata {
  type filter hook forward priority -10; policy accept;
` + stageRule + `  iifname "ks-app-*" ip daddr 169.254.0.0/16 drop
  iifname "ks-app-*" ip6 daddr fd00:ec2::254 drop
 }
}
`
const bridgeUnit = `[Unit]
Description=Keelstead application bridge policy
After=nftables.service
Before=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/keelstead-network.nft

[Install]
RequiredBy=docker.service
`

const reloadPath = "/etc/sysctl.d/60-keelstead.conf"
const reloadLive = "/proc/sys/net/ipv4/tcp_migrate_req"

// Caddy opens a new listener at every route change and closes the old one.
// Without this, Linux resets the visitors still waiting at the old listener.
const reloadSetting = `# Keelstead: keep waiting visitors when Caddy reloads its routes.
net.ipv4.tcp_migrate_req = 1
`

var ErrReloadWarning = errors.New("visitors who connect during a route change can be dropped")

// Sites work without this setting, so it warns and never blocks a deployment.
func reloadReady(path, live string) error {
	if err := verifyManaged(path, fmt.Sprintf("%x", sha256.Sum256([]byte(reloadSetting)))); err != nil {
		return fmt.Errorf("%w; review keelstead network protect --apply: %v", ErrReloadWarning, err)
	}
	value, err := os.ReadFile(live)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrReloadWarning, err)
	}
	if strings.TrimSpace(string(value)) != "1" {
		return fmt.Errorf("%w; net.ipv4.tcp_migrate_req is off. Check for a later file in /etc/sysctl.d, then run keelstead network protect --apply", ErrReloadWarning)
	}
	return nil
}

// The file applies at every boot. Write the live value too, so nobody restarts.
func protectReloads(path, live string) error {
	if err := managedFile(path, []byte(reloadSetting)); err != nil {
		return err
	}
	if err := os.WriteFile(live, []byte("1\n"), 0644); err != nil {
		return err
	}
	return reloadReady(path, live)
}

// networkFiles are the files behind keelstead network protect.
type networkFiles struct{ policy, unit, reload, live, packages, packagesUnit string }

var productionNetwork = networkFiles{policyPath, unitPath, reloadPath, reloadLive, packagePolicyPath, packageUnitPath}

// conflicts looks for everything that would stop protect half way, and changes
// nothing. A fresh server has none of the files. An existing one may have those
// that an installation or an earlier version of Keelstead wrote.
func (f networkFiles) conflicts(fresh bool) error {
	for _, m := range []struct {
		path string
		ours []string
	}{
		{f.policy, []string{textDigest(bridgeRules), priorBridgeSHA256}},
		{f.unit, []string{textDigest(bridgeUnit)}},
		{f.reload, []string{textDigest(reloadSetting)}},
		{f.packages, []string{textDigest(packageRules)}},
		{f.packagesUnit, []string{textDigest(packageUnit)}},
	} {
		if err := safeInstallDir(filepath.Dir(m.path)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := os.Lstat(m.path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if fresh {
			return fmt.Errorf("%s already exists; Keelstead writes this file itself. Review and move it first", m.path)
		}
		var err error
		for _, digest := range m.ours {
			if err = verifyManaged(m.path, digest); err == nil {
				break
			}
		}
		if err != nil {
			return err
		}
	}
	// Opening it for writing changes nothing.
	live, err := os.OpenFile(f.live, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("cannot turn on net.ipv4.tcp_migrate_req on this server: %w", err)
	}
	return live.Close()
}

func textDigest(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func networkReady() error {
	for path, data := range map[string]string{policyPath: bridgeRules, unitPath: bridgeUnit} {
		if err := verifyManaged(path, fmt.Sprintf("%x", sha256.Sum256([]byte(data)))); err != nil {
			return fmt.Errorf("verify %s or review keelstead network protect --apply: %w", path, err)
		}
	}
	if err := probe("/usr/bin/systemctl", "is-enabled", "--quiet", "keelstead-network.service"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "-y", "list", "table", "inet", "keelstead_apps")
	out, err := cmd.Output()
	if err != nil {
		return errors.New("application bridge rules unavailable")
	}
	return verifyBridgeRules(string(out))
}

func verifyBridgeRules(out string) error {
	_, live, _ := strings.Cut(bridgeRules, "\n")
	normalize := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if normalize(out) != normalize(live) {
		return errors.New("application bridge rules changed; review keelstead network protect --apply")
	}
	return nil
}

const priorBridgeSHA256 = "251e3829250289f9891cf0a00a6f8fa7fc5b9f3c44a863d3d7f1e50160fc9ee7"

// Upgrade only the exact policy installed by v0.1.6. A customized rules
// file requires operator review just like any other managed install file.
func installBridgeRules(path string) error {
	if verifyManaged(path, priorBridgeSHA256) != nil {
		return managedFile(path, []byte(bridgeRules))
	}
	return publishWith(path, func(tmp string) error {
		if err := os.WriteFile(tmp, []byte(bridgeRules), 0600); err != nil {
			return err
		}
		return os.Chmod(tmp, 0644)
	}, os.Rename)
}

// NetworkProtection supports existing installations without restarting Docker.
func NetworkProtection(out io.Writer, apply bool) error {
	if !apply {
		// Keep the preview a file that nft accepts.
		_, err := io.WriteString(out, packageRules+bridgeRules+"# "+reloadPath+"\n# "+strings.ReplaceAll(strings.TrimSpace(reloadSetting), "\n", "\n# ")+"\n")
		return err
	}
	if err := Supported(); err != nil {
		return err
	}
	// Before the first change, also before the read of the live tables.
	if err := productionNetwork.conflicts(false); err != nil {
		return err
	}
	for path, table := range map[string]string{policyPath: "table inet keelstead_apps", packagePolicyPath: "table inet " + packageTable} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		tables, err := exec.Command("/usr/sbin/nft", "list", "tables").Output()
		if err != nil {
			return err
		}
		if bytes.Contains(tables, []byte(table+"\n")) {
			return fmt.Errorf("%s already exists without a managed rules file", table)
		}
	}
	if err := productionNetwork.protect(out, system); err != nil {
		return err
	}
	return errors.Join(networkReady(), productionNetwork.packagesReady(context.Background(), nft))
}

// protect checks again, so nothing is written next to a file somebody changed.
func (f networkFiles) protect(out io.Writer, run func(io.Writer, string, ...string) error) error {
	if err := f.conflicts(false); err != nil {
		return err
	}
	if err := installBridgeRules(f.policy); err != nil {
		return err
	}
	if err := managedFile(f.unit, []byte(bridgeUnit)); err != nil {
		return err
	}
	for _, c := range [][]string{
		{"/usr/sbin/nft", "--check", "-f", f.policy},
		{"/usr/bin/systemctl", "daemon-reload"},
		{"/usr/bin/systemctl", "enable", "keelstead-network.service"},
	} {
		if err := run(out, c[0], c[1:]...); err != nil {
			return err
		}
	}
	active := probe("/usr/bin/systemctl", "is-active", "--quiet", "keelstead-network.service") == nil
	if err := applyBridge(out, active, run); err != nil {
		return err
	}
	if err := f.protectPackages(out, run); err != nil {
		return err
	}
	return protectReloads(f.reload, f.live)
}

// Docker requires this oneshot at boot. Restarting the unit would also
// restart Docker and briefly interrupt published ports, even with live restore.
// An active unit already owns the hooks, so replace just its table atomically.
func applyBridge(out io.Writer, active bool, run func(io.Writer, string, ...string) error) error {
	if active {
		return run(out, "/usr/sbin/nft", "-f", policyPath)
	}
	return run(out, "/usr/bin/systemctl", "start", "keelstead-network.service")
}
