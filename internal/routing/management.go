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
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/management"
)

const managementPath = "/etc/keelstead/api.state"
const managementAddress = "127.0.0.1:9443"

type Management struct {
	ID      string
	Pending bool
}

func (m Management) Enabled() bool { return m.ID != "" && !m.Pending }
func (m Management) Host() string  { return "ks-" + m.ID + ".localhost" }
func (m Management) URL() string   { return "https://" + m.Host() + ":9443/api/v1/" }

func ReadManagement() (Management, error) { return readManagement(managementPath) }
func readManagement(path string) (Management, error) {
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
	if st.Mode() != 0600 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Size() > 64 {
		return Management{}, errors.New("unsafe API state")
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
		return Management{}, errors.New("invalid API state")
	}
	return Management{id, pending}, nil
}

// An optional host-local overlay, never included in application backups.
// Do not expand the set of recognized customer configurations.
func (m Management) render(c Config) Config {
	if !m.Enabled() {
		return c
	}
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
`, h, management.HTTP)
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
		prev := m.render(*c.previous)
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
func (c Caddy) Toggle(ctx context.Context, base Config, id string, on bool, startSocket func(context.Context) error) error {
	u, err := uuid.Parse(id)
	if err != nil || u.String() != id || u == uuid.Nil {
		return errors.New("invalid management server ID")
	}
	state, err := readManagement(c.policy)
	if err != nil {
		return err
	}
	if state.ID != "" && state.ID != id {
		return errors.New("management server ID changed")
	}
	enabled := Management{ID: id}
	original, err := checked(c.path)
	if err != nil {
		return err
	}
	// Preserve the exact route generation and markers during toggles, including
	// older supported Caddyfiles. Customer upgrades have their own transaction.
	var from, to []byte
	for cfg := &base; cfg != nil; cfg = cfg.previous {
		for _, data := range [][]byte{cfg.File, cfg.legacy} {
			if len(data) == 0 {
				continue
			}
			with := enabled.render(Config{File: data}).File
			if (!state.Enabled() && bytes.Equal(original, data)) || ((state.Enabled() || state.Pending) && bytes.Equal(original, with)) {
				from, to = data, with
				break
			}
		}
		if from != nil {
			break
		}
	}
	if from == nil {
		return errors.New("unrecognized Caddyfile changes; refusing to overwrite")
	}
	if !state.Pending && state.Enabled() == on {
		return nil
	}
	if on {
		if state.Pending {
			return errors.New("finish interrupted API disable first")
		}
		if err = c.checkPort(); err != nil {
			return err
		}
	} else {
		to = from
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
	}
	return replace(c.policy, []byte(value), 0600, nil)
}

func applyManagement(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := helper.Command(ctx, "/usr/bin/systemctl", "reload-or-restart", "caddy.service").Run(); err != nil {
		return errors.New("Caddy management reload failed")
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
