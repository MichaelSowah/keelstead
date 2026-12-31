// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// certificateDir holds the imported certificates. It is owned by root and
// readable by Caddy's group. Every import has a new name, because Caddy may skip
// a configuration that looks the same.
const certificateDir = "/etc/caddy/keelstead/.certificates"

// CertificateFiles returns where Caddy reads an imported certificate with its
// chain, and its key.
func CertificateFiles(id string) (chain, key string) {
	return filepath.Join(certificateDir, id+".crt"), filepath.Join(certificateDir, id+".key")
}

// AccessLog returns the access log of a site. Caddy creates it, which works in
// this folder only.
func AccessLog(id string) string { return "/var/log/caddy/keelstead-" + id + ".log" }

// ErrorLog returns the log of the requests that Caddy could not answer.
func ErrorLog(id string) string { return "/var/log/caddy/keelstead-errors-" + id + ".log" }

// A reload keeps open WebSocket connections of a site with settings for this
// long, in place of closing them all at once.
const streamDelay = "stream_close_delay 5m"

type loadedCertificate struct {
	owner string
	site.Certificate
}

// certificates are all imported ones that this configuration loads. Caddy
// offers each of them to every site.
type certificates struct {
	loaded []loadedCertificate
	// returning are names with an imported one that Caddy fetches an automatic
	// one for. See RenderReturning.
	returning []string
}

func loadedCertificates(sites []site.Site, returning []string) (certificates, error) {
	var loaded []loadedCertificate
	for _, s := range sites {
		if s.Revision == 0 || s.Private || s.Route == nil {
			continue
		}
		for _, c := range s.Route.Certificates {
			if id, err := uuid.Parse(c.ID); err != nil || id.String() != c.ID {
				return certificates{}, errors.New("invalid certificate identity")
			}
			loaded = append(loaded, loadedCertificate{s.ID, c})
		}
	}
	// Nothing protects a name of the site itself from a certificate that lists it.
	for _, s := range sites {
		if s.Revision > 0 && !s.Private && len(s.Route.Listed(s.Domain)) > 0 {
			return certificates{}, fmt.Errorf("the certificate of this site also has its name %s, which does not use it", s.Route.Listed(s.Domain)[0])
		}
	}
	// force_automate protects a name from a wildcard of another site, and not
	// from a certificate that lists the name itself.
	for _, c := range loaded {
		for _, s := range sites {
			if s.Revision == 0 || s.Private || s.ID == c.owner {
				continue
			}
			for _, name := range append(s.Route.Serving(s.Domain), s.Route.Redirecting()...) {
				if c.Lists(name) {
					return certificates{}, fmt.Errorf("the certificate of one site also has the name %s of another", name)
				}
			}
		}
	}
	return certificates{loaded, returning}, nil
}

func siteAddress(s site.Site, name string) string {
	if s.Mode == "local" {
		return name + ":8443"
	}
	return name
}

// options are the listener and the certificate of one name.
func (l certificates) options(s site.Site, name string) string {
	options := ""
	if s.Mode == "local" {
		options = "    bind 127.0.0.1\n"
	}
	if c, ok := s.Route.Certificate(name); ok {
		chain, key := CertificateFiles(c.ID)
		options += fmt.Sprintf("    tls %q %q\n", chain, key)
		if slices.Contains(l.returning, name) {
			options += automate(s)
		}
		return options
	}
	covered := false
	for _, c := range l.loaded {
		covered = covered || c.Fits(name) && !c.Lists(name)
	}
	switch {
	case covered:
		return options + automate(s)
	case s.Mode == "local":
		return options + "    tls internal\n"
	}
	return options
}

// automate makes Caddy manage the certificate of a name although a loaded one
// fits it.
func automate(s site.Site) string {
	if s.Mode == "local" {
		return "    tls force_automate {\n        issuer internal\n    }\n"
	}
	return "    tls force_automate\n"
}

// routeBlocks renders a site with settings of its own: one block for the names
// with the same certificate, and the names that only redirect. The second
// result are the blocks for plain HTTP.
func (cfg *Config) routeBlocks(s site.Site, root string, loaded certificates) (string, []string, error) {
	if err := s.Route.Validate(s.Domain); err != nil {
		return "", nil, err
	}
	if id, err := uuid.Parse(s.ID); err != nil || id.String() != s.ID {
		return "", nil, errors.New("invalid route identity")
	}
	rules := site.Routing{}
	if s.Route.Rules != nil {
		rules = *s.Route.Rules
		if err := connected(rules); err != nil {
			return "", nil, err
		}
		if rules.Covers(s.Health) {
			return "", nil, errors.New("a redirect or rewrite covers the health path of the site")
		}
	}
	more := streamDelay
	if rules.CloudflareOnly {
		more += "\nheader_up X-Forwarded-For {client_ip}"
	}
	application, err := cfg.application(s, root, more)
	if err != nil {
		return "", nil, err
	}
	chain := chainBlock(s, rules, application)
	log := ""
	if rules.Logs != nil {
		log = logBlock(s.ID, *rules.Logs)
	}
	if rules.Errors != nil {
		// The name leads the errors of this site into their own file.
		if named := strings.Replace(log, "    log {", "    log "+logName(s.ID)+" {", 1); log != "" {
			log = named
		} else {
			log = "    log " + logName(s.ID) + " {\n        output discard\n    }\n"
		}
		cfg.errorLogs += errorBlock(logName(s.ID), ErrorLog(s.ID), rules.Errors.Days)
	}

	var out strings.Builder
	var plain []string
	// The names of one block share its listener and certificate. target is the
	// name that plain HTTP leads to, if it is not the same one.
	write := func(names []string, target string, body func(scheme string) string) error {
		var order []string
		groups := map[string][]string{}
		for _, name := range names {
			if err := CheckMode(name, s.Mode); err != nil {
				return err
			}
			options := loaded.options(s, name)
			if groups[options] == nil {
				order = append(order, options)
			}
			groups[options] = append(groups[options], "https://"+siteAddress(s, name))
		}
		for _, options := range order {
			out.WriteString("\n" + strings.Join(groups[options], ", ") + " {\n" + options + body("https") + "}\n")
		}
		if s.Mode == "local" {
			return nil // A local name has no plain HTTP.
		}
		if rules.HTTP {
			plain = append(plain, "\nhttp://"+strings.Join(names, ", http://")+" {\n"+body("http")+"}\n")
			return nil
		}
		for _, name := range names {
			plain = append(plain, guardedRedirect(s, name, cmp.Or(target, name)))
		}
		return nil
	}
	if err = write(s.Route.Serving(s.Domain), "", func(string) string { return log + chain }); err != nil {
		return "", nil, err
	}
	if names := s.Route.Redirecting(); len(names) > 0 {
		err = write(names, s.Domain, func(scheme string) string {
			who, access := accessBlocks(s, false)
			return log + "    route {\n" + who + access + fmt.Sprintf("        redir %s://%s{uri} %d\n    }\n", scheme, siteAddress(s, s.Domain), s.Route.Code)
		})
	}
	return out.String(), plain, err
}

// connected refuses settings that chainBlock and the view do not write yet. A
// site must not look protected without being it.
func connected(r site.Routing) error {
	if waiting := r.Unconnected(); len(waiting) > 0 {
		return fmt.Errorf("not_connected: this version cannot put these settings into use: %s", strings.Join(waiting, ", "))
	}
	return nil
}

// chainBlock writes the order of a request itself, because Caddy's own order
// runs redirects before a login: access, redirects, rewrites, application. The
// limit, headers and compression wrap all of it. The privacy headers of a
// staging copy stand outside, so that they are set last and win.
func chainBlock(s site.Site, r site.Routing, application string) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, "        "+format+"\n", args...) }
	if s.Isolated() {
		b.WriteString(previewOptions)
	}
	b.WriteString("    route {\n")
	who, access := accessBlocks(s, true)
	b.WriteString(who)
	if r.MaxBody > 0 {
		line("request_body {\n            max_size %dMB\n        }", r.MaxBody)
	}
	// The rules look at what a visitor sent, and not at a header that these
	// settings put in its place.
	toApplication := func() {
		for _, h := range r.Headers {
			if h.On == "request" {
				line("request_header %s \"%s\"", h.Name, h.Value)
			}
		}
	}
	if access == "" {
		toApplication()
	}
	var response []string
	for _, h := range r.Headers {
		if h.On != "request" {
			response = append(response, fmt.Sprintf("            %s \"%s\"\n", h.Name, h.Value))
		}
	}
	if r.RealIP {
		line("request_header X-Real-IP {client_ip}")
	}
	if r.ForwardedServer {
		line("request_header X-Forwarded-Server {host}")
	}
	if len(response) > 0 {
		// Deferred, or the application's own value would stay beside this one.
		line("header {\n%s            defer\n        }", strings.Join(response, ""))
	}
	switch r.Compression {
	case "gzip":
		line("encode gzip")
	case "zstd":
		line("encode zstd gzip")
	}
	if access != "" {
		b.WriteString(access)
		toApplication()
	}
	b.WriteString(atDepth(2, append(askLines(s), cacheLines(s)...)))
	for _, x := range r.Redirects {
		line("redir %s %s %d", x.From, x.To, x.Code)
	}
	// Caddy runs only the first rewrite that matches in one block.
	for _, x := range r.Rewrites {
		line("rewrite %s %s", x.From, x.To)
	}
	b.WriteString(indent(application))
	b.WriteString("    }\n")
	return b.String()
}

// accessBlocks are the rules on addresses and bots, and a login. The first part
// says who asks and stands before everything else. The second one decides. It
// comes before every redirect, for each name of the site. The checks of
// Keelstead itself and of a certificate pass it. Both are empty for a site
// without such rules, so its file stays as it was.
func accessBlocks(s site.Site, login bool) (who, access string) {
	if !s.Route.Guarded() {
		return "", ""
	}
	first, second := guardLines(newGuard(s), login)
	return atDepth(2, first), atDepth(2, second)
}

// guardedRedirect leads one name from plain HTTP to HTTPS. Whoever a rule keeps
// out does not even get that. A password is never asked for over plain HTTP.
func guardedRedirect(s site.Site, name, target string) string {
	if s.Route.Rules == nil || !refusesAnyone(*s.Route.Rules) {
		return redirectTo(name, target)
	}
	who, access := accessBlocks(s, false)
	return fmt.Sprintf("\nhttp://%s {\n    route {\n%s%s        redir https://%s{uri} 308\n    }\n}\n", name, who, access, target)
}

// logName is how Caddy calls the logs of a site.
func logName(id string) string { return "keelstead-" + id }

// errorBlock stands in the options of the whole server, because Caddy takes the
// filter for one kind of line only there. These lines then leave the server's
// common log. A site keeps at most 30 MiB of them.
func errorBlock(name, file string, days int) string {
	return fmt.Sprintf(`    log %[1]s-errors {
        output file %[2]s {
            mode 0640
            roll_size 10MiB
            roll_keep 2
            roll_keep_for %[3]dd
        }
        format filter {
            wrap json
            fields {
                request>uri regexp "[?].*" "?"
                request>headers delete
                request>tls delete
            }
        }
        include http.log.error.%[1]s
    }
`, name, file, days)
}

// logBlock keeps at most 100 MiB for a site. Everything a visitor sent besides
// the path stays out: query strings and headers can carry passwords and keys.
func logBlock(id string, l site.AccessLog) string {
	return fmt.Sprintf(`    log {
        output file %s {
            mode 0640
            roll_size 10MiB
            roll_keep 9
            roll_keep_for %dd
        }
        format filter {
            wrap %s
            fields {
                request>uri regexp "[?].*" "?"
                request>headers delete
                request>tls delete
                resp_headers delete
            }
        }
    }
    log_append user_agent {http.request.header.User-Agent}
`, AccessLog(id), l.Days, l.Format)
}
