// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestRealUFW runs on a throwaway Ubuntu 24.04, started by
// scripts/acceptance/firewall/run.sh. It shows what ufwtest takes for granted.
// Change itself compares what UFW stored with what was asked for, so a rule in
// another form than expected fails here.
func TestRealUFW(t *testing.T) {
	step := os.Getenv("KS_TEST_UFW")
	if step == "" {
		t.Skip("needs a throwaway Ubuntu 24.04")
	}
	ctx := t.Context()
	s := Service{SSH: func(context.Context) ([]int, error) { return []int{22}, nil }}
	sh := func(command string) string {
		t.Helper()
		out, err := exec.Command("/bin/sh", "-c", command).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
		return string(out)
	}
	look := func() View {
		t.Helper()
		v, err := s.Look(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	change := func(e Edit, wait bool) {
		t.Helper()
		if waits, err := s.Change(ctx, e); err != nil || waits != wait {
			t.Fatalf("%+v: %v %v\n%s", e, waits, err, sh("ufw status numbered"))
		}
	}
	find := func(name string) Rule {
		t.Helper()
		list := look().Rules
		i := slices.IndexFunc(list, func(r Rule) bool { return r.Name == name })
		if i < 0 {
			t.Fatalf("no %s in %+v", name, list)
		}
		return list[i]
	}
	risky := func() Edit {
		r := find("HTTPS")
		id := r.ID
		r.Name, r.Action = "Closed", "Deny"
		return Edit{Action: "edit", ID: id, Rule: r}
	}
	switch step {
	case "change":
		docker := sh("iptables-save | grep -i docker || true")
		// Rules of the terminal in the forms that people use.
		sh("ufw allow OpenSSH && ufw limit 2022/tcp && ufw allow in on lo && ufw deny log 9/udp && ufw route allow in on lo out on lo && ufw allow from 192.0.2.0/24 to any port 5000:5010 proto tcp comment 'büro'")
		own := look().Rules
		if len(own) < 6 || slices.ContainsFunc(own, func(r Rule) bool { return !r.Terminal }) {
			t.Fatalf("%+v", own)
		}
		for _, r := range own {
			t.Logf("%+v", r)
		}
		change(Edit{Action: "on"}, true)
		if v := look(); !v.On || !v.Waiting || !strings.Contains(sh("ufw status verbose"), "Default: deny (incoming), allow (outgoing)") {
			t.Fatalf("%+v", v)
		}
		// The rule for lo above is for every port, but it opens nothing to visitors.
		for _, port := range []string{"80/tcp", "443/tcp", "443/udp"} {
			if added := sh("ufw show added"); !strings.Contains(added, "ufw allow "+port) {
				t.Fatalf("%s is closed:\n%s", port, added)
			}
		}
		if err := s.Settle(ctx, true); err != nil {
			t.Fatalf("connect once more by SSH if you are connected by it: %v", err)
		}
		// Each family alone, a port range, a place before another rule, a new
		// name, a new action, and away again.
		for _, family := range []string{"IPv4", "IPv6", "Both"} {
			change(Edit{Action: "add", Rule: Rule{Name: "App " + family, Port: "8000-8010", Protocol: "UDP", Family: family, Action: "Allow"}}, false)
			r := find("App " + family)
			r.Name, r.Action = "Ünicode", "Deny"
			change(Edit{Action: "edit", ID: r.ID, Rule: r}, false)
			change(Edit{Action: "remove", ID: find("Ünicode").ID}, false)
		}
		change(Edit{Action: "add", Rule: Rule{Name: "Shop", Port: "3000", Protocol: "TCP", Family: "Both", Action: "Allow"}}, false)
		change(Edit{Action: "add", Rule: Rule{Name: "Not you", Port: "3000", Protocol: "TCP", Family: "IPv4", Source: "198.51.100.9", Action: "Deny"}}, false)
		change(Edit{Action: "add", Rule: Rule{Name: "Nor you", Port: "3000", Protocol: "TCP", Family: "IPv6", Source: "2001:db8::/64", Action: "Deny"}}, false)
		for _, r := range own {
			if !slices.Contains(look().Rules, r) {
				t.Errorf("lost %+v", r)
			}
		}
		if now := sh("iptables-save | grep -i docker || true"); len(strings.Split(now, "\n")) != len(strings.Split(docker, "\n")) {
			t.Errorf("Docker's rules changed\n%s\n%s", docker, now)
		}
		// Taken back at once, and back in the same order.
		before := sh("ufw status numbered")
		change(risky(), true)
		if err := s.Settle(ctx, false); err != nil {
			t.Fatal(err)
		}
		if now := sh("ufw status numbered"); now != before {
			t.Fatalf("%s\n%s", before, now)
		}
	case "wait":
		change(risky(), true)
	case "undone":
		v := look()
		if _, ok := s.Undone(); !ok || v.Waiting || !v.On || slices.ContainsFunc(v.Rules, func(r Rule) bool { return r.Name == "Closed" }) {
			t.Fatalf("%+v %s", v, sh("systemctl status --no-pager keelstead-firewall-undo.service keelstead-firewall-undo.timer || true"))
		}
	default:
		t.Fatal(step)
	}
}
