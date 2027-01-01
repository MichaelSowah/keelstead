// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// mark starts the comment of every rule made here. Without it, a rule comes
// from the terminal.
const mark = "keelstead: "

// Rule is one line of the page. Port is a port or a range as 8000-8010, and an
// empty Source is every address.
type Rule struct {
	ID, Name, Port, Protocol, Family, Source, Action string
	Terminal, ReadOnly                               bool
}

// tuple is one rule as UFW stores it. IPv4 and IPv6 are two of them.
type tuple struct {
	Action  string `json:"action"`
	Proto   string `json:"proto"`
	Port    string `json:"port"`
	To      string `json:"to"`
	FromEnd string `json:"fromPort"`
	From    string `json:"from"`
	App     string `json:"app,omitempty"`
	FromApp string `json:"fromApp,omitempty"`
	Way     string `json:"way"`
	Comment string `json:"comment,omitempty"`
}

var anywhere = map[bool]string{false: "0.0.0.0/0", true: "::/0"}

// parseTuples reads a file with the rules of one family.
func parseTuples(text string) ([]tuple, error) {
	var out []tuple
	for line := range strings.Lines(text) {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "### tuple ###")
		if !ok {
			continue
		}
		t, err := parseTuple(strings.Fields(rest))
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func parseTuple(f []string) (t tuple, err error) {
	if n := len(f); n > 0 {
		if text, ok := strings.CutPrefix(f[n-1], "comment="); ok {
			b, e := hex.DecodeString(text)
			if e != nil || !utf8.Valid(b) {
				return t, fmt.Errorf("a UFW rule has a comment that cannot be read")
			}
			t.Comment, f = string(b), f[:n-1]
		}
	}
	switch len(f) {
	case 6:
		f = append(f, "in")
	case 8:
		f = append(f, "in")
	case 7, 9:
	default:
		return t, fmt.Errorf("a UFW rule has %d parts", len(f))
	}
	t.Action, t.Proto, t.Port, t.To, t.FromEnd, t.From = f[0], f[1], f[2], address(f[3]), f[4], address(f[5])
	if len(f) == 9 {
		t.App, t.FromApp = f[6], f[7]
	}
	t.Way = f[len(f)-1]
	return t, nil
}

// address writes an address in one form, so that the same one always compares
// as equal. What is no address stays as it is.
func address(s string) string {
	if p, err := source(s); err == nil {
		if p.Bits() == p.Addr().BitLen() {
			return p.Addr().String()
		}
		return p.String()
	}
	return s
}

func source(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Zone() != "" || a.Is4In6() {
			return netip.Prefix{}, Invalid
		}
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, Invalid
	}
	return p.Masked(), nil
}

// ports are the pieces of a port field, such as 80,443,8000:8010.
func ports(s string) (out [][2]int) {
	for part := range strings.SplitSeq(s, ",") {
		a, b, ok := strings.Cut(part, ":")
		if !ok {
			b = a
		}
		x, e := strconv.Atoi(a)
		y, f := strconv.Atoi(b)
		if e != nil || f != nil {
			return nil
		}
		out = append(out, [2]int{x, y})
	}
	return
}

// portField reads 80 or 8000-8010 from the page and writes it for UFW.
func portField(s string) (string, error) {
	a, b, ranged := strings.Cut(s, "-")
	if !ranged {
		b = a
	}
	x, e := strconv.ParseUint(a, 10, 16)
	y, f := strconv.ParseUint(b, 10, 16)
	if e != nil || f != nil || x < 1 || y < x {
		return "", Invalid
	}
	if x == y {
		return strconv.Itoa(int(x)), nil
	}
	return fmt.Sprintf("%d:%d", x, y), nil
}

func (t tuple) verb() string  { v, _, _ := strings.Cut(t.Action, "_"); return v }
func (t tuple) allows() bool  { return t.verb() == "allow" || t.verb() == "limit" }
func (t tuple) blocks() bool  { return t.verb() == "deny" || t.verb() == "reject" }
func (t tuple) enters() bool  { return t.Way == "in" || strings.HasPrefix(t.Way, "in_") }
func (t tuple) anyPort() bool { return t.Port == "any" }

// whole reports that only the protocol, the port and the source decide.
func (t tuple) whole() bool {
	return t.Way == "in" && t.FromEnd == "any" && (t.To == anywhere[false] || t.To == anywhere[true])
}

// plain reports a rule that the page can show in full and write again.
func (t tuple) plain() bool {
	p := ports(t.Port)
	return t.whole() && t.App == "" && t.FromApp == "" && (t.Action == "allow" || t.Action == "deny") &&
		(t.Proto == "tcp" || t.Proto == "udp") && len(p) == 1
}

// match is what UFW compares: two rules with the same match cannot both exist.
func (t tuple) match() tuple {
	t.Action, t.Comment = "", ""
	return t
}

func (t tuple) covers(proto string, port int) bool {
	if !t.enters() || t.Proto != "any" && t.Proto != proto {
		return false
	}
	return t.anyPort() || slices.ContainsFunc(ports(t.Port), func(p [2]int) bool { return p[0] <= port && port <= p[1] })
}

func (t tuple) from() netip.Prefix {
	p, _ := source(t.From)
	return p
}

// contains reports that t takes in everything that other does.
func (t tuple) contains(other tuple) bool {
	if !t.whole() || t.Proto != "any" && t.Proto != other.Proto || !holds(t.from(), other.from()) {
		return false
	}
	if t.anyPort() {
		return true
	}
	if other.anyPort() {
		return false
	}
	mine, theirs := ports(t.Port), ports(other.Port)
	return len(theirs) > 0 && !slices.ContainsFunc(theirs, func(b [2]int) bool {
		return !slices.ContainsFunc(mine, func(a [2]int) bool { return a[0] <= b[0] && b[1] <= a[1] })
	})
}

func holds(a, b netip.Prefix) bool {
	return a.IsValid() && b.IsValid() && a.Bits() <= b.Bits() && a.Contains(b.Addr())
}

func (t tuple) overlaps(other tuple) bool {
	if !t.enters() || !other.enters() || t.Proto != "any" && other.Proto != "any" && t.Proto != other.Proto {
		return false
	}
	if a, b := t.from(), other.from(); a.IsValid() && b.IsValid() && !a.Overlaps(b) {
		return false
	}
	if t.anyPort() || other.anyPort() {
		return true
	}
	return slices.ContainsFunc(ports(t.Port), func(a [2]int) bool {
		return slices.ContainsFunc(ports(other.Port), func(b [2]int) bool { return a[0] <= b[1] && b[0] <= a[1] })
	})
}

func (t tuple) span() (n int) {
	if t.anyPort() {
		return 65535
	}
	for _, p := range ports(t.Port) {
		n += p[1] - p[0] + 1
	}
	return
}

// finer orders rules: fewer addresses first, then fewer ports.
func (t tuple) finer(other tuple) bool {
	return cmp.Or(cmp.Compare(t.from().Bits(), other.from().Bits()), cmp.Compare(other.span(), t.span())) > 0
}

// place puts a new rule where it has an effect. UFW takes the first rule that
// matches, so an exception has to stand before the rule it is made from.
func place(list []tuple, t tuple) []tuple {
	for i, other := range list {
		if other.allows() != t.allows() && t.overlaps(other) && t.finer(other) {
			return slices.Insert(slices.Clone(list), i, t)
		}
	}
	return append(slices.Clone(list), t)
}

// args are the fixed words for UFW that name this rule in its one family.
func (t tuple) args() []string {
	return []string{t.Action, "proto", t.Proto, "from", t.From, "to", t.To, "port", t.Port}
}

// tuples turns a rule of the page into those of UFW, for each family.
func (r Rule) tuples(ipv6 bool) (v4, v6 []tuple, err error) {
	name := strings.TrimSpace(r.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 || !utf8.ValidString(name) ||
		strings.ContainsFunc(name, func(c rune) bool { return !unicode.IsPrint(c) || c == '\'' }) {
		return nil, nil, Name
	}
	port, err := portField(r.Port)
	if err != nil {
		return nil, nil, err
	}
	action, known := map[string]string{"Allow": "allow", "Deny": "deny"}[r.Action]
	proto, spoken := map[string]string{"TCP": "tcp", "UDP": "udp"}[r.Protocol]
	if !known || !spoken || !slices.Contains([]string{"IPv4", "IPv6", "Both"}, r.Family) {
		return nil, nil, Invalid
	}
	t := tuple{Action: action, Proto: proto, Port: port, FromEnd: "any", Way: "in", Comment: mark + name}
	family, from := r.Family, ""
	if r.Source != "" {
		p, e := source(r.Source)
		if e != nil {
			return nil, nil, e
		}
		// A network of all addresses is no limit, but it still names a family.
		own := map[bool]string{true: "IPv4", false: "IPv6"}[p.Addr().Is4()]
		if family != "Both" && family != own {
			return nil, nil, Family
		}
		family, from = own, address(p.String())
	}
	if family != "IPv6" {
		t.To, t.From = anywhere[false], cmp.Or(from, anywhere[false])
		v4 = append(v4, t)
	}
	if family != "IPv4" {
		if !ipv6 {
			return nil, nil, IPv6Off
		}
		t.To, t.From = anywhere[true], cmp.Or(from, anywhere[true])
		v6 = append(v6, t)
	}
	return v4, v6, nil
}

// row is a rule of the page with the rules of UFW behind it.
type row struct {
	Rule
	v4, v6 *tuple
}

// rows joins the two families: the same rule in both is one line.
func rows(v4, v6 []tuple) []row {
	left := make([]*tuple, len(v6))
	for i := range v6 {
		left[i] = &v6[i]
	}
	var out []row
	for i := range v4 {
		r := row{v4: &v4[i]}
		for j, other := range left {
			if other != nil && v4[i].twin(*other) {
				r.v6, left[j] = other, nil
				break
			}
		}
		out = append(out, r)
	}
	for _, t := range left {
		if t != nil {
			out = append(out, row{v6: t})
		}
	}
	for i := range out {
		out[i].describe()
	}
	return out
}

// twin reports the IPv6 half of a rule that is for every address.
func (t tuple) twin(six tuple) bool {
	if t.To != anywhere[false] || t.From != anywhere[false] || six.To != anywhere[true] || six.From != anywhere[true] {
		return false
	}
	six.To, six.From = t.To, t.From
	return t == six
}

func (r *row) describe() {
	t := r.v4
	r.Family = "IPv4"
	if r.v6 != nil {
		r.Family = "IPv6"
		if t != nil {
			r.Family = "Both"
		} else {
			t = r.v6
		}
	}
	name, ours := strings.CutPrefix(t.Comment, mark)
	r.Name, r.Terminal, r.ReadOnly = name, !ours, !t.plain()
	if r.Name == "" {
		r.Name = "ufw " + t.verb()
	}
	r.Port, r.Protocol = strings.ReplaceAll(t.Port, ":", "-"), strings.ToUpper(t.Proto)
	if t.anyPort() {
		r.Port = "Any"
	}
	if t.Proto == "any" {
		r.Protocol = "Any"
	}
	if t.From != anywhere[false] && t.From != anywhere[true] {
		r.Source = t.From
	}
	verb := strings.ReplaceAll(t.verb(), ":", " ")
	r.Action = strings.ToUpper(verb[:1]) + verb[1:]
	if r.ReadOnly {
		r.Action += r.extra(*t)
	}
	sum := sha256.New()
	for _, half := range []*tuple{r.v4, r.v6} {
		fmt.Fprintf(sum, "%+v\n", half.or())
	}
	r.ID = hex.EncodeToString(sum.Sum(nil)[:16])
}

func (t *tuple) or() tuple {
	if t == nil {
		return tuple{}
	}
	return *t
}

// extra says what the columns of the page have no place for.
func (r *row) extra(t tuple) (out string) {
	way := strings.ReplaceAll(strings.ReplaceAll(t.Way, "_", " on "), "!", " ")
	if way != "in" {
		out += " " + way
	}
	if t.To != anywhere[false] && t.To != anywhere[true] {
		out += " to " + t.To
	}
	if t.FromEnd != "any" {
		out += " from port " + strings.ReplaceAll(t.FromEnd, ":", "-")
	}
	if strings.Contains(t.Action, "_") {
		out += " with log"
	}
	return
}
