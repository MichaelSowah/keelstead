// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package routing owns the complete Caddy startup file and TLS checks.
package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// serverOptions is the only place for options of the whole server. Caddy takes
// some of them for each listener, such as trusted proxies, and none for a site.
func serverOptions(servers string) string {
	return "{\n    auto_https disable_redirects\n    skip_install_trust\n" + servers + "}\n\n"
}

var globalOptions = serverOptions("")

const Bootstrap = "http://127.0.0.1:8080 {\n    bind 127.0.0.1\n    respond \"Keelstead\" 200\n}\n"

// Append a second policy so a preview can never relax the app's own CSP.
// Request hints are for integration adapters, never for authentication.
const stageCSP = "default-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'self'; object-src 'none'; img-src 'self' data: blob:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'"
const previewOptions = `    request_header X-Keelstead-Environment staging
    request_header X-Keelstead-Integrations disabled
    header {
        +Content-Security-Policy "` + stageCSP + `"
        Cache-Control "no-store"
        Referrer-Policy "no-referrer"
        defer
    }
`
const localCA = "/var/lib/caddy/.local/share/caddy/pki/authorities/local/root.crt"

// ErrCertificate means that a name has no usable certificate yet.
var ErrCertificate = errors.New("the certificate of this name is not in use yet")

var ErrUntouched = errors.New("Caddy startup file unchanged")

func CheckMode(domain, mode string) error {
	name, err := site.Domain(domain)
	if err != nil || name != domain {
		return errors.New("invalid route domain")
	}
	switch mode {
	case "local":
		// Only a private site can have a preview address. See render.
		if strings.HasSuffix(name, ".test") || site.PreviewHost(name) {
			return nil
		}
		return errors.New("local HTTPS requires a .test hostname")
	case "public":
		for _, suffix := range []string{".test", ".localhost", ".local", ".internal", ".invalid", ".example", ".home.arpa"} {
			if strings.HasSuffix(name, suffix) {
				return errors.New("public HTTPS requires a public hostname")
			}
		}
		return nil
	}
	return errors.New("choose local or public HTTPS")
}

// Config separates the listener configuration from per-site targets.
// A release change can then leave unrelated TLS handshakes undisturbed.
type Config struct {
	priorAPI *Config // dev.1 management overlay before the fallback 421
	previous *Config // literal static and proxy routes before marker support
	pins     map[string]pin
	roots    map[string]folderRoot
	choices  map[string]choiceMarker
	legacy   []byte // exact previous render for the first switch after an upgrade
	File     []byte
	Targets  map[string]string
	// private lists the sites only a signed-in operator may open. They are
	// never part of File, which visitors use. See Management.render.
	private []privateSite
	// errorLogs stand in the options of the whole server.
	errorLogs string
}

// globals puts the error logs of the sites into the options of the server.
func (c Config) globals(options string) string {
	return strings.TrimSuffix(options, "}\n\n") + c.errorLogs + "}\n\n"
}

// Keeping returns c with the marker of one name left as it is in from. When a
// site moves to another main name, visitors use the old marker until the reload.
// Install the result without Keeping afterwards. That needs no reload.
func (c Config) Keeping(from Config, name string) Config {
	if live := from.Targets[name]; live != "" {
		c.Targets = maps.Clone(c.Targets)
		c.Targets[name] = live
	}
	return c
}

// privateSite is one guarded address. A copy has it beside its local one, so
// visitors to the server itself still use File. Its block is the same but for
// the policy of copies.
type privateSite struct {
	name, id, application string
	copied                bool
	static                bool // Caddy itself serves its files.
}

func Render(sites []site.Site) (Config, error) {
	return render(sites, "/etc/caddy/keelstead")
}

// RenderReturning renders the same sites while Caddy fetches the automatic
// certificates of some names. It still loads their imported ones and serves
// those, so visitors notice nothing. Caddy would otherwise ask for a certificate
// only after the imported one is gone, and visitors would see an error.
func RenderReturning(sites []site.Site, names []string) (Config, error) {
	return render(sites, "/etc/caddy/keelstead", names...)
}

func render(sites []site.Site, root string, returning ...string) (Config, error) {
	cfg, err := renderVersion(sites, root, false, returning...)
	if err != nil {
		return Config{}, err
	}
	// No earlier version wrote such a file, so none is recognized in its place.
	if slices.ContainsFunc(sites, func(s site.Site) bool { return s.Revision > 0 && !s.Private && s.Route != nil }) {
		cfg.legacy = nil
		return cfg, nil
	}
	if slices.ContainsFunc(sites, func(s site.Site) bool { return s.Revision > 0 && s.Type == "proxy" && s.HasForwards() }) {
		return cfg, nil // Nor one with these.
	}
	for _, s := range sites {
		if s.Direct() && s.Revision > 0 {
			previous, err := renderVersion(sites, root, true)
			if err != nil {
				return Config{}, err
			}
			cfg.previous = &previous
			break
		}
	}
	return cfg, nil
}

func renderVersion(sites []site.Site, root string, literal bool, returning ...string) (Config, error) {
	cfg := Config{File: []byte(Bootstrap), Targets: map[string]string{}, pins: map[string]pin{}, roots: map[string]folderRoot{}, choices: map[string]choiceMarker{}}
	blocks := make([]string, 0, len(sites))
	var redirects, asking []string
	// The list is in the order of the names, and a site can get another name.
	// The file must not depend on that, or Keelstead would not recognize it.
	sites = slices.SortedStableFunc(slices.Values(sites), func(a, b site.Site) int { return strings.Compare(a.ID, b.ID) })
	loaded, err := loadedCertificates(sites, returning)
	if err != nil {
		return Config{}, err
	}
	for _, s := range sites {
		if s.Revision == 0 {
			continue
		}
		if err := CheckMode(s.Domain, s.Mode); err != nil {
			return Config{}, err
		}
		if s.Private != site.PreviewHost(s.Domain) || s.Private && s.Type == "proxy" && !s.HasForwards() {
			return Config{}, errors.New("a private site needs a preview address, and only a private site may have one")
		}
		if (!s.Direct() && s.Active.Port == 0) || s.Revision < 1 {
			return Config{}, errors.New("invalid route")
		}
		if s.Private {
			if !backup.ValidID(s.ID) {
				return Config{}, errors.New("a private site needs its ID")
			}
			if err := cfg.guard(s, root); err != nil {
				return Config{}, err
			}
			continue
		}
		if s.Isolated() && s.Mode != "local" {
			return Config{}, errors.New("staging requires local HTTPS")
		}
		if s.Isolated() && backup.ValidID(s.ID) {
			if err := cfg.guard(s, root); err != nil {
				return Config{}, err
			}
		}
		if s.Route != nil {
			own, plain, err := cfg.routeBlocks(s, root, loaded)
			if err != nil {
				return Config{}, err
			}
			blocks, redirects = append(blocks, own), append(redirects, plain...)
			if s.Route.Asks() {
				asking = append(asking, s.ID)
			}
			continue
		}
		if s.Mode == "public" {
			redirects = append(redirects, redirectBlock(s.Domain))
		}
		address, options := siteAddress(s, s.Domain), loaded.options(s, s.Domain)
		if s.Isolated() {
			options += previewOptions
		}
		if s.Direct() && literal {
			block, err := literalBlock(s, address, options)
			if err != nil {
				return Config{}, err
			}
			blocks = append(blocks, block)
			continue
		}
		application, err := cfg.application(s, root, "")
		if err != nil {
			return Config{}, err
		}
		blocks = append(blocks, "\nhttps://"+address+" {\n"+options+atDepth(1, askLines(s))+application+"}\n")
	}
	sort.Slice(cfg.private, func(i, j int) bool { return cfg.private[i].name < cfg.private[j].name })
	if len(blocks) > 0 {
		sort.Strings(blocks)
		cfg.File = []byte(cfg.globals(globalOptions) + Bootstrap + strings.Join(blocks, ""))
	}
	if len(asking) > 0 {
		redirects = append(redirects, loginBlock(asking))
	}
	if len(redirects) != 0 {
		sort.Strings(redirects)
		cfg.legacy = cfg.File
		cfg.File = append(bytes.Clone(cfg.File), strings.Join(redirects, "")...)
	}
	// Staging postdates redirects. Recognize exactly the old managed
	// configuration without preview headers on the next route change.
	if bytes.Contains(cfg.File, []byte(previewOptions)) {
		cfg.legacy = bytes.ReplaceAll(cfg.File, []byte(previewOptions), nil)
	}
	return cfg, nil
}

// guard adds the address where only a signed-in operator opens a site.
func (cfg *Config) guard(s site.Site, root string) error {
	application, err := cfg.application(s, root, "stream_timeout 60s")
	cfg.private = append(cfg.private, privateSite{name: s.GuardedHost(), id: s.ID, application: application, copied: !s.Private, static: s.Type == "static"})
	return err
}

// application answers from the release that the live marker names. A request
// reads it each time, so a new release needs no reload. more is added to every
// reverse_proxy.
func (cfg *Config) application(s site.Site, root, more string) (string, error) {
	if s.Direct() {
		// The same checks as before, also for what the old file does not use.
		if _, err := literalBlock(s, "", ""); err != nil {
			return "", err
		}
		return cfg.directApplication(s, root, more)
	}
	if !s.Stopped {
		cfg.Targets[s.Domain] = liveTarget(s)
	}
	// Retry the glob once if a rename lands between the directory read and
	// stat. The one matched filename supplies both the backend and revision.
	return fmt.Sprintf(`    @live file {
        root "%s"
        try_files *.live *.live
    }
    handle @live {
        map {file_match.relative} {backend} {revision} {
            ~^/?([0-9]+)-([0-9]+)[.]live$ ${1} ${2}
        }
        reverse_proxy 127.0.0.1:{backend} {
            header_down X-Keelstead-Revision {revision}
%s        }
    }
    respond 503
`, filepath.Join(root, s.Domain), proxyLine(3, more)), nil
}

func proxyLine(depth int, line string) string {
	if line == "" {
		return ""
	}
	return atDepth(depth, strings.Split(line, "\n"))
}

func liveTarget(s site.Site) string { return fmt.Sprintf("%d-%d.live", s.Active.Port, s.Revision) }

func redirectBlock(domain string) string { return redirectTo(domain, domain) }

func redirectTo(name, target string) string {
	return fmt.Sprintf("\nhttp://%s {\n    redir https://%s{uri} 308\n}\n", name, target)
}

func (c Config) matches(b []byte) bool {
	return c.priorAPI != nil && c.priorAPI.matches(b) || bytes.Equal(c.File, b) || len(c.legacy) > 0 && bytes.Equal(c.legacy, b) || c.previous != nil && c.previous.matches(b)
}

type Caddy struct {
	policy           string
	applyManagement  func(context.Context) error
	checkPort        func() error
	path, backup, ca string
	validate         func(context.Context, string) error
	reload           func(context.Context) error
	// certAddress replaces local Caddy's HTTPS listener in tests.
	certAddress string
	// group replaces Caddy's group in tests.
	group func() (int, error)
	// previewDial replaces its private listener in tests.
	previewDial func(*tls.Config) (net.Conn, error)
}

func System() Caddy {
	return Caddy{
		policy: managementPath, checkPort: PortAvailable, applyManagement: applyManagement,
		path: "/etc/caddy/Caddyfile", backup: "/var/lib/keelstead/Caddyfile.previous", ca: localCA,
		validate: func(ctx context.Context, path string) error {
			ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			cmd := helper.Command(ctx, "/usr/sbin/runuser", "-u", "caddy", "--", "/usr/bin/caddy", "validate", "--config", path, "--adapter", "caddyfile")
			cmd.Env = []string{"HOME=/var/lib/caddy", "PATH=/usr/bin:/usr/sbin"}
			if err := cmd.Run(); err != nil {
				return errors.New("Caddy rejected generated configuration")
			}
			return nil
		},
		reload: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			cmd := helper.Command(ctx, "/usr/bin/systemctl", "reload", "caddy.service")
			cmd.Env = []string{"PATH=/usr/bin:/usr/sbin"}
			if err := cmd.Run(); err != nil {
				return errors.New("Caddy reload failed")
			}
			return nil
		},
	}
}

func checked(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0644 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, errors.New("unexpected Caddyfile owner or permissions")
	}
	return os.ReadFile(path)
}

func replace(path string, content []byte, mode os.FileMode, validate func(string) error) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := os.CreateTemp(dir.Name(), ".keelstead-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(content); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if validate != nil {
		if err = validate(f.Name()); err != nil {
			return err
		}
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return dir.Sync()
}

// Install accepts only the expected startup file and target. Recovery can
// also resume a change between the marker update, file swap and reload.
func (c Caddy) Install(ctx context.Context, from, to Config, recovering bool) error {
	if step, needed := markerStep(from, to); needed && !recovering {
		if err := c.install(ctx, from, step, false, false); err != nil {
			return err
		}
		if err := c.install(ctx, step, to, false, false); err != nil {
			// The rules already changed. Never report an untouched file.
			return fmt.Errorf("switch incomplete: %v", err)
		}
		return nil
	}
	return c.install(ctx, from, to, recovering, false)
}

// Restore applies both sides of a possibly interrupted change idempotently.
// Confirm checks the resulting target and performs the only recovery reload.
func (c Caddy) Restore(ctx context.Context, from, to Config, s site.Site) error {
	if err := c.install(ctx, from, to, true, true); err != nil {
		return err
	}
	return c.Confirm(ctx, to, s)
}

func (c Caddy) install(ctx context.Context, from, to Config, recovering, deferReload bool) error {
	m, e := readManagement(c.policy)
	if e != nil {
		return errors.Join(ErrUntouched, e)
	}
	from, to = m.render(from), m.render(to)
	var original []byte
	valid := func() error {
		b, err := checked(c.path)
		if err != nil {
			return err
		}
		if original != nil && !bytes.Equal(original, b) {
			return errors.New("Caddyfile changed during validation")
		}
		original = b
		if !from.matches(b) && !(recovering && to.matches(b)) {
			return errors.New("unrecognized Caddyfile changes; refusing to overwrite")
		}
		return nil
	}
	if err := valid(); err != nil {
		return errors.Join(ErrUntouched, err)
	}
	upgrading := from.previous != nil && from.previous.matches(original) || recovering && to.previous != nil && to.previous.matches(original)
	update := func() error {
		for domain, p := range to.pins {
			if upgrading || recovering || from.Targets[domain] != to.Targets[domain] || !bytes.Equal(from.File, to.File) {
				if err := c.checkPin(p, true); err != nil {
					return errors.Join(ErrUntouched, err)
				}
			}
		}
		for domain, r := range to.roots {
			if upgrading || recovering || from.Targets[domain] != to.Targets[domain] || !bytes.Equal(from.File, to.File) {
				if err := c.checkRoot(r, true); err != nil {
					return errors.Join(ErrUntouched, err)
				}
			}
		}
		for domain, m := range to.choices {
			if upgrading || recovering || from.Targets[domain] != to.Targets[domain] || !bytes.Equal(from.File, to.File) {
				if err := c.checkChoices(m, true); err != nil {
					return errors.Join(ErrUntouched, err)
				}
			}
		}
		return c.applyTargets(from.Targets, to.Targets, recovering, upgrading)
	}
	if bytes.Equal(from.File, to.File) && bytes.Equal(original, to.File) {
		return update()
	}
	if !recovering {
		if err := replace(c.backup, original, 0600, nil); err != nil {
			return errors.Join(ErrUntouched, err)
		}
	}
	err := replace(c.path, to.File, 0644, func(path string) error {
		if err := c.validate(ctx, path); err != nil {
			return errors.Join(ErrUntouched, err)
		}
		if err := valid(); err != nil {
			return errors.Join(ErrUntouched, err)
		}
		return update()
	})
	if err != nil || deferReload {
		return err
	}
	return c.reload(ctx)
}

// Force the connection to local Caddy while verifying the hostname, chain,
// revision marker and real upstream response. Never follow a redirect.
func (c Caddy) Verify(ctx context.Context, s site.Site) error {
	if s.Private {
		return c.verifyPrivate(ctx, s)
	}
	return c.verifySite(ctx, s, s.Domain)
}

// get asks local Caddy for one path under one name of a site. It passes the
// rules on visitors, because it checks the site behind them.
func (c Caddy) get(ctx context.Context, s site.Site, name, path string) (*http.Response, error) {
	header := http.Header{}
	if s.Route.Guarded() {
		secret, err := c.checkSecret(s.ID)
		if err != nil {
			return nil, err
		}
		header.Set(checkHeader, secret)
	}
	return c.request(ctx, s, name, path, header)
}

func (c Caddy) request(ctx context.Context, s site.Site, name, path string, header http.Header) (*http.Response, error) {
	port := "443"
	cfg := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12}
	if s.Mode == "local" {
		port = "8443"
		pem, err := os.ReadFile(c.ca)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("cannot load Caddy local CA")
		}
	}
	// An imported certificate can come from an authority that this server does
	// not know. The operator accepted that, so here only the certificate counts.
	if imported, ok := s.Route.Certificate(name); ok {
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(state tls.ConnectionState) error {
			if fmt.Sprintf("%x", sha256.Sum256(state.PeerCertificates[0].Raw)) != imported.Fingerprint {
				return ErrCertificate
			}
			return nil
		}
	}
	transport := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:"+port)
		}}
	client := http.Client{Timeout: 3 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+":"+port+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header = header
	return client.Do(req)
}

// verifySite expects the site itself under one of the names that serve it.
func (c Caddy) verifySite(ctx context.Context, s site.Site, name string) error {
	resp, err := c.get(ctx, s, name, s.Health)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if s.Stopped {
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("X-Keelstead-Revision") != "" {
			return errors.New("expected disabled route")
		}
		return nil
	}
	if resp.StatusCode != 200 || resp.Header.Get("X-Keelstead-Revision") != strconv.FormatInt(s.Revision, 10) {
		return errors.New("unexpected HTTPS response or deployment revision")
	}
	if s.Isolated() && !slices.Contains(resp.Header.Values("Content-Security-Policy"), stageCSP) {
		return errors.New("missing staging browser policy")
	}
	if s.Type == "static" {
		hash := sha256.New()
		if _, err = io.Copy(hash, io.LimitReader(resp.Body, (1<<30)+1)); err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != s.Active.IndexHash {
			return errors.New("served index does not match release")
		}
	}
	return nil
}

// Check validates the persisted configuration and the target Caddy reads
// on each request. Call Verify separately to check the live HTTPS response.
func (c Caddy) Check(ctx context.Context, expected Config, s site.Site) error {
	b, err := checked(c.path)
	if err != nil {
		return err
	}
	m, e := readManagement(c.policy)
	if e != nil {
		return e
	}
	expected = m.render(expected)
	if !expected.matches(b) {
		return errors.New("Caddyfile mismatch")
	}
	if !s.Direct() || expected.previous == nil || !expected.previous.matches(b) {
		if pin, ok := expected.pins[s.Domain]; ok {
			if err := c.checkPin(pin, false); err != nil {
				return err
			}
		}
		if r, ok := expected.roots[s.Domain]; ok {
			if err := c.checkRoot(r, false); err != nil {
				return err
			}
		}
		if m, ok := expected.choices[s.Domain]; ok {
			if err := c.checkChoices(m, false); err != nil {
				return err
			}
		}
		domain, err := site.Domain(s.Domain)
		if err != nil || domain != s.Domain {
			return errors.New("invalid route domain")
		}
		root := filepath.Join(filepath.Dir(c.path), "keelstead")
		dir := filepath.Join(root, domain)
		for _, p := range []string{root, dir} {
			if err := c.targetDir(p, true); err != nil {
				return err
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if want := expected.Targets[domain]; want != "" {
			if len(entries) != 1 || entries[0].Name() != want {
				return errors.New("route target mismatch")
			}
			if _, err = checked(filepath.Join(dir, want)); err != nil {
				return err
			}
		} else if len(entries) != 0 {
			return errors.New("unexpected route target")
		}
	}
	return c.validate(ctx, c.path)
}

// Confirm is for recovery only. Reassert the committed configuration even
// when the application is offline or an earlier reload was interrupted.
func (c Caddy) Confirm(ctx context.Context, expected Config, s site.Site) error {
	if err := c.Check(ctx, expected, s); err != nil {
		return err
	}
	return c.reload(ctx)
}
