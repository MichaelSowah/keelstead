// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package ufwtest plays UFW 0.36 of Ubuntu 24.04 and the parts of systemd and
// ss beside it, for tests. It keeps its rules in the same files as UFW, and
// apart from them what the running server uses. docs/SECURITY.md lists what it
// takes for granted and a real server has to show.
package ufwtest

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type rule struct {
	action, proto, dport, dst, sport, src, app, way, comment string
}

func (r rule) same(o rule) bool {
	r.action, o.action, r.comment, o.comment = "", "", "", ""
	return r == o
}

// Server is one Ubuntu server.
type Server struct {
	t    testing.TB
	Root string
	mu   sync.Mutex
	// What the kernel uses now, which a start of the server loses.
	on     bool
	policy string
	live   [2][]rule

	// Sockets and Connections are the answers of ss.
	Sockets, Connections []string
	// Active are the units that run, and Installed those systemd knows.
	Active, Installed map[string]bool
	Enabled           map[string]bool
	timer             float64
	up                float64
	boots             int
	// Before runs ahead of each command and can refuse it.
	Before func(program string, args []string) error
	Calls  []string
}

const (
	service = "keelstead-firewall-undo.service"
	timer   = "keelstead-firewall-undo.timer"
)

// New is a server as Ubuntu installs it: UFW is there and off.
func New(t testing.TB) *Server {
	s := &Server{t: t, Root: t.TempDir(), Active: map[string]bool{"ssh.socket": true}, Enabled: map[string]bool{},
		Installed: map[string]bool{service: true, timer: true}, up: 100, boots: 1, policy: "ACCEPT",
		Sockets: []string{
			`udp   UNCONN 0 0 127.0.0.53%lo:53 0.0.0.0:* users:(("systemd-resolve",pid=600,fd=13))`,
			`udp   UNCONN 0 0 10.0.0.4%eth0:68 0.0.0.0:* users:(("systemd-network",pid=590,fd=18))`,
			`udp   UNCONN 0 0 *:443 *:* users:(("caddy",pid=700,fd=9))`,
			`tcp   LISTEN 0 4096 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=800,fd=3),("systemd",pid=1,fd=90))`,
			`tcp   LISTEN 0 4096 [::]:22 [::]:* users:(("sshd",pid=800,fd=4),("systemd",pid=1,fd=91))`,
			`tcp   LISTEN 0 4096 *:80 *:* users:(("caddy",pid=700,fd=7))`,
			`tcp   LISTEN 0 4096 *:443 *:* users:(("caddy",pid=700,fd=8))`,
			`tcp   LISTEN 0 4096 127.0.0.1:20001 0.0.0.0:* users:(("docker-proxy",pid=900,fd=4))`,
		}}
	for _, dir := range []string{"usr/sbin", "etc/ufw", "etc/default", "proc/sys/net/ipv6", "proc/sys/kernel/random"} {
		s.must(os.MkdirAll(filepath.Join(s.Root, dir), 0755))
	}
	s.put("usr/sbin/ufw", "")
	s.put("etc/default/ufw", "# /etc/default/ufw\nIPV6=yes\nDEFAULT_INPUT_POLICY=\"DROP\"\nDEFAULT_OUTPUT_POLICY=\"ACCEPT\"\nDEFAULT_FORWARD_POLICY=\"DROP\"\n")
	s.put("etc/ufw/ufw.conf", "ENABLED=no\nLOGLEVEL=low\n")
	s.save([2][]rule{})
	s.clock()
	return s
}

func (s *Server) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}
func (s *Server) put(name, text string) {
	s.must(os.WriteFile(filepath.Join(s.Root, name), []byte(text), 0640))
}
func (s *Server) get(name string) string {
	b, err := os.ReadFile(filepath.Join(s.Root, name))
	s.must(err)
	return string(b)
}
func (s *Server) clock() {
	s.put("proc/uptime", fmt.Sprintf("%.2f 1.00\n", s.up))
	s.put("proc/sys/kernel/random/boot_id", fmt.Sprintf("00000000-0000-4000-8000-%012d\n", s.boots))
}

var files = [2]string{"etc/ufw/user.rules", "etc/ufw/user6.rules"}
var all = [2]string{"0.0.0.0/0", "::/0"}

func (s *Server) save(list [2][]rule) {
	for i, name := range files {
		var b strings.Builder
		b.WriteString("*filter\n:ufw-user-input - [0:0]\n### RULES ###\n")
		for _, r := range list[i] {
			fmt.Fprintf(&b, "\n### tuple ### %s %s %s %s %s %s ", r.action, r.proto, r.dport, r.dst, r.sport, r.src)
			if r.app != "" {
				fmt.Fprintf(&b, "%s - ", strings.ReplaceAll(r.app, " ", "%20"))
			}
			b.WriteString(r.way)
			if r.comment != "" {
				b.WriteString(" comment=" + hex.EncodeToString([]byte(r.comment)))
			}
			fmt.Fprintf(&b, "\n-A ufw-user-input -p %s --dport %s -s %s -j %s\n", r.proto, r.dport, r.src, r.action)
		}
		b.WriteString("\n### END RULES ###\nCOMMIT\n")
		s.put(name, b.String())
	}
}

func (s *Server) load() (out [2][]rule) {
	for i, name := range files {
		for line := range strings.Lines(s.get(name)) {
			f := strings.Fields(line)
			if len(f) < 9 || f[1] != "tuple" {
				continue
			}
			r := rule{action: f[3], proto: f[4], dport: f[5], dst: f[6], sport: f[7], src: f[8]}
			rest := f[9:]
			if text, ok := strings.CutPrefix(rest[len(rest)-1], "comment="); ok {
				b, _ := hex.DecodeString(text)
				r.comment, rest = string(b), rest[:len(rest)-1]
			}
			if len(rest) == 3 {
				r.app = strings.ReplaceAll(rest[0], "%20", " ")
			}
			r.way = rest[len(rest)-1]
			out[i] = append(out[i], r)
		}
	}
	return
}

func (s *Server) set(file, key, value string) {
	s.put(file, regexp.MustCompile(`(?m)^`+key+`=.*$`).ReplaceAllString(s.get(file), key+"="+value))
}
func (s *Server) has(file, line string) bool {
	return slices.Contains(strings.Split(s.get(file), "\n"), line)
}

// start is what ufw does with its files: at the start of the server, when it
// is turned on, and after each change while it is on.
func (s *Server) start() {
	s.on = s.has("etc/ufw/ufw.conf", "ENABLED=yes")
	s.policy, s.live = "ACCEPT", [2][]rule{}
	if s.on {
		_, rest, _ := strings.Cut(s.get("etc/default/ufw"), "DEFAULT_INPUT_POLICY=\"")
		s.policy, _, _ = strings.Cut(rest, "\"")
		s.live = s.load()
		if !s.has("etc/default/ufw", "IPV6=yes") {
			s.live[1] = nil
		}
	}
}

// Run plays one program with its arguments.
func (s *Server) Run(_ context.Context, program string, args ...string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, filepath.Base(program)+" "+strings.Join(args, " "))
	if s.Before != nil {
		if err := s.Before(program, args); err != nil {
			return nil, err
		}
	}
	switch program {
	case "/usr/sbin/ufw":
		out, err := s.ufw(args)
		return []byte(out), err
	case "/usr/bin/systemctl":
		return s.systemctl(args)
	case "/usr/bin/ss":
		if slices.Contains(args, "-tulnp") {
			return []byte(strings.Join(s.Sockets, "\n") + "\n"), nil
		}
		return []byte(strings.Join(s.Connections, "\n") + "\n"), nil
	}
	return nil, fmt.Errorf("the server has no %s", program)
}

// UFW is somebody at the terminal.
func (s *Server) UFW(args ...string) string {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	out, err := s.ufw(args)
	s.must(err)
	return out
}

func (s *Server) ufw(args []string) (string, error) {
	force := len(args) > 0 && args[0] == "--force"
	if force {
		args = args[1:]
	}
	if len(args) == 0 {
		return "", errors.New("ERROR: not enough args")
	}
	switch args[0] {
	case "status":
		return s.status(args[1:]), nil
	case "show":
		return s.added(), nil
	case "enable", "disable":
		if args[0] == "enable" && !force {
			return "", errors.New("Command may disrupt existing ssh connections. Proceed with operation (y|n)? Aborted")
		}
		s.set("etc/ufw/ufw.conf", "ENABLED", map[bool]string{true: "yes", false: "no"}[args[0] == "enable"])
		s.start()
		return "Firewall changed\n", nil
	case "reload":
		if s.on {
			s.start()
		}
		return "Firewall reloaded\n", nil
	case "default":
		return s.defaults(args[1:])
	}
	return s.edit(args, force)
}

func (s *Server) defaults(args []string) (string, error) {
	value := map[string]string{"allow": "ACCEPT", "deny": "DROP", "reject": "REJECT"}[args[0]]
	key := map[string]string{"incoming": "DEFAULT_INPUT_POLICY", "outgoing": "DEFAULT_OUTPUT_POLICY"}["incoming"]
	if len(args) == 2 {
		key = map[string]string{"incoming": "DEFAULT_INPUT_POLICY", "outgoing": "DEFAULT_OUTPUT_POLICY"}[args[1]]
	}
	if value == "" || key == "" {
		return "", errors.New("ERROR: Invalid syntax")
	}
	s.set("etc/default/ufw", key, `"`+value+`"`)
	if s.on {
		s.start()
	}
	return "Default policy changed\n", nil
}

func (s *Server) edit(args []string, force bool) (string, error) {
	remove, position := args[0] == "delete", 0
	if remove {
		args = args[1:]
		if n, err := strconv.Atoi(args[0]); err == nil {
			return s.number(n, force)
		}
	}
	if args[0] == "insert" {
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 {
			return "", fmt.Errorf("ERROR: Invalid position '%s'", args[1])
		}
		position, args = n, args[2:]
	}
	rules, err := s.parse(args)
	if err != nil {
		return "", err
	}
	list := s.load()
	if !s.has("etc/default/ufw", "IPV6=yes") {
		if rules[0] == nil {
			return "", errors.New("ERROR: IPv6 support not enabled")
		}
		rules[1] = nil
	}
	four := len(list[0])
	for i, r := range rules {
		if r == nil {
			continue
		}
		at := slices.IndexFunc(list[i], func(x rule) bool { return x.same(*r) })
		switch {
		case remove:
			// The comment does not count, but the action does.
			if at < 0 || list[i][at].action != r.action {
				return "Could not delete non-existent rule\n", nil
			}
			list[i] = slices.Delete(list[i], at, at+1)
		case at >= 0 && position > 0:
			return "Skipping inserting existing rule\n", nil
		case at >= 0:
			list[i][at] = *r
		case position > 0:
			n := position
			if i == 1 && rules[0] == nil {
				n -= four
			}
			if n < 1 || n > len(list[i]) {
				return "", fmt.Errorf("ERROR: Invalid position '%d'", position)
			}
			list[i] = slices.Insert(list[i], n-1, *r)
		default:
			list[i] = append(list[i], *r)
		}
	}
	s.save(list)
	if s.on {
		s.start()
	}
	return "Rule changed\n", nil
}

func (s *Server) number(n int, force bool) (string, error) {
	if !force {
		return "", errors.New("Proceed with operation (y|n)? Aborted")
	}
	list := s.load()
	i := 0
	if n > len(list[0]) {
		i, n = 1, n-len(list[0])
	}
	if n < 1 || n > len(list[i]) {
		return "", fmt.Errorf("ERROR: Could not find rule '%d'", n)
	}
	list[i] = slices.Delete(list[i], n-1, n)
	s.save(list)
	if s.on {
		s.start()
	}
	return "Rule deleted\n", nil
}

var simple = regexp.MustCompile(`^([0-9:,]+)(?:/(tcp|udp))?$`)

// parse knows the two forms of a rule: 22/tcp, and the words of the full one.
func (s *Server) parse(args []string) (out [2]*rule, err error) {
	bad := func(why string) ([2]*rule, error) { return out, errors.New("ERROR: " + why) }
	if !slices.Contains([]string{"allow", "deny", "reject", "limit"}, args[0]) || len(args) < 2 {
		return bad("Invalid syntax")
	}
	r := rule{action: args[0], proto: "any", dport: "any", sport: "any", way: "in"}
	args = args[1:]
	if i := slices.Index(args, "comment"); i >= 0 {
		if len(args) != i+2 {
			return bad("Invalid syntax")
		}
		if r.comment = args[i+1]; strings.Contains(r.comment, "'") {
			return bad("Comment may not contain \"'\"")
		}
		args = args[:i]
	}
	if args[0] == "in" || args[0] == "out" {
		r.way, args = args[0], args[1:]
		if len(args) > 1 && args[0] == "on" {
			r.way, args = r.way+"_"+args[1], args[2:]
		}
	}
	if len(args) > 0 && (args[0] == "log" || args[0] == "log-all") {
		r.action, args = r.action+"_"+args[0], args[1:]
	}
	if len(args) == 1 {
		if m := simple.FindStringSubmatch(args[0]); m != nil {
			r.dport = m[1]
			if m[2] != "" {
				r.proto = m[2]
			}
		} else if args[0] == "OpenSSH" {
			r.app, r.dport, r.proto = "OpenSSH", "22", "tcp"
		} else {
			return bad("Could not find a profile matching '" + args[0] + "'")
		}
		args = nil
	}
	family, last := -1, ""
	for i := 0; i < len(args); i += 2 {
		if i+1 == len(args) {
			return bad("Wrong number of arguments")
		}
		value := args[i+1]
		switch args[i] {
		case "proto":
			r.proto = value
		case "from", "to":
			last = args[i]
			if value == "any" {
				continue
			}
			p, e := netip.ParsePrefix(value)
			if a, f := netip.ParseAddr(value); f == nil {
				p, e = netip.PrefixFrom(a, a.BitLen()), nil
			}
			if e != nil {
				return bad("Bad address")
			}
			of := map[bool]int{true: 0, false: 1}[p.Addr().Is4()]
			if family >= 0 && family != of {
				return bad("Mixed IP versions for 'from' and 'to'")
			}
			family = of
			text := p.Masked().String()
			if p.IsSingleIP() {
				text = p.Addr().String()
			}
			if last == "from" {
				r.src = text
			} else {
				r.dst = text
			}
		case "port":
			if last == "from" {
				r.sport = value
			} else {
				r.dport = value
			}
		default:
			return bad("Invalid token '" + args[i] + "'")
		}
	}
	if strings.ContainsAny(r.dport, ":,") && r.proto == "any" {
		return bad("Must specify 'tcp' or 'udp' with multiple ports")
	}
	for i := range out {
		if family >= 0 && family != i {
			continue
		}
		one := r
		if one.src == "" {
			one.src = all[i]
		}
		if one.dst == "" {
			one.dst = all[i]
		}
		out[i] = &one
	}
	return out, nil
}

func (r rule) line(v6 bool) string {
	to, from, more := r.dport, "Anywhere", ""
	if r.proto != "any" {
		to += "/" + r.proto
	}
	if v6 {
		to, from = to+" (v6)", "Anywhere (v6)"
	}
	if r.src != all[0] && r.src != all[1] {
		from = r.src
	}
	if r.comment != "" {
		more = " # " + r.comment
	}
	return fmt.Sprintf("%-26s %-11s %s%s", to, strings.ToUpper(r.action)+" "+strings.ToUpper(r.way), from, more)
}

func (s *Server) status(args []string) string {
	if !s.on {
		return "Status: inactive\n"
	}
	var b strings.Builder
	b.WriteString("Status: active\n")
	if slices.Contains(args, "verbose") {
		b.WriteString("Logging: on (low)\nDefault: " + map[string]string{"DROP": "deny", "REJECT": "reject", "ACCEPT": "allow"}[s.policy] + " (incoming), allow (outgoing), disabled (routed)\nNew profiles: skip\n")
	}
	b.WriteString("\n     To                         Action      From\n     --                         ------      ----\n")
	n := 0
	for i, list := range s.live {
		for _, r := range list {
			if n++; slices.Contains(args, "numbered") {
				fmt.Fprintf(&b, "[%2d] ", n)
			}
			b.WriteString(r.line(i == 1) + "\n")
		}
	}
	return b.String()
}

// added joins the two families, as the real command does.
func (s *Server) added() string {
	out := []string{"Added user rules (see 'ufw status' for running firewall):"}
	for _, list := range s.load() {
		for _, r := range list {
			line := "ufw " + r.action + " " + r.dport
			if r.proto != "any" {
				line += "/" + r.proto
			}
			if r.src != all[0] && r.src != all[1] {
				line = fmt.Sprintf("ufw %s from %s to any port %s proto %s", r.action, r.src, r.dport, r.proto)
			}
			if r.comment != "" {
				line += " comment '" + r.comment + "'"
			}
			if !slices.Contains(out, line) {
				out = append(out, line)
			}
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func (s *Server) systemctl(args []string) ([]byte, error) {
	unit := args[len(args)-1]
	switch args[0] {
	case "is-active":
		var b strings.Builder
		for _, u := range args[1:] {
			b.WriteString(map[bool]string{true: "active", false: "inactive"}[s.Active[u]] + "\n")
		}
		return []byte(b.String()), nil
	case "show":
		if s.Active[unit] {
			return []byte("Listen=0.0.0.0:22 (Stream)\nListen=[::]:22 (Stream)\nActiveState=active\n"), nil
		}
		return []byte("ActiveState=inactive\n"), nil
	case "enable", "restart", "stop":
		if !s.Installed[unit] {
			return nil, fmt.Errorf("Unit %s not found", unit)
		}
		if args[0] == "enable" {
			s.Enabled[unit] = true
		} else if s.Active[unit] = args[0] == "restart"; unit == timer && s.Active[unit] {
			s.timer = s.up
		}
		return nil, nil
	}
	return nil, fmt.Errorf("systemctl %s is not part of the stand-in", args[0])
}

// Wait lets time pass. undo is the program of the packaged service.
func (s *Server) Wait(seconds float64, undo func() error) {
	s.t.Helper()
	s.mu.Lock()
	s.up += seconds
	s.clock()
	due := s.Active[timer] && s.up-s.timer >= 120
	s.mu.Unlock()
	if due {
		s.must(undo())
	}
}

// Restart starts the server again: nothing but the disk is left.
func (s *Server) Restart(undo func() error) {
	s.t.Helper()
	s.mu.Lock()
	s.up, s.boots, s.Connections = 20, s.boots+1, nil
	s.clock()
	s.Active[timer] = false
	s.start()
	enabled := s.Enabled[service]
	s.mu.Unlock()
	if enabled {
		s.must(undo())
	}
}

// Lets says whether a new connection from outside comes in.
func (s *Server) Lets(from, proto string, port int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := netip.MustParseAddr(from)
	i := map[bool]int{true: 0, false: 1}[a.Is4()]
	for _, r := range s.live[i] {
		if r.way != "in" || r.proto != "any" && r.proto != proto {
			continue
		}
		p, err := netip.ParsePrefix(r.src)
		if one, e := netip.ParseAddr(r.src); e == nil {
			p, err = netip.PrefixFrom(one, one.BitLen()), nil
		}
		hit := r.dport == "any"
		for part := range strings.SplitSeq(r.dport, ",") {
			x, y, ranged := strings.Cut(part, ":")
			low, _ := strconv.Atoi(x)
			high, _ := strconv.Atoi(y)
			if !ranged {
				high = low
			}
			hit = hit || low <= port && port <= high
		}
		if err == nil && hit && p.Contains(a) {
			return strings.HasPrefix(r.action, "allow") || strings.HasPrefix(r.action, "limit")
		}
	}
	return s.policy == "ACCEPT"
}

// Connect adds a connection to the SSH port. An old one lives on whatever the
// rules say now.
func (s *Server) Connect(from string) bool {
	a := netip.MustParseAddrPort(from)
	if !s.Lets(a.Addr().String(), "tcp", 22) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Connections = append(s.Connections, "ESTAB 0 0 [::ffff:192.0.2.9]:22 "+from)
	return true
}
func (s *Server) Disconnect() { s.mu.Lock(); s.Connections = nil; s.mu.Unlock() }
