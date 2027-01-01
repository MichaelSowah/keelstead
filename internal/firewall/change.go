// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Edit is one change from the page. ID names the rule as it was shown.
type Edit struct {
	Action, ID string
	Rule       Rule
	// Allowed are the ports of the listeners that stay open as well.
	Allowed []string
}

// Change makes one change. One that could close SSH or the sites waits for an
// answer afterwards, and the server itself takes it back without one.
func (s Service) Change(ctx context.Context, e Edit) (waits bool, err error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	if p, err := s.waiting(); err != nil {
		return false, err
	} else if p != nil {
		return false, Waiting
	}
	now, next, err := s.prepare(ctx, e)
	if err != nil {
		return false, err
	}
	if next.equal(now) {
		return false, nil
	}
	var ssh []int
	if next.On {
		// Without an SSH service there is nothing to close for it. Turning on refused
		// that before.
		if ssh, err = s.sshPorts(ctx); err != nil && !(now.On && errors.Is(err, NoSSH)) {
			return false, err
		}
	}
	if !risky(now, next, append(slices.Clone(ssh), web...)) {
		if err = s.reach(ctx, next); err != nil {
			return false, s.back(now, err)
		}
		return false, nil
	}
	return true, s.guarded(ctx, now, next, ssh)
}

// Check finds the refusal of a change without making it.
func (s Service) Check(ctx context.Context, e Edit) error {
	if p, err := s.waiting(); err != nil {
		return err
	} else if p != nil {
		return Waiting
	}
	_, _, err := s.prepare(ctx, e)
	return err
}

// prepare reads the server and works out what a change leads to.
func (s Service) prepare(ctx context.Context, e Edit) (now, next state, err error) {
	now, ipv6, err := s.read(ctx)
	if err != nil {
		return now, next, err
	}
	if !now.On && s.other(ctx) {
		return now, next, Other
	}
	if !s.hasIPv6() && e.Rule.Family == "Both" {
		e.Rule.Family = "IPv4"
	}
	next, err = s.next(ctx, now, ipv6, e)
	return now, next, err
}

// back restores a state after an error. The request may have ended already.
func (s Service) back(to state, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return errors.Join(Failed, cause, s.reach(ctx, to))
}

// next is the state a change leads to. Nothing is changed yet.
func (s Service) next(ctx context.Context, now state, ipv6 bool, e Edit) (state, error) {
	to := now
	switch e.Action {
	case "on":
		return s.turnedOn(ctx, now, ipv6, e.Allowed)
	case "off":
		to.On = false
		return to, nil
	case "add":
		v4, v6, err := e.Rule.tuples(ipv6)
		if err != nil {
			return to, err
		}
		to.V4, err = added(now.V4, v4)
		if err == nil {
			to.V6, err = added(now.V6, v6)
		}
		return to, err
	case "edit", "remove":
	default:
		return to, Invalid
	}
	all := rows(now.V4, now.V6)
	i := slices.IndexFunc(all, func(r row) bool { return r.ID == e.ID })
	if i < 0 {
		return to, Changed
	}
	if all[i].ReadOnly {
		return to, Invalid
	}
	if e.Action == "remove" {
		to.V4, to.V6 = without(now.V4, all[i].v4), without(now.V6, all[i].v6)
		return to, nil
	}
	v4, v6, err := e.Rule.tuples(ipv6)
	if err != nil {
		return to, err
	}
	if to.V4, err = edited(now.V4, all[i].v4, v4); err == nil {
		to.V6, err = edited(now.V6, all[i].v6, v6)
	}
	return to, err
}

func added(list, more []tuple) ([]tuple, error) {
	for _, t := range more {
		if slices.ContainsFunc(list, func(x tuple) bool { return x.match() == t.match() }) {
			return nil, Exists
		}
		list = place(list, t)
	}
	return list, nil
}

func without(list []tuple, old *tuple) []tuple {
	if old == nil {
		return list
	}
	gone := *old
	return slices.DeleteFunc(slices.Clone(list), func(t tuple) bool { return t == gone })
}

func edited(list []tuple, old *tuple, next []tuple) ([]tuple, error) {
	if old != nil && len(next) == 1 && old.match() == next[0].match() {
		out := slices.Clone(list)
		out[slices.Index(out, *old)] = next[0]
		return out, nil
	}
	return added(without(list, old), next)
}

// turnedOn adds what has to stay open, and only where no rule decides already.
func (s Service) turnedOn(ctx context.Context, now state, ipv6 bool, allowed []string) (state, error) {
	to := now
	if now.On {
		return to, nil
	}
	if !ipv6 && s.hasIPv6() {
		return to, IPv6Off
	}
	ssh, err := s.sshPorts(ctx)
	if err != nil {
		return to, err
	}
	rule := func(name string, port int, proto string) Rule {
		family := "Both"
		if !ipv6 {
			family = "IPv4"
		}
		return Rule{Name: name, Port: strconv.Itoa(port), Protocol: proto, Family: family, Action: "Allow"}
	}
	// Caddy also offers HTTP/3, which is UDP.
	open := []Rule{rule("HTTP", 80, "TCP"), rule("HTTPS", 443, "TCP"), rule("HTTP/3", 443, "UDP")}
	for _, port := range ssh {
		open = append(open, rule("SSH", port, "TCP"))
	}
	if port := s.transfer(ctx); port > 0 {
		open = append(open, rule("File transfer", port, "TCP"))
	}
	listeners, err := s.listeners(ctx, ssh)
	if err != nil {
		return to, err
	}
	for _, port := range allowed {
		i := slices.IndexFunc(listeners, func(l Listener) bool { return l.Port == port })
		if i < 0 {
			return to, Changed
		}
		number, udp := strings.CutSuffix(port, "/udp")
		n, _ := strconv.Atoi(number)
		open = append(open, rule(strings.ReplaceAll(listeners[i].Name, "'", ""), n, map[bool]string{true: "UDP", false: "TCP"}[udp]))
	}
	for _, r := range open {
		v4, v6, err := r.tuples(ipv6)
		if err != nil {
			return to, err
		}
		to.V4, to.V6 = opened(to.V4, v4), opened(to.V6, v6)
	}
	// What is refused instead of dropped, and a limit on outgoing connections, were
	// somebody's choice.
	if to.On = true; to.Incoming != "reject" {
		to.Incoming = "deny"
	}
	return to, nil
}

// opened leaves a port alone that somebody already has a rule for. A rule for
// every port counts only if it is for everybody: one for an interface such as lo,
// or for one address, does not open the sites.
func opened(list, more []tuple) []tuple {
	for _, t := range more {
		port := ports(t.Port)[0][0]
		if !slices.ContainsFunc(list, func(x tuple) bool {
			all := x.whole() && x.from().Bits() == 0
			return x.covers(t.Proto, port) && (all || x.allows() && !x.anyPort())
		}) {
			list = place(list, t)
		}
	}
	return list
}

// risky reports a change that could close SSH or the sites: turning the
// firewall on, another default, an allow that is gone or narrower, and a new
// rule that blocks one of these ports. It rather asks once too often.
func risky(before, after state, ports []int) bool {
	if !after.On {
		return false
	}
	if !before.On || before.Incoming != after.Incoming || before.Outgoing != after.Outgoing {
		return true
	}
	return narrowed(before.V4, after.V4, ports) || narrowed(before.V6, after.V6, ports)
}

func narrowed(before, after []tuple, ports []int) bool {
	plain := func(list []tuple) []tuple {
		out := slices.Clone(list)
		for i := range out {
			out[i].Comment = ""
		}
		return out
	}
	before, after = plain(before), plain(after)
	for _, port := range ports {
		blocked := slices.ContainsFunc(after, func(t tuple) bool { return t.blocks() && t.covers("tcp", port) })
		for _, old := range before {
			if !old.allows() || !old.covers("tcp", port) || slices.Contains(after, old) {
				continue
			}
			if blocked || !slices.ContainsFunc(after, func(t tuple) bool { return t.allows() && t.contains(old) }) {
				return true
			}
		}
		for _, t := range after {
			if t.blocks() && t.covers("tcp", port) && !slices.Contains(before, t) {
				return true
			}
		}
	}
	return false
}

// reach brings the server to a state with UFW's own commands and then checks
// that it is there. It can start from any state, so it is safe to repeat.
func (s Service) reach(ctx context.Context, to state) error {
	now, _, err := s.read(ctx)
	if err != nil {
		return err
	}
	// Off comes first and on last: nothing is closed by a half-made list.
	if now.On && !to.On {
		if _, err = s.call(ctx, ufw, "disable"); err != nil {
			return err
		}
	}
	commands := steps(now.V4, to.V4, 0)
	commands = append(commands, steps(now.V6, to.V6, count(to.V4))...)
	if now.Incoming != to.Incoming {
		commands = append(commands, []string{"default", to.Incoming, "incoming"})
	}
	if now.Outgoing != to.Outgoing {
		commands = append(commands, []string{"default", to.Outgoing, "outgoing"})
	}
	if to.On && !now.On {
		commands = append(commands, []string{"--force", "enable"})
	}
	for _, args := range commands {
		if _, err = s.call(ctx, ufw, args...); err != nil {
			return err
		}
	}
	now, _, err = s.read(ctx)
	if err == nil && !now.equal(to) {
		err = errors.New("UFW did not store the rules as asked")
	}
	return err
}

// steps are the commands from one list to another. New rules come before the
// old ones go, so a port that stays open is open all the time. first is the
// number of rules UFW lists before this family.
func steps(from, to []tuple, first int) (out [][]string) {
	have := slices.Clone(from)
	for i, t := range to {
		if slices.Contains(have, t) {
			continue
		}
		args := t.args()
		// UFW changes the action and the name of a rule where it stands. An empty
		// comment takes the name away.
		if at := slices.IndexFunc(have, func(x tuple) bool { return x.match() == t.match() }); at >= 0 {
			have[at] = t
			out = append(out, append(args, "comment", t.Comment))
			continue
		}
		if t.Comment != "" {
			args = append(args, "comment", t.Comment)
		}
		at := len(have)
		for _, later := range to[i+1:] {
			if n := slices.IndexFunc(have, func(x tuple) bool { return x.match() == later.match() }); n >= 0 {
				at = n
				break
			}
		}
		if at < len(have) {
			args = append([]string{"insert", strconv.Itoa(first + at + 1)}, args...)
		}
		have = slices.Insert(have, at, t)
		out = append(out, args)
	}
	for _, t := range have {
		if !slices.Contains(to, t) {
			out = append(out, append([]string{"--force", "delete"}, t.args()...))
		}
	}
	return out
}

// count is how many numbers UFW gives to a list. The parts of one
// application profile share theirs.
func count(list []tuple) int {
	seen := map[string]bool{}
	n := 0
	for _, t := range list {
		key := fmt.Sprint(t.App, t.To, t.FromApp, t.From)
		if t.App == "" && t.FromApp == "" || !seen[key] {
			n++
		}
		if t.App != "" || t.FromApp != "" {
			seen[key] = true
		}
	}
	return n
}
