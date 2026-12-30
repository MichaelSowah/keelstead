// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"fmt"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// View writes the part of one site in the Caddyfile a second time, for people
// to read and copy. It is not the real file with lines removed: it knows no
// path, port or certificate file, so it cannot show one. Those stand in
// brackets as names. TestView compares both, so that nothing else can differ.
//
// A site that is not online has no part yet. Its view is what it would get.
func View(sites []site.Site, id string) ([]string, error) {
	at := slices.IndexFunc(sites, func(s site.Site) bool { return s.ID == id })
	if at < 0 {
		return nil, site.ErrMissing
	}
	s := sites[at]
	if s.Mode == "" {
		s.Mode = "public"
		if CheckMode(s.Domain, "local") == nil {
			s.Mode = "local"
		}
	}
	if err := s.Route.Validate(s.Domain); err != nil {
		return nil, err
	}
	v := view{site: s}
	for _, other := range sites {
		if other.Route != nil && (other.Revision > 0 && !other.Private || other.ID == id) {
			v.imported = append(v.imported, other.Route.Certificates...)
		}
	}
	return v.write()
}

type view struct {
	site     site.Site
	imported []site.Certificate
	lines    []string
}

func (v *view) add(depth int, format string, args ...any) {
	v.lines = append(v.lines, strings.Repeat("    ", depth)+fmt.Sprintf(format, args...))
}

func (v *view) write() ([]string, error) {
	s := v.site
	var r site.Routing
	if s.Route != nil && s.Route.Rules != nil {
		r = *s.Route.Rules
		if err := connected(r); err != nil {
			return nil, err
		}
	}
	v.errorLog()
	serving, redirecting := s.Route.Serving(s.Domain), s.Route.Redirecting()
	https := func(name string) string { return "https://" + v.address(name) }
	v.blocks(serving, https, func() {
		v.log(r)
		v.chain(r)
	})
	v.blocks(redirecting, https, func() {
		v.log(r)
		v.leadTo("https", 1)
	})
	if s.Mode == "local" {
		return v.lines, nil
	}
	http := func(name string) string { return "http://" + name }
	if !r.HTTP {
		for _, name := range append(serving, redirecting...) {
			target := name
			if slices.Contains(redirecting, name) {
				target = s.Domain
			}
			v.block(http(name), func() {
				if !refusesAnyone(r) {
					v.add(1, "redir https://%s{uri} 308", target)
					return
				}
				who, access := v.guard(false)
				v.add(1, "route {")
				v.all(2, append(who, access...))
				v.add(2, "redir https://%s{uri} 308", target)
				v.add(1, "}")
			})
		}
		return v.lines, nil
	}
	for i, names := range [][]string{serving, redirecting} {
		if len(names) == 0 {
			continue
		}
		var addresses []string
		for _, name := range names {
			addresses = append(addresses, http(name))
		}
		v.block(strings.Join(addresses, ", "), func() {
			v.log(r)
			if i == 0 {
				v.chain(r)
			} else {
				v.leadTo("http", 1)
			}
		})
	}
	return v.lines, nil
}

func (v *view) address(name string) string {
	if v.site.Mode == "local" {
		return name + ":8443"
	}
	return name
}

// leadTo is the only answer of a name that redirects to the main one.
func (v *view) leadTo(scheme string, depth int) {
	who, access := v.guard(false)
	v.add(depth, "route {")
	v.all(depth+1, append(who, access...))
	v.add(depth+1, "redir %s://%s{uri} %d", scheme, v.address(v.site.Domain), v.site.Route.Code)
	v.add(depth, "}")
}

func (v *view) block(address string, body func()) {
	if len(v.lines) > 0 {
		v.lines = append(v.lines, "")
	}
	v.add(0, "%s", strings.TrimLeft(address+" {", " "))
	body()
	v.add(0, "}")
}

// blocks puts names with the same certificate in one block.
func (v *view) blocks(names []string, address func(string) string, body func()) {
	var order, groups []string
	for _, name := range names {
		certificate := strings.Join(v.certificate(name), "\n")
		at := slices.Index(order, certificate)
		if at < 0 {
			order, groups = append(order, certificate), append(groups, address(name))
			continue
		}
		groups[at] += ", " + address(name)
	}
	for i, group := range groups {
		v.block(group, func() {
			if v.site.Mode == "local" {
				v.add(1, "bind 127.0.0.1")
			}
			if order[i] != "" {
				for line := range strings.SplitSeq(order[i], "\n") {
					v.add(1, "%s", line)
				}
			}
			body()
		})
	}
}

func (v *view) certificate(name string) []string {
	local := v.site.Mode == "local"
	if c, ok := v.site.Route.Certificate(name); ok {
		return []string{fmt.Sprintf("tls (imported certificate %s) (its key)", c.Fingerprint[:12])}
	}
	wildcard := slices.ContainsFunc(v.imported, func(c site.Certificate) bool { return c.Fits(name) && !c.Lists(name) })
	switch {
	case wildcard && local:
		return []string{"tls force_automate {", "    issuer internal", "}"}
	case wildcard:
		return []string{"tls force_automate"}
	case local:
		return []string{"tls internal"}
	}
	return nil
}

func (v *view) log(r site.Routing) {
	name := ""
	if r.Errors != nil {
		name = " (site)"
	}
	if r.Logs == nil {
		if r.Errors != nil {
			v.add(1, "log (site) {")
			v.add(2, "output discard")
			v.add(1, "}")
		}
		return
	}
	for _, line := range []string{
		"log" + name + " {",
		"    output file (site log) {",
		"        mode 0640",
		"        roll_size 10MiB",
		"        roll_keep 9",
		fmt.Sprintf("        roll_keep_for %dd", r.Logs.Days),
		"    }",
		"    format filter {",
		"        wrap " + r.Logs.Format,
		"        fields {",
		`            request>uri regexp "[?].*" "?"`,
		"            request>headers delete",
		"            request>tls delete",
		"            resp_headers delete",
		"        }",
		"    }",
		"}",
		"log_append user_agent {http.request.header.User-Agent}",
	} {
		v.add(1, "%s", line)
	}
}

// errorLog is the part of this site in the options of the whole server.
func (v *view) errorLog() {
	if v.site.Route == nil || v.site.Route.Rules == nil || v.site.Route.Rules.Errors == nil {
		return
	}
	v.block("", func() {
		for line := range strings.Lines(errorBlock("(site)", "(error log)", v.site.Route.Rules.Errors.Days)) {
			v.lines = append(v.lines, strings.TrimSuffix(line, "\n"))
		}
	})
}

// guard writes the rules on visitors. What only this server may know has a name
// in its place.
func (v *view) guard(login bool) (who, access []string) {
	if !v.site.Route.Guarded() {
		return nil, nil
	}
	return guardLines(&guard{rules: *v.site.Route.Rules, check: "(secret of this server)", names: "(names)", socket: "(passwords)", id: "(site)", networks: "(networks of Cloudflare)"}, login)
}

func (v *view) all(depth int, lines []string) {
	for _, line := range lines {
		v.add(depth, "%s", line)
	}
}

func (v *view) toApplication(r site.Routing) {
	for _, h := range r.Headers {
		if h.On == "request" {
			v.add(2, `request_header %s "%s"`, h.Name, h.Value)
		}
	}
}

func (v *view) chain(r site.Routing) {
	if v.site.Isolated() {
		v.add(1, "request_header X-Keelstead-Environment staging")
		v.add(1, "request_header X-Keelstead-Integrations disabled")
		v.add(1, "header {")
		v.add(2, `+Content-Security-Policy "%s"`, stageCSP)
		v.add(2, `Cache-Control "no-store"`)
		v.add(2, `Referrer-Policy "no-referrer"`)
		v.add(2, "defer")
		v.add(1, "}")
	}
	if v.site.Route == nil {
		v.all(1, askLines(v.site))
		v.application(1, false)
		return
	}
	v.add(1, "route {")
	who, access := v.guard(true)
	v.all(2, who)
	if r.MaxBody != 0 {
		v.add(2, "request_body {")
		v.add(3, "max_size %dMB", r.MaxBody)
		v.add(2, "}")
	}
	if access == nil {
		v.toApplication(r)
	}
	var toVisitor []site.Header
	for _, h := range r.Headers {
		if h.On == "response" {
			toVisitor = append(toVisitor, h)
		}
	}
	if r.RealIP {
		v.add(2, "request_header X-Real-IP {client_ip}")
	}
	if r.ForwardedServer {
		v.add(2, "request_header X-Forwarded-Server {host}")
	}
	if len(toVisitor) > 0 {
		v.add(2, "header {")
		for _, h := range toVisitor {
			v.add(3, `%s "%s"`, h.Name, h.Value)
		}
		v.add(3, "defer")
		v.add(2, "}")
	}
	if r.Compression != "" {
		v.add(2, "encode %s", map[string]string{"gzip": "gzip", "zstd": "zstd gzip"}[r.Compression])
	}
	if access != nil {
		v.all(2, access)
		v.toApplication(r)
	}
	v.all(2, append(askLines(v.site), cacheLines(v.site)...))
	for _, x := range r.Redirects {
		v.add(2, "redir %s %s %d", x.From, x.To, x.Code)
	}
	for _, x := range r.Rewrites {
		v.add(2, "rewrite %s %s", x.From, x.To)
	}
	v.application(2, true)
	v.add(1, "}")
}

// application names what answers. The release behind it changes without a
// change of this file.
func (v *view) application(depth int, settings bool) {
	target := "(active release)"
	switch {
	case v.site.Type == "static":
		v.add(depth, "file_server (release folder)")
		return
	case v.site.Type == "proxy":
		if v.site.Active.Files != "" {
			v.add(depth, "file_server (release folder)")
		}
		target = "(approved address)"
	}
	if !settings {
		v.add(depth, "reverse_proxy %s", target)
		return
	}
	v.add(depth, "reverse_proxy %s {", target)
	v.add(depth+1, streamDelay)
	if v.site.Route.Rules != nil && v.site.Route.Rules.CloudflareOnly {
		v.add(depth+1, "header_up X-Forwarded-For {client_ip}")
	}
	v.add(depth, "}")
}
