// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/site"
)

// authority is a second Caddy that gives out certificates as Let's Encrypt does.
// It checks a name through ports 80 and 443 of this container.
type authority struct {
	*caddyLab
	dir string
	cmd *exec.Cmd
}

func (a *authority) start() {
	a.Helper()
	a.cmd = exec.Command("caddy", "run", "--config", a.dir+"/Caddyfile")
	require(a.T, a.cmd.Start())
	a.until(func() error {
		conn, err := net.Dial("tcp", "127.0.0.1:9444")
		if err == nil {
			conn.Close()
		}
		return err
	})
}

func (a *authority) stop() { a.cmd.Process.Kill(); a.cmd.Wait() }

func newAuthority(l *caddyLab, names ...string) *authority {
	a := &authority{l, l.TempDir(), nil}
	require(l.T, os.WriteFile(a.dir+"/Caddyfile", fmt.Appendf(nil, `{
    admin localhost:2020
    skip_install_trust
    auto_https disable_redirects
    storage file_system %s
}
https://localhost:9444 {
    tls internal
    acme_server
}
`, a.dir), 0600))
	hosts, err := os.OpenFile("/etc/hosts", os.O_APPEND|os.O_WRONLY, 0)
	require(l.T, err)
	fmt.Fprintf(hosts, "127.0.0.1 %s\n", strings.Join(names, " "))
	require(l.T, hosts.Close())
	a.start()
	l.Cleanup(a.stop)
	ca := a.dir + "/pki/authorities/local/root.crt"
	// The server's public roots, for this process.
	l.Setenv("SSL_CERT_FILE", ca)
	// Caddy runs what Keelstead wrote, with this authority in place of the
	// public one.
	l.reload = func(ctx context.Context) error {
		data, err := os.ReadFile(l.path)
		if err != nil {
			return err
		}
		data = bytes.Replace(data, []byte("    skip_install_trust\n"), fmt.Appendf(nil, "    skip_install_trust\n    acme_ca https://localhost:9444/acme/local/directory\n    acme_ca_root %s\n", ca), 1)
		copied := filepath.Join(a.dir, "running")
		if err = os.WriteFile(copied, data, 0600); err != nil {
			return err
		}
		l.loads++
		output, err := exec.CommandContext(ctx, "caddy", "reload", "--config", copied, "--adapter", "caddyfile").CombinedOutput()
		if err != nil {
			l.Log(string(output))
		}
		return err
	}
	return a
}

// visitors open one connection after another under each name and note which
// certificate they get.
type visitors struct {
	sync.Mutex
	seen    map[string]int
	failed  map[string]int
	last    map[string]time.Time
	longest time.Duration
	end     func()
}

func visit(t *testing.T, l *caddyLab, names []string, issuer func(string) string) *visitors {
	v := &visitors{seen: map[string]int{}, failed: map[string]int{}, last: map[string]time.Time{}}
	ctx, cancel := context.WithCancel(t.Context())
	var wait sync.WaitGroup
	for _, name := range names {
		v.last[name] = time.Now()
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{ServerName: name, InsecureSkipVerify: true}}}
		wait.Go(func() {
			for ctx.Err() == nil {
				resp, err := client.Get("https://127.0.0.1/up")
				v.Lock()
				if err == nil && resp.StatusCode != 200 && resp.StatusCode != 421 {
					err = fmt.Errorf("status %d", resp.StatusCode)
				}
				if err != nil {
					text := err.Error()
					v.failed[text[strings.LastIndex(text, ": ")+2:]]++
				} else {
					v.longest = max(v.longest, time.Since(v.last[name]))
					v.last[name] = time.Now()
					v.seen[issuer(fingerprint(resp.TLS.PeerCertificates[0]))]++
				}
				v.Unlock()
				if resp != nil {
					resp.Body.Close()
				}
				time.Sleep(2 * time.Millisecond)
			}
		})
	}
	v.end = func() {
		cancel()
		wait.Wait()
		v.Lock()
		defer v.Unlock()
		for _, at := range v.last {
			v.longest = max(v.longest, time.Since(at))
		}
	}
	return v
}

// The return to automatic HTTPS of a public site, with visitors all the time.
// The certificate arrives while they still get the imported one.
func TestCaddyReturnsToAutomatic(t *testing.T) {
	// Go reads the public roots once for each program, so this needs its own.
	if os.Getenv("KEELSTEAD_TEST_CADDY") == "1" && os.Getenv("KEELSTEAD_TEST_CADDY_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.run", "^TestCaddyReturnsToAutomatic$")
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_CADDY_CHILD=1")
		output, err := cmd.CombinedOutput()
		t.Log(string(output))
		require(t, err)
		return
	}
	l := newCaddyLab(t)
	l.group = func() (int, error) { return 4242, nil }
	names := []string{"shop.example.org", "www.shop.example.org"}
	acme := newAuthority(l, append(names, "near.shop.example.org")...)
	ctx := t.Context()

	shop, near := route(names[0], echoServer(t, "one")), route("near.shop.example.org", echoServer(t, "near"))
	shop.Mode, near.Mode, shop.ID, near.ID = "public", "public", importedID, privateID
	shop.Route = &site.Route{Code: 301, Names: []site.Name{{Name: names[1], Serves: true}}}
	leaf := certtest.Leaf(t, nil, names[0], "*."+names[0])
	pair, err := certificate.Read(certificate.Input{Key: leaf.Key(t), Certificate: leaf.PEM()}, time.Now(), nil)
	require(t, err)
	imported := shop
	id := uuid.NewString()
	require(t, l.WriteCertificate(id, pair))
	imported.Route = &site.Route{Code: 301, Names: shop.Route.Names, Certificates: []site.Certificate{{ID: id, Fingerprint: pair.Fingerprint, Covers: pair.Covers, Names: names}}}

	render := func(s site.Site, returning ...string) Config {
		t.Helper()
		cfg, err := render([]site.Site{s, near}, "/etc/caddy/keelstead", returning...)
		require(t, err)
		return cfg
	}
	plain, between, after := render(imported), render(imported, names...), render(shop)
	l.install(nil, []site.Site{near})
	alone, err := Render([]site.Site{near})
	require(t, err)
	require(t, l.Install(ctx, alone, plain, false))
	l.until(func() error {
		if !l.StoredCertificate(near, near.Domain) {
			return fmt.Errorf("the authority does not work")
		}
		return nil
	})
	kept := l.NameCertificate(ctx, near, near.Domain)
	if kept.Status != "issued" || l.StoredCertificate(shop, names[0]) || l.StoredCertificate(shop, names[1]) {
		t.Fatal("wrong start", kept)
	}
	who := func(print string) string {
		if print == pair.Fingerprint {
			return "imported"
		}
		return "automatic"
	}
	phase := func(name string, run func()) *visitors {
		v := visit(t, l, names, who)
		time.Sleep(300 * time.Millisecond)
		run()
		v.end()
		t.Logf("%s: seen %v, failed %v, longest wait %v", name, v.seen, v.failed, v.longest.Round(time.Millisecond))
		if v.longest > 500*time.Millisecond {
			t.Errorf("%s: visitors waited", name)
		}
		return v
	}

	// The authority does not answer. Visitors notice nothing, and the plain
	// imported state returns.
	acme.stop()
	v := phase("no authority", func() {
		require(t, l.Install(ctx, plain, between, false))
		time.Sleep(3 * time.Second)
		if l.StoredCertificate(shop, names[0]) || l.StoredCertificate(shop, names[1]) {
			t.Error("a certificate from nowhere")
		}
		require(t, l.Restore(ctx, between, plain, imported))
	})
	if v.seen["automatic"] > 0 || v.seen["imported"] == 0 {
		t.Error(v.seen)
	}

	acme.start()
	v = phase("fetch", func() {
		began := time.Now()
		require(t, l.Install(ctx, plain, between, false))
		for _, name := range names {
			l.until(func() error {
				if !l.StoredCertificate(shop, name) {
					return fmt.Errorf("nothing stored for %s", name)
				}
				return nil
			})
			if got := l.NameCertificate(ctx, imported, name); got.Status != "issued" {
				t.Errorf("visitors lost the imported certificate of %s: %+v", name, got)
			}
		}
		t.Log("arrived after", time.Since(began).Round(time.Millisecond))
	})
	if v.seen["automatic"] > 0 {
		t.Error(v.seen)
	}
	v = phase("switch", func() {
		require(t, l.Install(ctx, between, after, false))
		for _, name := range names {
			l.until(func() error {
				if got := l.NameCertificate(ctx, shop, name); got.Status != "issued" || got.Fingerprint == pair.Fingerprint {
					return fmt.Errorf("%s: %+v", name, got)
				}
				return nil
			})
		}
		require(t, l.SweepCertificates(nil))
		time.Sleep(300 * time.Millisecond)
	})
	if v.seen["automatic"] == 0 || v.seen["imported"] == 0 {
		t.Error(v.seen)
	}
	require(t, l.Verify(ctx, shop))
	if now := l.NameCertificate(ctx, near, near.Domain); now.Fingerprint != kept.Fingerprint {
		t.Error("the site next door got another certificate", now)
	}

	// Now they are stored, and one reload is enough.
	require(t, l.WriteCertificate(id, pair))
	require(t, l.Install(ctx, after, plain, false))
	phase("already stored", func() {
		if !l.StoredCertificate(shop, names[0]) || !l.StoredCertificate(shop, names[1]) {
			t.Error("lost the stored certificates")
		}
		require(t, l.Install(ctx, plain, after, false))
		time.Sleep(500 * time.Millisecond)
	})
	for _, name := range names {
		if got := l.NameCertificate(ctx, shop, name); got.Status != "issued" || got.Fingerprint == pair.Fingerprint {
			t.Errorf("%s: %+v", name, got)
		}
	}
	require(t, l.Verify(ctx, shop))
}
