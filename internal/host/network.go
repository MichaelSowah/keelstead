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

// Upgrade only the exact policy installed by v0.1.6. A customized rules
// file requires operator review just like any other managed install file.
func installBridgeRules(path string) error {
	const priorSHA256 = "251e3829250289f9891cf0a00a6f8fa7fc5b9f3c44a863d3d7f1e50160fc9ee7"
	if verifyManaged(path, priorSHA256) != nil {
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
		_, err := io.WriteString(out, bridgeRules)
		return err
	}
	if err := Supported(); err != nil {
		return err
	}
	if _, err := os.Lstat(policyPath); errors.Is(err, os.ErrNotExist) {
		tables, err := exec.Command("/usr/sbin/nft", "list", "tables").Output()
		if err != nil {
			return err
		}
		if bytes.Contains(tables, []byte("table inet keelstead_apps")) {
			return errors.New("application policy table already exists without a managed rules file")
		}
	}
	if err := installBridgeRules(policyPath); err != nil {
		return err
	}
	if err := managedFile(unitPath, []byte(bridgeUnit)); err != nil {
		return err
	}
	if err := system(out, "/usr/sbin/nft", "--check", "-f", policyPath); err != nil {
		return err
	}
	if err := system(out, "/usr/bin/systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := system(out, "/usr/bin/systemctl", "enable", "keelstead-network.service"); err != nil {
		return err
	}
	active := probe("/usr/bin/systemctl", "is-active", "--quiet", "keelstead-network.service") == nil
	if err := applyBridge(out, active, system); err != nil {
		return err
	}
	return networkReady()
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
