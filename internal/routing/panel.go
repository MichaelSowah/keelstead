// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Panel is the public address of the dashboard. Its state has a file of its own
// beside the one of the tunnel, so nothing that is wrong with it can close the
// tunnel. Pending also stands for a file that cannot be read: such an address
// is closed until the next change takes it away.
type Panel struct {
	Domain  string
	Pending bool
}

func (p Panel) On() bool    { return p.Domain != "" && !p.Pending }
func (p Panel) URL() string { return "https://" + p.Domain + "/" }

// panelMark begins what the public address adds to the startup file. It names
// the address, so the lines can be found again without any other record.
const panelMark = "\n# The public address of the dashboard: "

func (c Caddy) panelPath() string { return panelPath(c.policy) }

func panelPath(policy string) string {
	if policy == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(policy), "panel.state")
}

// PublicPanel reads the state of the public address.
func (c Caddy) PublicPanel() Panel { return readPanel(c.panelPath()) }

func readPanel(path string) Panel {
	broken := Panel{Pending: true}
	if path == "" {
		return Panel{}
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Panel{}
	}
	if err != nil || st.Mode() != 0600 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || st.Size() > 300 {
		return broken
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return broken
	}
	if string(data) == "off" {
		return Panel{}
	}
	name, pending := strings.CutPrefix(string(data), "pending ")
	if !panelName(name) {
		return broken
	}
	return Panel{name, pending}
}

// panelName reports whether a name can stand in the startup file as the address
// of the dashboard.
func panelName(name string) bool {
	domain, err := site.Domain(name)
	return err == nil && domain == name && CheckMode(name, "public") == nil
}

// panelHeaders are those of the tunnel, and what only a public address needs.
// Browsers remember HTTPS for 30 days and only for this one name, so an address
// that was given up is soon free for anything else.
var panelHeaders = strings.Replace(dashboardHeaders, "        defer\n", `        Strict-Transport-Security "max-age=2592000"
        X-Robots-Tag "noindex, nofollow"
        Cache-Control no-store
        CDN-Cache-Control no-store
        defer
`, 1)

// The address of the visitor always replaces what the visitor wrote there.
const panelVisitor = "header_up " + management.VisitorHeader + " {http.request.remote.host}"

// panelSuffix is everything the public address adds to the startup file. It
// stands behind all other blocks and changes none of them.
func panelSuffix(domain string, private []privateSite) []byte {
	if domain == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString(panelMark + domain + "\n" + redirectBlock(domain))
	fmt.Fprintf(&b, `
https://%[1]s {
    tls force_automate
%[3]s    @management expression `+"\x60"+`{http.request.hostport} == "%[1]s" && {http.request.tls.server_name} == "%[1]s"`+"\x60"+`
    handle_errors {
%[3]s        respond 503
    }
    handle @management {
        reverse_proxy unix/%[2]s {
            %[4]s
        }
    }
    respond 421
}
`, domain, management.HTTP, panelHeaders, panelVisitor)
	// A preview gets its certificate when somebody opens it for the first time.
	// Only these names can ask for one, so no stranger can invent more.
	for _, s := range private {
		b.WriteString(guardedBlock(s, guardedAddress{
			site: panelPreview(s.name, domain), tls: "    tls {\n        on_demand\n    }\n", visitor: panelVisitor,
		}))
	}
	return []byte(b.String())
}

// panelPreview is the public address of a preview, below the dashboard's own.
func panelPreview(guarded, domain string) string {
	return strings.TrimSuffix(guarded, ".localhost") + "." + domain
}

// withPanel adds the public address to every rendering that is recognized.
func (c Config) withPanel(domain string, private []privateSite) Config {
	suffix := panelSuffix(domain, private)
	if suffix == nil {
		return c
	}
	add := func(data []byte) []byte {
		if len(data) == 0 {
			return nil
		}
		return append(bytes.Clone(data), suffix...)
	}
	c.File, c.legacy = add(c.File), add(c.legacy)
	for _, older := range []**Config{&c.previous, &c.priorAPI} {
		if *older != nil {
			with := (*older).withPanel(domain, private)
			*older = &with
		}
	}
	return c
}

// withoutPanel takes the public address out of a startup file again. It finds
// nothing if a person changed those lines.
func withoutPanel(file []byte, private []privateSite) (rest []byte, domain string) {
	i := bytes.LastIndex(file, []byte(panelMark))
	if i < 0 {
		return file, ""
	}
	line, _, _ := strings.Cut(string(file[i+len(panelMark):]), "\n")
	if !panelName(line) {
		return file, ""
	}
	rest, ok := bytes.CutSuffix(file, panelSuffix(line, private))
	if !ok {
		return file, ""
	}
	return rest, line
}

var errUnknownCaddyfile = errors.New("unrecognized Caddyfile changes; refusing to overwrite")

// OpenPanel adds the public address and reloads Caddy once. The state stays
// pending, and a pending address answers nobody, until KeepPanel.
func (c Caddy) OpenPanel(ctx context.Context, base Config, domain string) error {
	if !panelName(domain) {
		return errors.New("invalid public address")
	}
	m, err := readManagement(c.policy)
	if err != nil {
		return err
	}
	if !m.Enabled() {
		return errors.New("the dashboard is off; run keelstead api enable")
	}
	if m.Panel != (Panel{}) {
		return errors.New("the public address is on already")
	}
	original, err := checked(c.path)
	if err != nil {
		return err
	}
	if !m.render(base).matches(original) {
		return errUnknownCaddyfile
	}
	if err = replace(c.panelPath(), []byte("pending "+domain), 0600, nil); err != nil {
		return err
	}
	return c.replacePanel(ctx, original, append(bytes.Clone(original), panelSuffix(domain, base.private)...))
}

// KeepPanel ends OpenPanel once the address has answered.
func (c Caddy) KeepPanel(domain string) error {
	if readPanel(c.panelPath()) != (Panel{domain, true}) {
		return errors.New("the public address changed meanwhile")
	}
	return replace(c.panelPath(), []byte(domain), 0600, nil)
}

// SuspendPanel closes the public address for the API and the agent at once. The
// startup file still has it until ClosePanel.
func (c Caddy) SuspendPanel() error {
	state := readPanel(c.panelPath())
	if state.Domain == "" {
		return nil
	}
	return replace(c.panelPath(), []byte("pending "+state.Domain), 0600, nil)
}

// ClosePanel takes the public address away and reloads Caddy once. It needs
// neither a readable state nor the tunnel. id is the ID of this server, and
// pending are the renderings that an interrupted change may have left.
func (c Caddy) ClosePanel(ctx context.Context, base Config, id string, pending ...Config) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return errors.New("invalid management server ID")
	}
	state := readPanel(c.panelPath())
	original, err := checked(c.path)
	if err != nil {
		return err
	}
	for _, choice := range append([]Config{base}, pending...) {
		rest, domain := withoutPanel(original, choice.private)
		if !choice.matches(rest) && !(Management{ID: id}).render(choice).matches(rest) {
			continue
		}
		if domain == "" && state == (Panel{}) {
			return nil
		}
		if err = c.SuspendPanel(); err != nil {
			return err
		}
		if err = c.replacePanel(ctx, original, rest); err != nil {
			return err
		}
		return replace(c.panelPath(), []byte("off"), 0600, nil)
	}
	return errUnknownCaddyfile
}

func (c Caddy) replacePanel(ctx context.Context, original, to []byte) error {
	if !bytes.Equal(original, to) {
		err := replace(c.path, to, 0644, func(path string) error {
			if err := c.validate(ctx, path); err != nil {
				return err
			}
			if fresh, err := checked(c.path); err != nil || !bytes.Equal(fresh, original) {
				return errors.New("Caddyfile changed during this change")
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return c.applyManagement(ctx)
}

// panelSite stands for the dashboard where a check expects a site.
func panelSite(domain string) site.Site {
	return site.Site{Mode: "public", Spec: site.Spec{Domain: domain}}
}

// PanelCertificate describes what Caddy presents at the public address.
func (c Caddy) PanelCertificate(ctx context.Context, domain string) Certificate {
	return c.NameCertificate(ctx, panelSite(domain), domain)
}

// ProbePanel opens the public address over this server's own Caddy, with the
// name and the certificate that a visitor gets. Only the API marks its answers.
func (c Caddy) ProbePanel(ctx context.Context, domain string) error {
	address := c.listener(panelSite(domain))
	client := http.Client{Timeout: 5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{ServerName: domain, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", address)
			}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/api/v1/", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return certificateError(err)
	}
	resp.Body.Close()
	if resp.Header.Get(management.PanelHeader) == "" {
		return fmt.Errorf("the dashboard did not answer at its public address (HTTP %d)", resp.StatusCode)
	}
	return nil
}
