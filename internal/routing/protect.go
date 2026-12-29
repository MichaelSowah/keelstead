// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// protectionDir holds what the rules of protected sites need and nobody else on
// this server may read. It has the same owner and modes as certificateDir. The
// names of the files stay the same, so the Caddyfile does not change with a
// password.
//
//	ID.check  the secret with which Keelstead itself passes the rules
//	ID.names    what a login begins with that is worth a comparison
//	ID.accounts who may enter. It names one file for each hash.
//	ID.*.hash   the hash of one password
//	cloudflare  the networks of Cloudflare
const protectionDir = "/etc/caddy/keelstead/.protection"

// loginSocket is where Caddy compares the passwords of all protected sites. One
// comparison takes about 0.05 s of a processor. Each site has a single
// connection to it, so whoever tries many passwords only waits for himself, and
// the other sites keep their processors.
const loginSocket = "/var/lib/caddy/keelstead-login.sock"

// checkHeader carries that secret. Caddy removes it from every request to a
// protected site, whoever sent it, and never writes the value of this one into a
// log. No site needs it: it is for a proxy that a browser was told to use.
const checkHeader = "Proxy-Authorization"

// A path is open only if it says the same to Caddy and to an application. This
// finds the ways to write one that some programs read as another path.
const doubtfulPath = `(?i)^[^?]*(?://|/[.]{1,2}(?:[/;?]|$)|%2[ef5]|%5c|%3b|%00|\\)`

// guard writes the rules on visitors into a route, as lines without a margin.
type guard struct {
	rules site.Routing
	// The files as the Caddyfile names them, or as the view does.
	check, names, socket, networks string
	id                             string
	lines                          []string
}

func newGuard(s site.Site) *guard {
	return &guard{rules: *s.Route.Rules, networks: filepath.Join(protectionDir, "cloudflare"),
		check: "{file." + filepath.Join(protectionDir, s.ID+".check") + "}", names: filepath.Join(protectionDir, s.ID+".names"), socket: loginSocket, id: s.ID}
}

func (g *guard) add(format string, args ...any) {
	g.lines = append(g.lines, strings.Split(fmt.Sprintf(format, args...), "\n")...)
}

// matcher names a set of visitors that must fulfil every condition.
func (g *guard) matcher(name string, conditions ...string) {
	g.add("@%s {\n    %s\n}", name, strings.Join(conditions, "\n    "))
}

// mark remembers something about a visitor for the rules that follow.
func (g *guard) mark(name string, conditions ...string) {
	g.matcher(name, conditions...)
	g.add("vars @%s %s yes", name, name)
}

func is(name string) string  { return "vars " + name + " yes" }
func not(name string) string { return "not vars " + name + " yes" }

// identify says who asks, before anything else reads or changes a header.
func (g *guard) identify() {
	g.mark("ks_own", "remote_ip 127.0.0.1 ::1", `header_regexp `+checkHeader+` "^[0-9a-f]+$"`, "vars {http.request.header."+checkHeader+"} "+g.check)
	g.add("request_header -%s", checkHeader)
	if !g.rules.CloudflareOnly {
		return
	}
	// The header counts only from the networks of Cloudflare. Its address then
	// is the one that the application, the log and Deny see. The addresses that
	// connect stay what they are for Allow and the exceptions.
	const reported = "{http.request.header.CF-Connecting-IP}"
	g.mark("ks_cloudflare", "import "+g.networks)
	g.mark("ks_reported", is("ks_cloudflare"), "vars_regexp "+reported+` "^[0-9A-Fa-f:.]+$"`)
	g.add("vars @ks_reported client_ip %s", reported)
	g.matcher("ks_direct", not("ks_cloudflare"))
	g.add("request_header @ks_direct -CF-Connecting-IP")
}

// refuse adds to the visitors who get 403.
func (g *guard) refuse(name string, conditions ...string) {
	g.matcher(name, conditions...)
	g.add("vars @%s ks_refused yes", name)
}

// decide applies the rules in their order. A name that only leads to HTTPS or to
// the main name asks for no password.
func (g *guard) decide(login bool) {
	r := g.rules
	for i, d := range r.DeniedNetworks() {
		conditions := []string{not("ks_own"), "remote_ip " + strings.Join(d.Networks, " ")}
		if len(d.Except) > 0 {
			conditions = append(conditions, "not remote_ip "+strings.Join(d.Except, " "))
		}
		g.refuse(fmt.Sprintf("ks_deny_%d", i+1), conditions...)
	}
	if denied := r.AllDenied(); r.CloudflareOnly && len(denied) > 0 {
		g.refuse("ks_deny_reported", is("ks_reported"), "client_ip "+strings.Join(denied, " "))
	}
	if bots := r.Bots("deny"); len(bots) > 0 {
		g.refuse("ks_deny_bot", not("ks_own"), userAgent(bots))
	}
	g.mark("ks_pass", is("ks_own"))
	if len(r.Exceptions) > 0 {
		g.matcher("ks_exception", "remote_ip "+strings.Join(r.Exceptions, " "))
		g.add("vars @ks_exception ks_pass yes")
	}
	if r.CloudflareOnly {
		g.refuse("ks_outside", not("ks_pass"), not("ks_reported"))
		// What is no address fits no network, and would escape every Deny.
		g.refuse("ks_unclear", not("ks_pass"), "not client_ip 0.0.0.0/0 ::/0")
	}
	if r.BotFilter {
		conditions := []string{not("ks_pass"), userAgent(site.FilteredBots())}
		if allowed := r.Bots("allow"); len(allowed) > 0 {
			conditions = append(conditions, "not "+userAgent(allowed))
		}
		g.refuse("ks_bot", conditions...)
	}
	g.matcher("ks_no_entry", is("ks_refused"))
	g.add("header @ks_no_entry Cache-Control no-store")
	g.add("respond @ks_no_entry 403")
	if login && r.Login != nil {
		g.askPassword()
	}
}

func (g *guard) askPassword() {
	conditions := []string{not("ks_pass")}
	if open := g.rules.Login.OpenPaths; len(open) > 0 {
		patterns := make([]string, len(open))
		for i, path := range open {
			patterns[i] = site.OpenPattern(path)
		}
		conditions = append(conditions, "not {", "    path "+strings.Join(patterns, " "),
			"    not vars_regexp {http.request.orig_uri} \""+doubtfulPath+"\"", "}")
	}
	g.matcher("ks_login", conditions...)
	// A cache between here and the visitor would answer without a password.
	g.add("header @ks_login {\n    CDN-Cache-Control no-store\n    defer\n}")
	g.add("route @ks_login {\n    import %s", g.names)
	g.add("    forward_auth unix/%s {\n        uri /%s\n        header_up Host keelstead-login\n        header_up -Cookie", g.socket, g.id)
	g.add("        transport http {\n            max_conns_per_host 1\n        }\n    }")
	g.add("    request_header -Authorization\n}")
}

// userAgent matches a part of the name that a program sends, in any letters.
func userAgent(parts []string) string {
	quoted := make([]string, len(parts))
	for i, part := range parts {
		quoted[i] = regexp.QuoteMeta(part)
	}
	return `header_regexp User-Agent "(?i)(?:` + strings.Join(quoted, "|") + `)"`
}

// guardLines are the two parts of the rules: who asks, and the decision.
func guardLines(g *guard, login bool) (first, second []string) {
	g.identify()
	first, g.lines = g.lines, nil
	g.decide(login)
	return first, g.lines
}

// refusesAnyone reports whether a rule besides the password can refuse. The
// address that only leads to HTTPS needs the rules then too.
func refusesAnyone(r site.Routing) bool {
	r.Login = nil
	return r.Guarded()
}

func atDepth(depth int, lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(strings.Repeat("    ", depth) + line + "\n")
	}
	return b.String()
}

// Login is one visitor with the hash of the password.
type Login struct {
	Name string
	Hash []byte
}

// namesText is ID.names. Caddy compares a name that it does not know with a
// made-up hash of cost 14, which takes most of a second. So everything that does
// not begin with a known name is refused first, without any comparison.
func namesText(visitors []Login) string {
	names := make([]string, len(visitors))
	for i, v := range visitors {
		names[i] = beginsWith(v.Name + ":")
	}
	return `@ks_stranger not vars_regexp {http.request.header.Authorization} "^(?i:basic) (?:` + strings.Join(names, "|") + `)[A-Za-z0-9+/=]*$"
header @ks_stranger WWW-Authenticate "Basic realm=\"restricted\""
header @ks_stranger Cache-Control no-store
respond @ks_stranger 401
`
}

// accountsText is ID.accounts. The hashes stay out of the configuration, because
// Caddy shows that to every program on this server.
func accountsText(dir, id string, visitors []Login) string {
	var b strings.Builder
	b.WriteString("basic_auth bcrypt {\n")
	for _, v := range visitors {
		fmt.Fprintf(&b, "    %s {file.%s}\n", v.Name, filepath.Join(dir, hashFile(id, v)))
	}
	return b.String() + "}\n"
}

// loginBlock answers the question whether a password is right, for every site
// that asks for one. Only Caddy itself can open its socket.
func loginBlock(ids []string) string {
	slices.Sort(ids)
	var b strings.Builder
	b.WriteString("\nhttp://keelstead-login {\n    bind unix/" + loginSocket + "|0600\n")
	for _, id := range ids {
		fmt.Fprintf(&b, "    handle /%s {\n        import %s\n        respond 204\n    }\n", id, filepath.Join(protectionDir, id+".accounts"))
	}
	return b.String() + "    respond 403\n}\n"
}

const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// beginsWith is a regular expression for the base64 of everything that begins
// with this text. The digit at its end also holds bits of what follows.
func beginsWith(text string) string {
	var out strings.Builder
	bits, held := 0, 0
	for _, b := range []byte(text) {
		held, bits = held<<8|int(b), bits+8
		for bits >= 6 {
			bits -= 6
			out.WriteString(regexp.QuoteMeta(string(base64Digits[held>>bits])))
			held &= 1<<bits - 1
		}
	}
	if bits > 0 {
		from := held << (6 - bits)
		last := base64Digits[from : from+1<<(6-bits)]
		out.WriteString("[" + last + "]")
	}
	return out.String()
}

func sortedLogins(list []Login) []Login {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b Login) int { return strings.Compare(a.Name, b.Name) })
	return list
}
