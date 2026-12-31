// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// The first pins of a proxy know only one name for everything. A site whose
// versions have choices uses another folder, so the rules and the files of every
// earlier proxy stay as they are:
//
//	.upstreams/SITE/DIGEST/SCHEME/SENDS/ADDRESS:PORT/NAME/PORT
//
// NAME is what the certificate has to fit. Caddy never looks it up. SENDS says
// whether the service hears that name or the one of the visitor. The last part
// is "default" if the address was given without a port.
const defaultPort = "default"

// newPin describes the approved destination of the version that is online.
func newPin(s site.Site) (pin, error) {
	u, err := site.OriginURL(s.Active.Origin.URL)
	if err != nil {
		return pin{}, err
	}
	p := pin{site: s.ID, digest: s.Active.Digest, scheme: u.Scheme, address: s.Active.Origin.Address, host: u.Host}
	if s.HasForwards() {
		return p.choices(s.Active.Host), nil
	}
	return p, nil
}

// choices is the same destination for the rules that read the choices. Without
// one of its own a version sends the name of the service, as it always did.
func (p pin) choices(sends string) pin {
	if sends == "" {
		sends = site.SendsUpstream
	}
	p.sends = sends
	return p
}

// parts are the folders and the file of a binding below Caddy's directory. The
// first four can have neighbours. Everything below belongs to one version.
func (p pin) parts() []string {
	if p.sends == "" {
		return []string{"keelstead", ".pins", p.site, p.digest, p.scheme, p.address, p.host}
	}
	name, port, found := strings.Cut(p.host, ":")
	if !found {
		port = defaultPort
	}
	return []string{"keelstead", ".upstreams", p.site, p.digest, p.scheme, p.sends, p.address, name, port}
}

// forwardBlocks answers from the destination of the version that the live marker
// names, once for each scheme and each name to send.
func forwardBlocks(root, id, more string) string {
	out := ""
	for _, scheme := range []string{"http", "https"} {
		for _, sends := range []string{site.SendsUpstream, site.SendsVisitor} {
			host := "{authority}"
			if sends == site.SendsVisitor {
				// Said on purpose: Caddy sends the address of the service to
				// one with HTTPS otherwise.
				host = "{http.request.hostport}"
			}
			out += fmt.Sprintf(`            @%[1]s_%[2]s file {
                root "%[3]s/{vars.ks_digest}/%[1]s/%[2]s"
                try_files */*/*
            }
            handle @%[1]s_%[2]s {
                map {file_match.relative} {dial} {name} {authority} {
                    ~^/?([0-9.:]+)/([a-z0-9.-]+)/default$ ${1} ${2} ${2}
                    ~^/?([0-9.:]+)/([a-z0-9.-]+)/([0-9]+)$ ${1} ${2} "${2}:${3}"
                }
                reverse_proxy {dial} {
                    header_up Host %[4]s
                    header_down X-Keelstead-Revision {vars.ks_revision}
%[5]s`, scheme, sends, filepath.Join(root, ".upstreams", id), host, proxyLine(5, more))
			if scheme == "https" {
				// Never reuse TLS connections across names sharing an IP. The
				// certificate has to fit the approved name, whatever is sent.
				out += `                    transport http {
                        tls
                        tls_server_name {name}
                        keepalive off
                    }
`
			}
			out += "                }\n            }\n"
		}
	}
	return out + "            respond 503\n"
}
