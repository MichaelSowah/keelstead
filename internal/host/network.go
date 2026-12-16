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
	"time"
)

const policyPath = "/etc/keelstead-network.nft"
const unitPath = "/etc/systemd/system/keelstead-network.service"

// Only Keelstead's dedicated bridge interfaces match. Replies to inbound
// proxied requests traverse INPUT as established connections.
const bridgeRules = `destroy table inet keelstead_apps
table inet keelstead_apps {
 chain protect_host {
  type filter hook input priority -10; policy accept;
  iifname "ks-app-*" ct state established,related accept
  iifname "ks-app-*" drop
 }
 chain protect_metadata {
  type filter hook forward priority -10; policy accept;
  iifname "ks-app-*" ip daddr 169.254.0.0/16 drop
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
			return fmt.Errorf("verify %s or run keelstead network protect: %w", path, err)
		}
	}
	if err := probe("/usr/bin/systemctl", "is-enabled", "--quiet", "keelstead-network.service"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/nft", "list", "table", "inet", "keelstead_apps")
	out, err := cmd.Output()
	if err != nil {
		return errors.New("application bridge rules unavailable")
	}
	for _, rule := range []string{`iifname "ks-app-*" drop`, `iifname "ks-app-*" ip daddr 169.254.0.0/16 drop`, `iifname "ks-app-*" ip6 daddr fd00:ec2::254 drop`} {
		if !bytes.Contains(out, []byte(rule)) {
			return errors.New("application bridge rules changed")
		}
	}
	return nil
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
	if err := managedFile(policyPath, []byte(bridgeRules)); err != nil {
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
