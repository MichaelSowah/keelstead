// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// A request may take 60 seconds to arrive and its response 60 seconds in all,
// both from the start of the request, so nothing an operator opened outlives a
// sign-out by more than that. A WebSocket has its own limit in privateBlock.
// HTTP/3 has no such limit in Caddy.
// The dashboard shares the listener and answers within a few seconds.
const privateOptions = `{
    auto_https disable_redirects
    skip_install_trust
    servers 127.0.0.1:9443 {
        protocols h1 h2
        timeouts {
            read_body 60s
            write 60s
        }
    }
}

`

// withPrivate adds one guarded address for each private site behind the
// dashboard's own block. No release before this one wrote such a file, so no
// older rendering is recognized in its place.
func (m Management) withPrivate(c Config) Config {
	var blocks strings.Builder
	for _, s := range c.private {
		blocks.WriteString(privateBlock(s))
	}
	file := withOverlay(Config{File: c.File}, m.dashboardBlock()+blocks.String()).File
	c.File = append([]byte(privateOptions), bytes.TrimPrefix(file, []byte(globalOptions))...)
	c.legacy, c.previous, c.priorAPI = nil, nil, nil
	return c
}

// privateBlock asks the API about every request before it looks for a
// backend. The API answers for this host name only through this block, and
// the client chooses neither its path nor its method. The question names the
// site itself, because its address can pass to another one. The access cookie
// is removed before the application sees the request. No service worker may
// start here: it could answer Keelstead's entry page in the browser. Only that
// page may keep its link to the dashboard tab that opened it. The browser cuts
// the link for every other page, however the operator got there.
func privateBlock(s privateSite) string {
	return fmt.Sprintf(`
https://%[1]s:9443 {
    bind 127.0.0.1
    tls internal
    header {
        X-Keelstead-Access private
        Cache-Control no-store
        Referrer-Policy no-referrer
        X-Robots-Tag noindex
        defer
    }
    @pages not path %[3]s
    header @pages {
        Cross-Origin-Opener-Policy same-origin-allow-popups
        defer
    }
    @site expression `+"\x60"+`{http.request.hostport} == "%[1]s:9443" && {http.request.tls.server_name} == "%[1]s"`+"\x60"+`
    handle_errors {
        header X-Keelstead-Access private
        header Cache-Control no-store
        respond 503
    }
    handle @site {
        route {
            @worker header Service-Worker *
            respond @worker 403
            @entry path %[3]s
            reverse_proxy @entry unix/%[2]s
            forward_auth unix/%[2]s {
                uri /check
                header_up X-Keelstead-Site %[5]s
            }
            request_header Cookie "(^|;\s*)%[4]s=[^;]*" ""
            request_header Cookie "^;\s*" ""
            @live file {
                root "/etc/caddy/keelstead/%[1]s"
                try_files *.live *.live
            }
            handle @live {
                map {file_match.relative} {backend} {revision} {
                    ~^/?([0-9]+)-([0-9]+)[.]live$ ${1} ${2}
                }
                reverse_proxy 127.0.0.1:{backend} {
                    header_down X-Keelstead-Revision {revision}
                    stream_timeout 60s
                }
            }
            respond 503
        }
    }
    respond 421
}
`, s.name, management.HTTP, site.PreviewPath, management.PreviewCookie, s.id)
}

// verifyPrivate checks the application and its guard on their own. There is
// no way around the guard, not even for Keelstead.
func (c Caddy) verifyPrivate(ctx context.Context, s site.Site) error {
	client := func(dial func(context.Context, string, string) (net.Conn, error)) *http.Client {
		return &http.Client{Timeout: 3 * time.Second,
			Transport:     &http.Transport{DisableKeepAlives: true, DialContext: dial, DialTLSContext: dial},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	get := func(client *http.Client, scheme string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+s.Domain+":"+site.PreviewPort+s.Health, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		return resp, err
	}
	if !s.Stopped {
		resp, err := get(client(func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", fmt.Sprintf("127.0.0.1:%d", s.Active.Port))
		}), "http")
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			return errors.New("unexpected response from the private site")
		}
	}
	m, err := readManagement(c.policy)
	if err != nil || !m.Enabled() {
		return err
	}
	pem, err := os.ReadFile(c.ca)
	if err != nil {
		return err
	}
	cfg := &tls.Config{ServerName: s.Domain, MinVersion: tls.VersionTLS12, RootCAs: x509.NewCertPool()}
	if !cfg.RootCAs.AppendCertsFromPEM(pem) {
		return errors.New("cannot load Caddy local CA")
	}
	resp, err := get(client(func(ctx context.Context, _, _ string) (net.Conn, error) {
		if c.previewDial != nil {
			return c.previewDial(cfg)
		}
		return (&tls.Dialer{Config: cfg}).DialContext(ctx, "tcp4", managementAddress)
	}), "https")
	if err != nil {
		return err
	}
	// 503 is the answer while the agent cannot decide. Nothing opens then.
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusServiceUnavailable ||
		resp.Header.Get("X-Keelstead-Access") != "private" || resp.Header.Get("X-Keelstead-Revision") != "" {
		return errors.New("the private address does not ask for access")
	}
	return nil
}
