// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/management"
)

var errInvalidManagement = errors.New("invalid API state; run keelstead api disable")

const managementPath = "/etc/keelstead/api.state"
const managementAddress = "127.0.0.1:9443"

type Management struct {
	ID      string
	Pending bool
	// Panel is the public address beside the tunnel, if there is one.
	Panel Panel
}

func (m Management) Enabled() bool        { return m.ID != "" && !m.Pending }
func (m Management) Host() string         { return "ks-" + m.ID + ".localhost" }
func (m Management) DashboardURL() string { return "https://" + m.Host() + ":9443/" }
func (m Management) URL() string          { return m.DashboardURL() + "api/v1/" }

// PublicHost is the name under which the dashboard answers the internet now, or
// nothing.
func (m Management) PublicHost() string {
	if !m.Enabled() || !m.Panel.On() {
		return ""
	}
	return m.Panel.Domain
}

func ReadManagement() (Management, error) { return readManagement(managementPath) }
func readManagement(path string) (Management, error) {
	m, err := readTunnel(path)
	if err != nil {
		return m, err
	}
	m.Panel = readPanel(panelPath(path))
	return m, nil
}

func readTunnel(path string) (Management, error) {
	if path == "" {
		return Management{}, nil
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Management{}, nil
	}
	if err != nil {
		return Management{}, err
	}
	if st.Mode() != 0600 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return Management{}, fmt.Errorf("unsafe API state at %s: expected a regular file owned by root with mode 0600", path)
	}
	if st.Size() > 64 {
		return Management{}, errInvalidManagement
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return Management{}, err
	}
	if string(data) == "off" {
		return Management{}, nil
	}
	id, pending := strings.CutPrefix(string(data), "pending ")
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id || parsed == uuid.Nil {
		return Management{}, errInvalidManagement
	}
	return Management{ID: id, Pending: pending}, nil
}

// An optional host-local overlay, never included in application backups.
// Do not expand the set of recognized customer configurations.
func (m Management) render(c Config) Config {
	if !m.Enabled() {
		return c
	}
	if m.Panel.On() {
		return m.renderTunnel(c).withPanel(m.Panel.Domain, c.private)
	}
	return m.renderTunnel(c)
}

func (m Management) renderTunnel(c Config) Config {
	if len(c.private) > 0 {
		with := m.withPrivate(c)
		// v0.4.7 wrote no address for a copy.
		if old := c; slices.ContainsFunc(c.private, func(p privateSite) bool { return p.copied }) {
			old.private = slices.DeleteFunc(slices.Clone(c.private), func(p privateSite) bool { return p.copied })
			prior := m.renderTunnel(old)
			with.priorAPI = &prior
		}
		return with
	}
	old := m.overlay(c, "")
	fallback := `
https://:9443 {
    bind 127.0.0.1
    respond 421
}
`
	previous := m.overlay(c, fallback)
	previous.priorAPI = &old
	rc := m.renderOverlay(c, fallback, true)
	rc.priorAPI = &previous
	current := withOverlay(c, m.dashboardBlock())
	current.priorAPI = &rc
	return current
}

const dashboardHeaders = `    header {
        Content-Security-Policy "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'; worker-src 'none'"
        X-Content-Type-Options nosniff
        Referrer-Policy no-referrer
        X-Frame-Options DENY
        Permissions-Policy "camera=(), microphone=(), geolocation=()"
        defer
    }
`

// Reject the wrong authority before forwarding to the socket. The API
// owns the exact navigation and asset allowlists, including 404 responses.
func (m Management) dashboardBlock() string {
	return fmt.Sprintf(`
https://%[1]s:9443 {
    bind 127.0.0.1
    tls internal
%[3]s    @management expression `+"\x60"+`{http.request.hostport} == "%[1]s:9443" && {http.request.tls.server_name} == "%[1]s"`+"\x60"+`
    handle_errors {
%[3]s        header Cache-Control no-store
        respond 503
    }
    handle @management {
        reverse_proxy unix/%[2]s
    }
    respond 421
}

https://:9443 {
    bind 127.0.0.1
%[3]s    respond 421
}
`, m.Host(), management.HTTP, dashboardHeaders)
}

// Retain exact v0.3.4 renderings for upgrade and interrupted toggles.
func (m Management) overlay(c Config, fallback string) Config {
	return m.renderOverlay(c, fallback, false)
}

func (m Management) renderOverlay(c Config, fallback string, redact bool) Config {
	h := m.Host()
	block := fmt.Sprintf(`
https://%[1]s:9443 {
    bind 127.0.0.1
    tls internal
    @api expression `+"\x60"+`{http.request.hostport} == "%[1]s:9443" && {http.request.tls.server_name} == "%[1]s" && {http.request.uri.path}.startsWith("/api/v1/")`+"\x60"+`
    handle @api {
        reverse_proxy unix/%[2]s
    }
    respond 421
}
`, h, management.HTTP) + fallback
	// Handle upstream failures locally. Caddy's default error logger can
	// otherwise include request headers, including a CSRF proof.
	if redact {
		block = strings.Replace(block, "    handle @api {", "    handle_errors {\n        respond 503\n    }\n    handle @api {", 1)
	}
	return withOverlay(c, block)
}

func withOverlay(c Config, block string) Config {
	add := func(data []byte) []byte {
		if len(data) == 0 {
			return nil
		}
		if string(data) == Bootstrap {
			return []byte(globalOptions + Bootstrap + block)
		}
		return append(bytes.Clone(data), block...)
	}
	c.File = add(c.File)
	c.legacy = add(c.legacy)
	if c.previous != nil {
		prev := withOverlay(*c.previous, block)
		c.previous = &prev
	}
	return c
}

func PortAvailable() error {
	l, err := net.Listen("tcp4", managementAddress)
	if err != nil {
		return fmt.Errorf("management port %s is in use or unavailable: %w", managementAddress, err)
	}
	defer l.Close()
	u, err := net.ListenPacket("udp4", managementAddress)
	if err != nil {
		return fmt.Errorf("management UDP port %s unavailable: %w", managementAddress, err)
	}
	return u.Close()
}

// Toggle is called under the host writer. Publish intent before changing the
// startup file. Either side of its atomic rename is accepted on recovery.
// Pending never grants agent access. Recover a pending operation to off.
func (c Caddy) Toggle(ctx context.Context, base Config, id string, on bool, startSocket func(context.Context) error, pending ...Config) error {
	u, err := uuid.Parse(id)
	if err != nil || u.String() != id || u == uuid.Nil {
		return errors.New("invalid management server ID")
	}
	state, err := readManagement(c.policy)
	if !on && (errors.Is(err, errInvalidManagement) || state.ID != "" && state.ID != id) {
		// Only a known customer file, optionally carrying this server's
		// exact overlay, can authorize repair of a damaged policy.
		state, err = Management{Pending: true, Panel: readPanel(c.panelPath())}, nil
	}
	if err != nil {
		return err
	}
	if state.ID != "" && state.ID != id {
		return errors.New("management server ID changed")
	}
	// Without the tunnel there is no dashboard, so its public address goes too.
	enabled := Management{ID: id}
	if on {
		enabled.Panel = state.Panel
	}
	original, err := checked(c.path)
	if err != nil {
		return err
	}
	// Preserve the exact route generation and markers during toggles, including
	// older supported Caddyfiles. Customer upgrades have their own transaction.
	// Private sites live in the overlay, whichever customer file it follows.
	choices := []Config{base}
	if !on {
		choices = append(choices, pending...)
	}
	var to []byte
	for _, choice := range choices {
		for cfg := &choice; cfg != nil && to == nil; cfg = cfg.previous {
			for _, data := range [][]byte{cfg.File, cfg.legacy} {
				if len(data) == 0 {
					continue
				}
				with := enabled.render(Config{File: data, private: choice.private, errorLogs: cfg.errorLogs})
				rest := original
				if !on {
					rest, _ = withoutPanel(original, choice.private)
				}
				plain, managed := bytes.Equal(rest, data), with.matches(rest)
				if !on && (plain || managed) {
					to = data
					break
				}
				if on && ((!state.Enabled() && plain) || (state.Enabled() && managed)) {
					to = with.File
					break
				}
			}
		}
		if to != nil {
			break
		}
	}
	if to == nil {
		return errors.New("unrecognized Caddyfile changes; refusing to overwrite")
	}
	if !state.Pending && state.Enabled() == on && bytes.Equal(original, to) {
		return nil
	}
	if on {
		if state.Pending {
			return errors.New("finish interrupted API disable first")
		}
		if !state.Enabled() {
			if err = c.checkPort(); err != nil {
				return err
			}
		}
	}
	if err = replace(c.policy, []byte("pending "+id), 0600, nil); err != nil {
		return err
	}
	// Keep the intent pending until socket activation succeeds. A crash
	// here leaves no committed grant even if systemd already started it.
	if on {
		if err = startSocket(ctx); err != nil {
			return err
		}
	}

	if !bytes.Equal(original, to) {
		err = replace(c.path, to, 0644, func(path string) error {
			if e := c.validate(ctx, path); e != nil {
				return e
			}
			fresh, e := checked(c.path)
			if e != nil || !bytes.Equal(fresh, original) {
				return errors.New("Caddyfile changed during API toggle")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	// A port clash can leave Caddy stopped. Disable must also start it again.
	if err = c.applyManagement(ctx); err != nil {
		return err
	}
	value := "off"
	if on {
		value = id
	} else if state.Panel != (Panel{}) {
		if err = replace(c.panelPath(), []byte("off"), 0600, nil); err != nil {
			return err
		}
	}
	return replace(c.policy, []byte(value), 0600, nil)
}

func applyManagement(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return reloadManagement(func(args ...string) error { return helper.Command(ctx, "/usr/bin/systemctl", args...).Run() })
}

func reloadManagement(run func(...string) error) error {
	if run("is-active", "--quiet", "caddy.service") != nil {
		if err := run("reset-failed", "caddy.service"); err != nil {
			return fmt.Errorf("cannot clear Caddy startup limit: %w", err)
		}
	}
	if err := run("reload-or-restart", "caddy.service"); err != nil {
		return fmt.Errorf("Caddy management reload failed: %w", err)
	}
	return nil
}

// Verify the actual origin using Caddy's local trust root. Never follow a
// redirect or rely on proxy environment variables to reach the local service.
func (m Management) Probe(ctx context.Context) (string, error) {
	data, err := os.ReadFile(localCA)
	if err != nil {
		return "", err
	}
	b, _ := pem.Decode(data)
	roots := x509.NewCertPool()
	if b == nil || !roots.AppendCertsFromPEM(data) {
		return "", errors.New("invalid Caddy root certificate")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: m.Host(), MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", managementAddress)
		}}
	req, err := http.NewRequestWithContext(ctx, "GET", m.URL(), nil)
	if err != nil {
		return "", err
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return "", fmt.Errorf("management port 9443 conflict or TLS listener unavailable: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 128))
	if err != nil || res.StatusCode != 200 || string(body) != "{\"status\":\"inert\"}\n" {
		return "", fmt.Errorf("management upstream unavailable on 9443 (HTTP %d)", res.StatusCode)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b.Bytes)), nil
}
