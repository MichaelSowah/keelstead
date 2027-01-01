// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/firewall/ufwtest"
)

type lab struct {
	*ufwtest.Server
	t testing.TB
	s Service
}

func newLab(t testing.TB) *lab {
	l := &lab{Server: ufwtest.New(t), t: t}
	l.s = Service{Root: l.Root, Run: l.Run, SSH: func(context.Context) ([]int, error) { return []int{22}, nil }}
	return l
}
func (l *lab) undone() bool { _, ok := l.s.Undone(); return ok }
func (l *lab) undo() error  { return l.s.Undo(context.Background()) }
func (l *lab) change(e Edit, want error) bool {
	l.t.Helper()
	waits, err := l.s.Change(context.Background(), e)
	if !errors.Is(err, want) || want == nil && err != nil {
		l.t.Fatalf("%+v: want %v, got %v", e, want, err)
	}
	return waits
}
func (l *lab) look() View {
	l.t.Helper()
	v, err := l.s.Look(context.Background())
	if err != nil {
		l.t.Fatal(err)
	}
	return v
}
func (l *lab) settle(keep bool, want error) {
	l.t.Helper()
	if err := l.s.Settle(context.Background(), keep); !errors.Is(err, want) || want == nil && err != nil {
		l.t.Fatalf("settle %v: want %v, got %v", keep, want, err)
	}
}

// on is a firewall that is on and kept, with the calls of that forgotten.
func (l *lab) on() {
	l.t.Helper()
	if !l.change(Edit{Action: "on"}, nil) {
		l.t.Fatal("turning on does not wait")
	}
	l.settle(true, nil)
	l.Calls = nil
}
func (l *lab) rule(name string) Rule {
	l.t.Helper()
	for _, r := range l.look().Rules {
		if r.Name == name {
			return r
		}
	}
	l.t.Fatalf("no rule %s in %+v", name, l.look().Rules)
	return Rule{}
}
func (l *lab) lets(from, proto string, port int, want bool) {
	l.t.Helper()
	if l.Lets(from, proto, port) != want {
		l.t.Fatalf("%s to %d/%s: want %v\n%s", from, port, proto, want, l.UFW("status", "numbered"))
	}
}

const home, away, six = "203.0.113.7", "198.51.100.9", "2001:db8::7"

func allow(name, port string) Rule {
	return Rule{Name: name, Port: port, Protocol: "TCP", Family: "Both", Action: "Allow"}
}

func TestTurnOn(t *testing.T) {
	l := newLab(t)
	l.Sockets = append(l.Sockets, `tcp LISTEN 0 511 0.0.0.0:3000 0.0.0.0:* users:(("node",pid=5,fd=3))`,
		`tcp LISTEN 0 511 [::]:3000 [::]:* users:(("node",pid=5,fd=4))`, `udp UNCONN 0 0 0.0.0.0:51820 0.0.0.0:*`,
		`tcp LISTEN 0 128 0.0.0.0:2222 0.0.0.0:* users:(("sshd",pid=6,fd=3))`, `tcp LISTEN 0 4096 0.0.0.0:8081 0.0.0.0:* users:(("docker-proxy",pid=7,fd=4))`)
	l.s.Transfer = func(context.Context) int { return 2222 }
	v := l.look()
	if v.On || v.Transfer != 2222 || !slices.Equal(v.SSH, []int{22}) || !slices.Equal(v.Listeners, []Listener{{"node", "3000"}, {"Unknown", "51820/udp"}}) {
		t.Fatalf("%+v", v)
	}
	l.change(Edit{Action: "on", Allowed: []string{"3001"}}, Changed)
	l.lets(home, "tcp", 9999, true)
	l.Calls = nil
	if !l.change(Edit{Action: "on", Allowed: []string{"51820/udp"}}, nil) {
		t.Fatal("no question")
	}
	for _, from := range []string{home, six} {
		for _, port := range []int{22, 80, 443, 2222} {
			l.lets(from, "tcp", port, true)
		}
		l.lets(from, "udp", 443, true)
		l.lets(from, "udp", 51820, true)
		l.lets(from, "tcp", 3000, false)
	}
	// The timer runs before UFW hears of anything, and UFW is turned on last.
	timer := slices.Index(l.Calls, "systemctl restart "+undoTimer)
	first := slices.IndexFunc(l.Calls, func(c string) bool { return strings.HasPrefix(c, "ufw allow") })
	last := slices.Index(l.Calls, "ufw --force enable")
	if timer < 0 || first < timer || last < first || strings.Contains(strings.Join(l.Calls[last+1:], "\n"), "ufw allow") {
		t.Fatal(strings.Join(l.Calls, "\n"))
	}
	// Docker's rules go with nftables.service or a reset, so neither is used.
	for _, c := range l.Calls {
		if strings.Contains(c, "reset") || strings.Contains(c, "nft") || strings.Contains(c, "iptables") || strings.Contains(c, "docker") {
			if !strings.Contains(c, "is-active") {
				t.Fatal(c)
			}
		}
	}
	if v = l.look(); !v.On || !v.Waiting || v.Left != Wait || len(v.Listeners) > 0 {
		t.Fatalf("%+v", v)
	}
	l.change(Edit{Action: "off"}, Waiting)
	l.settle(true, nil)
	l.settle(true, Gone)
	l.Wait(500, l.undo)
	if v = l.look(); !v.On || v.Waiting {
		t.Fatalf("%+v", v)
	}
	if l.change(Edit{Action: "off"}, nil) {
		t.Fatal("off asks")
	}
	l.lets(home, "tcp", 3000, true)
}

// Somebody's own rules decide before the ones that turning on would add.
func TestTurnOnKeepsOwnRules(t *testing.T) {
	l := newLab(t)
	l.UFW("limit", "22/tcp")
	l.UFW("allow", "from", home, "to", "any", "port", "443", "proto", "tcp")
	l.Connect(away + ":5000")
	l.on()
	names := []string{}
	for _, r := range l.look().Rules {
		names = append(names, r.Name+" "+r.Family)
	}
	if !slices.Equal(names, []string{"ufw limit Both", "ufw allow IPv4", "HTTP Both", "HTTP/3 Both", "HTTPS IPv6"}) {
		t.Fatal(names)
	}
	l.lets(away, "tcp", 443, false)
}

// A rule for every port of one interface or one address says nothing about the
// ports that the page promises to keep open.
func TestTurnOnBesideGeneralRules(t *testing.T) {
	for _, own := range [][]string{{"allow", "in", "on", "lo"}, {"allow", "in", "on", "tailscale0"}, {"allow", "from", home}, {"limit", "from", home}} {
		l := newLab(t)
		l.UFW(own...)
		l.on()
		for _, from := range []string{away, six} {
			for _, port := range []int{22, 80, 443} {
				l.lets(from, "tcp", port, true)
			}
			l.lets(from, "udp", 443, true)
			l.lets(from, "tcp", 3000, false)
		}
	}
	// This one opens everything, so nothing is missing.
	l := newLab(t)
	l.UFW("allow", "from", "any")
	l.on()
	if rules := l.look().Rules; len(rules) != 1 {
		t.Fatalf("%+v", rules)
	}
	l.lets(away, "tcp", 443, true)
}

// Rules for the way out, or against one address, do not open a port.
func TestTurnOnBesideOtherRules(t *testing.T) {
	l := newLab(t)
	l.UFW("allow", "out", "22/tcp")
	l.UFW("deny", "from", away, "to", "any", "port", "443", "proto", "tcp")
	l.on()
	l.lets(home, "tcp", 22, true)
	l.lets(home, "tcp", 443, true)
	l.lets(away, "tcp", 443, false)
}

func TestNotReady(t *testing.T) {
	l := newLab(t)
	must(t, os.Remove(filepath.Join(l.Root, "usr/sbin/ufw")))
	look := func(want error) {
		t.Helper()
		if _, err := l.s.Look(t.Context()); !errors.Is(err, want) {
			t.Fatal(err)
		}
		l.change(Edit{Action: "on"}, want)
	}
	look(Missing)
	l = newLab(t)
	l.Active["firewalld.service"] = true
	look(Other)
	l = newLab(t)
	l.Before = func(program string, args []string) error {
		if program == ufw {
			return errors.New("ERROR: problem running iptables: Permission denied (you must be root)")
		}
		return nil
	}
	look(Broken)

	l = newLab(t)
	l.Installed = map[string]bool{}
	l.change(Edit{Action: "on"}, Units)
	l = newLab(t)
	l.s.SSH = func(context.Context) ([]int, error) { return nil, errors.New("no sshd") }
	l.Active, l.Sockets = map[string]bool{}, nil
	l.change(Edit{Action: "on"}, NoSSH)
	l = newLab(t)
	settings := filepath.Join(l.Root, "etc/default/ufw")
	b, _ := os.ReadFile(settings)
	must(t, os.WriteFile(settings, []byte(strings.Replace(string(b), "IPV6=yes", "IPV6=no", 1)), 0600))
	l.change(Edit{Action: "on"}, IPv6Off)
	l.change(Edit{Action: "add", Rule: allow("x", "81")}, IPv6Off)
	for _, c := range l.Calls {
		if strings.HasPrefix(c, "ufw ") && c != "ufw status" {
			t.Fatal(c)
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRulesAddEditRemove(t *testing.T) {
	l := newLab(t)
	l.on()
	add := func(r Rule) bool { t.Helper(); return l.change(Edit{Action: "add", Rule: r}, nil) }
	if add(allow("Games", "8000-8010")) {
		t.Fatal("an opened port asks")
	}
	l.lets(six, "tcp", 8005, true)
	l.change(Edit{Action: "add", Rule: allow("Other", "8000-8010")}, Exists)
	// An exception goes before the rule it is made from.
	deny := Rule{Name: "Not you", Port: "8005", Protocol: "TCP", Family: "Both", Source: home, Action: "Deny"}
	if add(deny) {
		t.Fatal("a port of an application asks")
	}
	l.lets(home, "tcp", 8005, false)
	l.lets(away, "tcp", 8005, true)
	r := l.rule("Not you")
	if r.Family != "IPv4" || r.Source != home || r.Port != "8005" || r.Terminal || r.ReadOnly {
		t.Fatalf("%+v", r)
	}
	r.Source = "2001:DB8:0::/48"
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, Family)
	r.Family = "Both"
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil)
	l.lets(home, "tcp", 8005, true)
	l.lets(six, "tcp", 8005, false)
	if r = l.rule("Not you"); r.Family != "IPv6" || r.Source != "2001:db8::/48" {
		t.Fatalf("%+v", r)
	}
	// The name and the action change where the rule stands.
	r.Name, r.Action = "You", "Allow"
	l.Calls = nil
	old := r.ID
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil)
	if strings.Contains(strings.Join(l.Calls, "\n"), "delete") {
		t.Fatal(l.Calls)
	}
	l.change(Edit{Action: "remove", ID: old}, Changed)
	l.change(Edit{Action: "remove", ID: l.rule("You").ID}, nil)
	l.change(Edit{Action: "remove", ID: l.rule("Games").ID}, nil)
	l.lets(away, "tcp", 8005, false)
	if n := len(l.look().Rules); n != 4 {
		t.Fatal(n)
	}
}

func TestRuleInput(t *testing.T) {
	l := newLab(t)
	for _, c := range []struct {
		change func(*Rule)
		want   error
	}{
		{func(r *Rule) { r.Name = " " }, Name}, {func(r *Rule) { r.Name = "it's" }, Name}, {func(r *Rule) { r.Name = "a\nb" }, Name},
		{func(r *Rule) { r.Name = strings.Repeat("a", 65) }, Name},
		{func(r *Rule) { r.Port = "0" }, Invalid}, {func(r *Rule) { r.Port = "65536" }, Invalid}, {func(r *Rule) { r.Port = "90-80" }, Invalid},
		{func(r *Rule) { r.Port = "80,90" }, Invalid}, {func(r *Rule) { r.Port = "" }, Invalid}, {func(r *Rule) { r.Port = "+80" }, Invalid},
		{func(r *Rule) { r.Protocol = "any" }, Invalid}, {func(r *Rule) { r.Action = "Reject" }, Invalid}, {func(r *Rule) { r.Family = "" }, Invalid},
		{func(r *Rule) { r.Source = "example.test" }, Invalid}, {func(r *Rule) { r.Source = "--force" }, Invalid}, {func(r *Rule) { r.Source = "fe80::1%eth0" }, Invalid},
		{func(r *Rule) { r.Source = "::ffff:1.2.3.4" }, Invalid}, {func(r *Rule) { r.Source, r.Family = home, "IPv6" }, Family},
	} {
		r := allow("x", "81")
		c.change(&r)
		l.change(Edit{Action: "add", Rule: r}, c.want)
	}
	l.change(Edit{Action: "reset"}, Invalid)
	for _, c := range l.Calls {
		if strings.HasPrefix(c, "ufw ") && c != "ufw status" {
			t.Fatal(c)
		}
	}
	// What arrives in another form is written in one.
	r := allow("x", "0081-81")
	r.Source = "10.1.2.3/8"
	l.change(Edit{Action: "add", Rule: r}, nil)
	if !slices.Contains(l.Calls, "ufw allow proto tcp from 10.0.0.0/8 to 0.0.0.0/0 port 81 comment keelstead: x") {
		t.Fatal(l.Calls)
	}
}

// Every rule from the terminal is shown, and what the page cannot write again
// stays as it is through each change.
func TestTerminalRules(t *testing.T) {
	l := newLab(t)
	l.on()
	for _, args := range [][]string{
		{"allow", "OpenSSH"}, {"limit", "2022/tcp"}, {"allow", "in", "on", "eth1", "to", "any", "port", "5432", "proto", "tcp"},
		{"allow", "53"}, {"reject", "from", "192.0.2.0/24", "to", "any", "port", "25", "proto", "tcp"}, {"allow", "80,443/tcp"},
		{"deny", "log", "23/tcp"}, {"allow", "out", "123/udp"}, {"allow", "9000/tcp", "comment", "Mine"},
	} {
		l.UFW(args...)
	}
	show := map[string]string{}
	for _, r := range l.look().Rules[4:] {
		if !r.Terminal || r.ReadOnly != (r.Name != "Mine") {
			t.Fatalf("%+v", r)
		}
		show[r.Port] = strings.Join([]string{r.Name, r.Protocol, r.Family, r.Action, r.Source}, ",")
	}
	want := map[string]string{"22": "ufw allow,TCP,Both,Allow,", "2022": "ufw limit,TCP,Both,Limit,", "5432": "ufw allow,TCP,Both,Allow in on eth1,",
		"53": "ufw allow,Any,Both,Allow,", "25": "ufw reject,TCP,IPv4,Reject,192.0.2.0/24", "80,443": "ufw allow,TCP,Both,Allow,",
		"23": "ufw deny,TCP,Both,Deny with log,", "123": "ufw allow,UDP,Both,Allow out,", "9000": "Mine,TCP,Both,Allow,"}
	for port, text := range want {
		if show[port] != text {
			t.Errorf("%s: %q, want %q", port, show[port], text)
		}
	}
	if len(show) != len(want) {
		t.Fatal(show)
	}
	before := l.UFW("show", "added")
	l.change(Edit{Action: "remove", ID: l.rule("ufw limit").ID}, Invalid)
	l.change(Edit{Action: "add", Rule: allow("x", "81")}, nil)
	l.change(Edit{Action: "remove", ID: l.rule("x").ID}, nil)
	if after := l.UFW("show", "added"); after != before {
		t.Fatalf("%s\n%s", before, after)
	}
	l.change(Edit{Action: "remove", ID: l.rule("Mine").ID}, nil)
	if want := strings.Replace(before, "ufw allow 9000/tcp comment 'Mine'\n", "", 1); l.UFW("show", "added") != want {
		t.Fatal(l.UFW("show", "added"))
	}
}

func TestWhatCouldClose(t *testing.T) {
	sourced := func(r Rule, source string) Rule { r.Source = source; return r }
	denied := func(r Rule) Rule { r.Action = "Deny"; return r }
	udp := func(r Rule) Rule { r.Protocol = "UDP"; return r }
	for _, c := range []struct {
		name, action, rule string
		next               Rule
		want               bool
	}{
		{"another port opens", "add", "", allow("x", "81"), false},
		{"another port closes", "add", "", denied(allow("x", "81")), false},
		{"SSH for one address closes", "add", "", sourced(denied(allow("x", "22")), home), true},
		{"a range with 443 closes", "add", "", denied(allow("x", "440-450")), true},
		{"443 over UDP closes", "add", "", denied(udp(allow("x", "440-450"))), false},
		{"SSH goes", "remove", "SSH", Rule{}, true},
		{"80 goes", "remove", "HTTP", Rule{}, true},
		{"HTTP/3 goes", "remove", "HTTP/3", Rule{}, false},
		{"only the name", "edit", "SSH", allow("Way in", "22"), false},
		{"SSH in a range", "edit", "SSH", allow("SSH", "20-30"), false},
		{"SSH from one address", "edit", "SSH", sourced(allow("SSH", "22"), home), true},
		{"SSH without IPv6", "edit", "SSH", Rule{Name: "SSH", Port: "22", Protocol: "TCP", Family: "IPv4", Action: "Allow"}, true},
		{"SSH is denied", "edit", "SSH", denied(allow("SSH", "22")), true},
		{"443 moves", "edit", "HTTPS", allow("HTTPS", "8443"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newLab(t)
			l.on()
			e := Edit{Action: c.action, Rule: c.next}
			if c.rule != "" {
				e.ID = l.rule(c.rule).ID
			}
			if got := l.change(e, nil); got != c.want || l.look().Waiting != c.want {
				t.Fatalf("waits: %v", got)
			}
			if !c.want && slices.Contains(l.Calls, "systemctl restart "+undoTimer) {
				t.Fatal("timer")
			}
		})
	}
	// Beside a rule that blocks SSH for somebody, the order could matter.
	l := newLab(t)
	l.on()
	l.UFW("deny", "from", away, "to", "any", "port", "22")
	if r := l.rule("SSH"); !l.change(Edit{Action: "edit", ID: r.ID, Rule: allow("SSH", "20-30")}, nil) {
		t.Fatal("no question beside a block")
	}
	// While it is off, rules close nothing.
	l = newLab(t)
	if l.change(Edit{Action: "add", Rule: denied(allow("x", "22"))}, nil) {
		t.Fatal("waits while off")
	}
}

// A change over the connection that it closes: the old connection goes on, so
// the page still answers, and only a new one shows that there is a way in.
func TestChangeOverItsOwnConnection(t *testing.T) {
	l := newLab(t)
	l.on()
	if !l.Connect(home + ":5000") {
		t.Fatal("no connection")
	}
	before := l.UFW("show", "added")
	closeSSH := func() {
		t.Helper()
		r := l.rule("SSH")
		r.Source, r.Family = away, "IPv4"
		if !l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil) {
			t.Fatal("no question")
		}
		l.lets(home, "tcp", 22, false)
	}
	closeSSH()
	l.settle(true, Reconnect)
	if l.Connect(home + ":5001") {
		t.Fatal("came in")
	}
	// Somebody else who comes in is no proof for this address.
	l.Connect(away + ":7000")
	l.settle(true, Reconnect)
	l.Wait(119, l.undo)
	if !l.look().Waiting {
		t.Fatal("too early")
	}
	l.Wait(1, l.undo)
	l.lets(home, "tcp", 22, true)
	if after := l.UFW("show", "added"); after != before || l.look().Waiting || !l.undone() || l.undone() {
		t.Fatalf("%s\n%s", before, after)
	}
	l.settle(true, Gone)
	// Again, and now the person at the page takes it back.
	closeSSH()
	l.settle(false, nil)
	l.lets(home, "tcp", 22, true)
	if l.undone() || l.UFW("show", "added") != before {
		t.Fatal("not as before")
	}
	// A narrower rule that still has this address can be kept.
	r := l.rule("SSH")
	r.Source, r.Family = "203.0.113.0/24", "IPv4"
	l.Disconnect()
	l.Connect(home + ":5002")
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil)
	l.settle(true, nil)
	l.Wait(1000, l.undo)
	l.lets(home, "tcp", 22, true)
	l.lets(away, "tcp", 22, false)
}

// A rule that the page cannot judge needs a new connection, and then it is fine.
func TestKeepAfterReconnect(t *testing.T) {
	l := newLab(t)
	l.on()
	l.Connect(home + ":5000")
	l.change(Edit{Action: "remove", ID: l.rule("SSH").ID}, nil)
	l.settle(true, Reconnect)
	l.UFW("allow", "from", home, "to", "any", "port", "22")
	l.Connect(home + ":5001")
	l.settle(true, nil)
}

// A stranger who was connected already and is closed out now is no reason to
// take the change back. One that the rules let in is no proof either.
func TestKeepBesideStranger(t *testing.T) {
	l := newLab(t)
	l.on()
	l.Connect(home + ":5000")
	l.Connect(away + ":4000")
	r := l.rule("SSH")
	r.Source, r.Family = "203.0.113.0/24", "IPv4"
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil)
	l.settle(true, nil)
}

// The agent stops after the rules changed, but before it noted who was
// connected. The old connection still is no proof.
func TestKeepAfterAgentStopped(t *testing.T) {
	l := newLab(t)
	l.on()
	l.Connect(home + ":5000")
	r := l.rule("SSH")
	r.Source, r.Family = away, "IPv4"
	changed := false
	l.Before = func(program string, args []string) error {
		if filepath.Base(program) == "ufw" && args[0] != "status" && args[0] != "show" {
			changed = true
		}
		if changed && filepath.Base(program) == "ss" {
			panic("killed")
		}
		return nil
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = l.s.Change(t.Context(), Edit{Action: "edit", ID: r.ID, Rule: r})
		t.Fatal("goes on")
	}()
	l.Before = nil
	l.lets(home, "tcp", 22, false)
	l.settle(true, Reconnect)
}

// What somebody set for outgoing connections is not Keelstead's to open.
func TestTurnOnKeepsDefaults(t *testing.T) {
	l := newLab(t)
	l.UFW("default", "deny", "outgoing")
	l.UFW("default", "reject", "incoming")
	l.on()
	b, err := os.ReadFile(filepath.Join(l.Root, "etc/default/ufw"))
	must(t, err)
	if text := string(b); !strings.Contains(text, `DEFAULT_INPUT_POLICY="REJECT"`) || !strings.Contains(text, `DEFAULT_OUTPUT_POLICY="DROP"`) {
		t.Fatal(text)
	}
}

// Without an SSH service the firewall cannot be turned on, but still changed
// and turned off.
func TestWithoutSSHService(t *testing.T) {
	l := newLab(t)
	l.on()
	l.s.SSH = func(context.Context) ([]int, error) { return nil, errors.New("no sshd") }
	l.Active, l.Sockets = map[string]bool{}, nil
	l.change(Edit{Action: "add", Rule: allow("x", "3000")}, nil)
	l.change(Edit{Action: "off"}, nil)
	if l.look().On {
		t.Fatal("still on")
	}
	l.change(Edit{Action: "on"}, NoSSH)
}

// The browser may come over IPv6.
func TestKeepWithoutSSHOverIPv6(t *testing.T) {
	l := newLab(t)
	l.on()
	r := l.rule("HTTPS")
	r.Family = "IPv4"
	l.change(Edit{Action: "edit", ID: r.ID, Rule: r}, nil)
	l.settle(true, Reconnect)
}

// Nobody has SSH open: the browser comes through the web server.
func TestKeepWithoutSSH(t *testing.T) {
	l := newLab(t)
	l.on()
	l.change(Edit{Action: "remove", ID: l.rule("HTTPS").ID}, nil)
	l.settle(true, Reconnect)
	l.settle(false, nil)
	l.change(Edit{Action: "remove", ID: l.rule("HTTP").ID}, nil)
	l.settle(true, nil)
}

func TestServerRestartsWhileWaiting(t *testing.T) {
	l := newLab(t)
	l.change(Edit{Action: "on"}, nil)
	l.lets(home, "tcp", 3000, false)
	l.Wait(10, l.undo)
	l.Restart(l.undo)
	l.lets(home, "tcp", 3000, true)
	if v := l.look(); v.On || v.Waiting || len(v.Rules) != 0 || !l.undone() {
		t.Fatalf("%+v", v)
	}
	// Twice, and after the work is done.
	must(t, l.undo())
	must(t, l.undo())
	// After Keep, a start brings nothing back.
	l.on()
	l.Restart(l.undo)
	if !l.look().On {
		t.Fatal("undone after keep")
	}
	l.lets(home, "tcp", 3000, false)
}

// The agent is killed in the middle of a change: the unit takes back the part
// that was made.
func TestAgentStopsInTheMiddle(t *testing.T) {
	for _, at := range []string{"ufw allow", "ufw --force delete", "systemctl restart"} {
		l := newLab(t)
		l.on()
		l.UFW("deny", "from", away, "to", "any", "port", "22", "proto", "tcp", "comment", "Mine")
		before := l.UFW("show", "added")
		r := l.rule("SSH")
		r.Port = "2200"
		l.Before = func(program string, args []string) error {
			if strings.HasPrefix(filepath.Base(program)+" "+strings.Join(args, " "), at) {
				panic("killed")
			}
			return nil
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("goes on")
				}
			}()
			_, _ = l.s.Change(t.Context(), Edit{Action: "edit", ID: r.ID, Rule: r})
		}()
		l.Before = nil
		l.Wait(125, l.undo)
		if after := l.UFW("show", "added"); after != before || l.look().Waiting {
			t.Fatalf("%s: %s\n%s", at, before, after)
		}
		l.lets(home, "tcp", 22, true)
	}
}

func TestTerminalChangesWhileWaiting(t *testing.T) {
	l := newLab(t)
	l.on()
	l.UFW("allow", "7000/tcp")
	l.change(Edit{Action: "remove", ID: l.rule("SSH").ID}, nil)
	l.UFW("allow", "7001/tcp")
	l.UFW("delete", "allow", "7000/tcp")
	l.Wait(121, l.undo)
	l.lets(home, "tcp", 22, true)
	l.lets(home, "tcp", 7001, true)
	l.lets(home, "tcp", 7000, false)
}

// UFW refuses in the middle: everything is as before and nothing waits.
func TestChangeFails(t *testing.T) {
	for _, step := range []string{"allow proto tcp from ::/0 to ::/0 port 443", "default", "--force enable"} {
		l := newLab(t)
		l.UFW("default", "allow")
		failed := false
		l.Before = func(program string, args []string) error {
			if text := strings.Join(args, " "); !failed && strings.HasPrefix(text, step) {
				failed = true
				return errors.New("ERROR: iptables-restore failed")
			}
			return nil
		}
		l.change(Edit{Action: "on"}, Failed)
		if v := l.look(); !failed || v.On || v.Waiting || len(v.Rules) > 0 {
			t.Fatalf("%s: %+v", step, v)
		}
	}
	// It refuses the way back as well: the unit goes on trying.
	l := newLab(t)
	l.on()
	id := l.rule("SSH").ID
	l.Before = func(program string, args []string) error {
		if program == ufw && args[0] != "status" && args[len(args)-1] != "22" {
			return errors.New("no")
		}
		return nil
	}
	l.change(Edit{Action: "remove", ID: id}, nil)
	if err := l.s.Undo(t.Context()); err == nil || !strings.Contains(err.Error(), "left") {
		t.Fatal(err)
	}
	l.Before = func(program string, args []string) error {
		if program == ufw && args[0] != "status" {
			return errors.New("no")
		}
		return nil
	}
	l.Wait(100, l.undo)
	if err := l.s.Settle(t.Context(), false); !errors.Is(err, Failed) || !l.look().Waiting {
		t.Fatal(err)
	}
	l.Before = nil
	l.Wait(21, l.undo)
	l.lets(home, "tcp", 22, true)
}

// The second one waits for the first and then sees its rule.
func TestTwoChangesAtOnce(t *testing.T) {
	l := newLab(t)
	l.on()
	r := allow("x", "81")
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := l.s.Change(context.Background(), Edit{Action: "add", Rule: r}); results <- err }()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), Exists) {
		t.Fatal(a, b)
	}
}

// The units on the disk fit to what the agent expects of them.
func TestUnits(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../packaging/systemd/" + name)
		must(t, err)
		return string(b)
	}
	service, timer := read(undoUnit), read(undoTimer)
	for _, line := range []string{"ConditionPathExists=" + undoFile, "ExecStart=/usr/local/bin/keelstead-agent firewall-undo", "Restart=on-failure", "StartLimitIntervalSec=0", "WantedBy=multi-user.target"} {
		if !strings.Contains(service, "\n"+line+"\n") {
			t.Errorf("no %s", line)
		}
	}
	if !strings.Contains(timer, fmt.Sprintf("\nOnActiveSec=%d\n", int(Wait.Seconds()))) || strings.Contains(timer, "WantedBy") {
		t.Error(timer)
	}
}
