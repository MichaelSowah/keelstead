// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package firewall changes the rules of UFW, and takes a change back that
// nobody confirms. It only uses UFW's own commands.
package firewall

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/helper"
)

// Refusal is a reason that the page explains.
type Refusal string

func (r Refusal) Error() string { return string(r) }

const (
	Invalid   Refusal = "invalid"
	Missing   Refusal = "firewall_missing"
	Other     Refusal = "firewall_other"
	Broken    Refusal = "firewall_broken"
	Name      Refusal = "firewall_name"
	Family    Refusal = "firewall_family"
	IPv6Off   Refusal = "firewall_ipv6"
	Exists    Refusal = "firewall_exists"
	Changed   Refusal = "firewall_changed"
	NoSSH     Refusal = "firewall_ssh"
	Waiting   Refusal = "firewall_waiting"
	Gone      Refusal = "firewall_gone"
	Reconnect Refusal = "firewall_reconnect"
	Units     Refusal = "firewall_units"
	Failed    Refusal = "firewall_failed"
)

// The web server has both. Everything else can be closed without losing the
// sites or the dashboard.
var web = []int{80, 443}

// Service works with the firewall of one server.
type Service struct {
	// Root stands before every path. Only tests set it.
	Root string
	// Run starts one of the fixed programs below. Its answer also counts when
	// the program reports an error.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
	// SSH gives the ports in the settings of the SSH service.
	SSH func(context.Context) ([]int, error)
	// Transfer is the port for file transfer, or 0 while nobody uses it.
	Transfer func(context.Context) int
}

const (
	ufw       = "/usr/sbin/ufw"
	ss        = "/usr/bin/ss"
	systemctl = "/usr/bin/systemctl"
)

func run(ctx context.Context, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	cmd := helper.Command(ctx, program, args...)
	// UFW stores a name as it arrives, so it needs a language with every letter.
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(errs.String()), "\n")
		err = fmt.Errorf("%s %s: %s (%w)", filepath.Base(program), strings.Join(args, " "), first, err)
	}
	return out.Bytes(), err
}

func (s Service) call(ctx context.Context, program string, args ...string) ([]byte, error) {
	if s.Run != nil {
		return s.Run(ctx, program, args...)
	}
	return run(ctx, program, args...)
}

func (s Service) path(name string) string { return filepath.Join(s.Root+"/", name) }

// state is everything a change can touch.
type state struct {
	On       bool    `json:"on"`
	Incoming string  `json:"incoming"`
	Outgoing string  `json:"outgoing"`
	V4       []tuple `json:"v4"`
	V6       []tuple `json:"v6"`
}

func (a state) equal(b state) bool {
	return a.On == b.On && a.Incoming == b.Incoming && a.Outgoing == b.Outgoing && slices.Equal(a.V4, b.V4) && slices.Equal(a.V6, b.V6)
}

// read asks UFW whether it is on, and reads the rules from its own files: its
// commands join the two families or only answer while it is on.
func (s Service) read(ctx context.Context) (out state, ipv6 bool, err error) {
	if _, err = os.Stat(s.path(ufw)); err != nil {
		return out, false, Missing
	}
	text, err := s.call(ctx, ufw, "status")
	if err != nil {
		return out, false, errors.Join(Broken, err)
	}
	first, _, _ := strings.Cut(string(text), "\n")
	switch strings.TrimSpace(first) {
	case "Status: active":
		out.On = true
	case "Status: inactive":
	default:
		return out, false, errors.Join(Broken, fmt.Errorf("ufw status: %q", first))
	}
	settings, err := s.settings()
	if err != nil {
		return out, false, errors.Join(Broken, err)
	}
	verbs := map[string]string{"DROP": "deny", "REJECT": "reject", "ACCEPT": "allow"}
	out.Incoming, out.Outgoing = verbs[settings["DEFAULT_INPUT_POLICY"]], verbs[settings["DEFAULT_OUTPUT_POLICY"]]
	if out.Incoming == "" || out.Outgoing == "" {
		return out, false, errors.Join(Broken, errors.New("/etc/default/ufw has no default policies"))
	}
	for name, list := range map[string]*[]tuple{"user.rules": &out.V4, "user6.rules": &out.V6} {
		b, e := os.ReadFile(s.path("/etc/ufw/" + name))
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e == nil {
			*list, e = parseTuples(string(b))
		}
		if e != nil {
			return out, false, errors.Join(Broken, e)
		}
	}
	ipv6 = strings.EqualFold(settings["IPV6"], "yes") && s.hasIPv6()
	if !ipv6 {
		// UFW keeps the file but neither shows nor uses it.
		out.V6 = nil
	}
	return out, ipv6, nil
}

func (s Service) hasIPv6() bool {
	_, err := os.Stat(s.path("/proc/sys/net/ipv6"))
	return err == nil
}

func (s Service) settings() (map[string]string, error) {
	b, err := os.ReadFile(s.path("/etc/default/ufw"))
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(key, "#") {
			out[key] = strings.Trim(value, `"'`)
		}
	}
	return out, err
}

// other reports another program that loads rules of its own. It only matters
// while UFW is off: both together would undo each other's rules.
func (s Service) other(ctx context.Context) bool {
	out, _ := s.call(ctx, systemctl, "is-active", "firewalld.service", "nftables.service", "netfilter-persistent.service")
	return slices.Contains(strings.Fields(string(out)), "active")
}

// Listener is a program that turning the firewall on would close.
type Listener struct{ Name, Port string }

// View is what the page shows.
type View struct {
	On        bool
	SSH       []int
	Transfer  int
	Listeners []Listener
	Rules     []Rule
	// Left counts down while a change waits for an answer.
	Waiting bool
	Left    time.Duration
}

func (s Service) Look(ctx context.Context) (v View, err error) {
	now, _, err := s.read(ctx)
	if err != nil {
		return v, err
	}
	if !now.On && s.other(ctx) {
		return v, Other
	}
	v.On = now.On
	for _, r := range rows(now.V4, now.V6) {
		v.Rules = append(v.Rules, r.Rule)
	}
	if v.SSH, err = s.sshPorts(ctx); err != nil && !errors.Is(err, NoSSH) {
		return v, err
	}
	v.Transfer = s.transfer(ctx)
	if !now.On {
		if v.Listeners, err = s.listeners(ctx, v.SSH); err != nil {
			return v, err
		}
	}
	if p, e := s.waiting(); e != nil {
		return v, e
	} else if p != nil {
		v.Waiting, v.Left = true, s.left(*p)
	}
	return v, nil
}

func (s Service) transfer(ctx context.Context) int {
	if s.Transfer == nil {
		return 0
	}
	return s.Transfer(ctx)
}

// sshPorts are all ports on which this server can be reached by SSH: those in
// the settings, those systemd waits on for the service, and those really open.
func (s Service) sshPorts(ctx context.Context) ([]int, error) {
	var out []int
	if s.SSH != nil {
		out, _ = s.SSH(ctx)
		out = slices.Clone(out)
	}
	// Ubuntu 24.04 lets systemd wait for the first connection.
	text, _ := s.call(ctx, systemctl, "show", "--property=ActiveState,Listen", "ssh.socket")
	if fields := strings.Split(string(text), "\n"); slices.Contains(fields, "ActiveState=active") {
		for _, line := range fields {
			if at, ok := strings.CutPrefix(line, "Listen="); ok {
				at, _, _ = strings.Cut(at, " ")
				if _, port := hostPort(at); port > 0 {
					out = append(out, port)
				}
			}
		}
	}
	all, err := s.sockets(ctx)
	if err != nil {
		return nil, err
	}
	transfer := s.transfer(ctx)
	for _, l := range all {
		if l.proto == "tcp" && l.name == "sshd" && !l.local() && l.port != transfer {
			out = append(out, l.port)
		}
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) == 0 {
		return nil, NoSSH
	}
	return out, nil
}

type socket struct {
	proto, host, name string
	port              int
}

func (l socket) local() bool {
	host, zone, _ := strings.Cut(l.host, "%")
	a, err := netip.ParseAddr(host)
	return zone == "lo" || err == nil && a.Unmap().IsLoopback()
}

// hostPort splits what ss prints, such as [::]:22, *:80 and 127.0.0.53%lo:53.
func hostPort(s string) (string, int) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		port, _ := strconv.Atoi(s)
		return "", port
	}
	port, _ := strconv.Atoi(s[i+1:])
	return strings.NewReplacer("[", "", "]", "").Replace(s[:i]), port
}

func (s Service) sockets(ctx context.Context) (out []socket, err error) {
	text, err := s.call(ctx, ss, "-H", "-tulnp")
	if err != nil {
		return nil, errors.Join(Broken, err)
	}
	for in := bufio.NewScanner(bytes.NewReader(text)); in.Scan(); {
		f := strings.Fields(in.Text())
		if len(f) < 6 {
			continue
		}
		l := socket{proto: f[0]}
		l.host, l.port = hostPort(f[4])
		if _, rest, ok := strings.Cut(in.Text(), `users:(("`); ok {
			l.name, _, _ = strings.Cut(rest, `"`)
		}
		if l.port > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// listeners leaves out what stays reachable anyway: this server itself, the
// ports that stay open, and ports of containers, which Docker opens past UFW.
func (s Service) listeners(ctx context.Context, ssh []int) ([]Listener, error) {
	all, err := s.sockets(ctx)
	if err != nil {
		return nil, err
	}
	transfer := s.transfer(ctx)
	slices.SortStableFunc(all, func(a, b socket) int { return cmp.Or(a.port-b.port, cmp.Compare(a.proto, b.proto)) })
	var out []Listener
	for _, l := range all {
		open := slices.Contains(web, l.port) || l.proto == "tcp" && (l.port == transfer || slices.Contains(ssh, l.port))
		// UFW always lets answers to DHCP and the two local discovery services in.
		always := l.proto == "udp" && slices.Contains([]int{68, 546, 1900, 5353}, l.port)
		if l.local() || open || always || l.name == "docker-proxy" {
			continue
		}
		item := Listener{Name: cmp.Or(l.name, "Unknown"), Port: strconv.Itoa(l.port)}
		if l.proto == "udp" {
			item.Port += "/udp"
		}
		if !slices.ContainsFunc(out, func(x Listener) bool { return x.Port == item.Port }) {
			out = append(out, item)
		}
	}
	return out, nil
}

// peers are the SSH connections from outside, as address and port.
func (s Service) peers(ctx context.Context, ssh []int) ([]netip.AddrPort, error) {
	text, err := s.call(ctx, ss, "-H", "-tn")
	if err != nil {
		return nil, errors.Join(Broken, err)
	}
	var out []netip.AddrPort
	for line := range strings.Lines(string(text)) {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "ESTAB" {
			continue
		}
		_, port := hostPort(f[3])
		if !slices.Contains(ssh, port) {
			continue
		}
		host, from := hostPort(f[4])
		a, e := netip.ParseAddr(host)
		if e != nil {
			continue
		}
		if a = a.Unmap().WithZone(""); !a.IsLoopback() {
			out = append(out, netip.AddrPortFrom(a, uint16(from)))
		}
	}
	return out, nil
}
