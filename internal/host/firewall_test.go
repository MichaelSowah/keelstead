// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/firewall"
	"github.com/keelstead/keelstead/internal/firewall/ufwtest"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

func newFirewallLab(t *testing.T) (*sftpLab, *ufwtest.Server) {
	x, u := newSFTPLab(t), ufwtest.New(t)
	x.tools.firewall = func() firewall.Service { return firewall.Service{Root: u.Root, Run: u.Run} }
	x.tools.ssh = func() sshkeys.Service {
		return sshkeys.Service{Ask: func(context.Context, ...string) ([]byte, error) { return []byte("port 22\nport 2022\n"), nil }}
	}
	return x, u
}

func TestManagementFirewall(t *testing.T) {
	x, u := newFirewallLab(t)
	look := func() management.FirewallState {
		t.Helper()
		v, err := x.ManagementFirewall(t.Context())
		must(t, err)
		return v
	}
	change := func(in management.FirewallInput, code string) {
		t.Helper()
		for _, err := range []error{x.ManagementFirewallCheck(t.Context(), in), x.ManagementFirewallChange(t.Context(), in)} {
			if code == "" {
				must(t, err)
			} else if codeOf(err) != code {
				t.Fatalf("%v, want %s", err, code)
			}
		}
	}
	v := look()
	if v.Enabled || !slices.Equal(v.SSH, []int{22, 2022}) || v.Transfer != 0 || v.Problem != "" || v.Rules == nil || v.Listeners == nil {
		t.Fatalf("%+v", v)
	}
	// An account for file transfer keeps its port open.
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	if v = look(); v.Transfer != 2222 {
		t.Fatalf("%+v", v)
	}
	change(management.FirewallInput{Action: "on"}, "")
	if v = look(); !v.Enabled || v.Pending == nil || v.Pending.Seconds != 120 {
		t.Fatalf("%+v", v)
	}
	for _, port := range []int{22, 2022, 80, 443, 2222} {
		if !u.Lets("203.0.113.7", "tcp", port) {
			t.Fatal(port)
		}
	}
	if u.Lets("203.0.113.7", "tcp", 3306) {
		t.Fatal("3306")
	}
	change(management.FirewallInput{Action: "off"}, "firewall_waiting")
	must(t, x.ManagementFirewallSettle(t.Context(), true))
	if err := x.ManagementFirewallSettle(t.Context(), true); codeOf(err) != "firewall_gone" {
		t.Fatal(err)
	}
	change(management.FirewallInput{Action: "add", Rule: &management.FirewallRule{Name: "x", Port: "99999", Protocol: "TCP", Family: "Both", Action: "Allow"}}, "invalid")
	change(management.FirewallInput{Action: "remove", ID: "gone"}, "firewall_changed")
	must(t, os.Remove(filepath.Join(u.Root, "usr/sbin/ufw")))
	if v = look(); v.Problem != "firewall_missing" {
		t.Fatalf("%+v", v)
	}
	change(management.FirewallInput{Action: "on"}, "firewall_missing")
}

// A site of each kind is only on the server itself, where UFW lets everything
// through. Turning it on and off therefore runs no command besides those of
// UFW, and offers no port of a container.
func TestFirewallLeavesContainersAlone(t *testing.T) {
	x, u := newFirewallLab(t)
	u.Sockets = append(u.Sockets, `tcp LISTEN 0 4096 0.0.0.0:8081 0.0.0.0:* users:(("docker-proxy",pid=9,fd=4))`,
		`tcp LISTEN 0 4096 127.0.0.1:5432 0.0.0.0:* users:(("postgres",pid=8,fd=4))`)
	if v, err := x.ManagementFirewall(t.Context()); err != nil || len(v.Listeners) != 0 {
		t.Fatal(v, err)
	}
	must(t, x.ManagementFirewallChange(t.Context(), management.FirewallInput{Action: "on"}))
	must(t, x.ManagementFirewallSettle(t.Context(), true))
	must(t, x.ManagementFirewallChange(t.Context(), management.FirewallInput{Action: "off"}))
	for _, c := range u.Calls {
		words := strings.Fields(c)
		ok := words[0] == "ss" || words[0] == "systemctl" && (slices.Contains([]string{"is-active", "show"}, words[1]) || strings.Contains(c, "keelstead-firewall-undo")) ||
			words[0] == "ufw" && slices.Contains([]string{"status", "allow", "default", "disable"}, words[1]) || c == "ufw --force enable"
		if !ok {
			t.Error(c)
		}
	}
}

func TestManagementRestart(t *testing.T) {
	x, _ := newFirewallLab(t)
	before := serviceControl
	t.Cleanup(func() { serviceControl = before })
	var ran []string
	var fail error
	serviceControl = func(_ context.Context, args ...string) error {
		ran = append(ran, strings.Join(args, " "))
		if args[0] == "is-active" {
			return fail
		}
		return nil
	}
	if err := x.ManagementRestartCheck(t.Context(), "sftp"); codeOf(err) != "service_missing" {
		t.Fatal(err)
	}
	for _, name := range []string{"caddy", "", "keelstead-agent.service"} {
		if codeOf(x.ManagementRestartCheck(t.Context(), name)) != "invalid" || codeOf(x.ManagementRestart(t.Context(), name)) != "invalid" {
			t.Fatal(name)
		}
	}
	x.do(management.AddSFTP, account("media", "Laptop", "/uploads", 0))
	for _, name := range management.RestartServices {
		must(t, x.ManagementRestartCheck(t.Context(), name))
		must(t, x.ManagementRestart(t.Context(), name))
	}
	want := []string{"--no-block restart keelstead-agent.service", "restart keelstead-api.service", "is-active --quiet keelstead-api.service",
		"restart keelstead-sftp.service", "is-active --quiet keelstead-sftp.service"}
	if !slices.Equal(ran, want) {
		t.Fatal(ran)
	}
	fail = errors.New("failed")
	if err := x.ManagementRestart(t.Context(), "api"); codeOf(err) != "restart_failed" {
		t.Fatal(err)
	}
	list, err := x.ManagementServices(t.Context())
	must(t, err)
	if n := len(list.Services); list.Services[n-2].Name != "sftp" {
		t.Fatalf("%+v", list.Services)
	}
}
