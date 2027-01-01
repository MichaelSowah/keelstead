// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// panelAPI plays the API behind a real Caddy and says what reached it.
func panelAPI(t *testing.T) *http.Server {
	require(t, os.MkdirAll(filepath.Dir(management.HTTP), 0755))
	_ = os.Remove(management.HTTP)
	ln, err := net.Listen("unix", management.HTTP)
	require(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(management.PanelHeader, "on")
		if r.URL.Path == "/check" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fmt.Fprintf(w, "%s|%s|%s", r.Host, r.URL.Path, strings.Join(r.Header.Values(management.VisitorHeader), ","))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return srv
}

// A real Caddy serves the public address beside the tunnel, a site and a
// private site, with a certificate from a local authority.
func TestCaddyPanel(t *testing.T) {
	if os.Getenv("KEELSTEAD_TEST_CADDY") != "1" {
		t.Skip("requires isolated loopback and Caddy")
	}
	// A process reads the public roots only once, so this one needs its own.
	if os.Getenv("KEELSTEAD_TEST_CADDY_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.run", "^TestCaddyPanel$")
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_CADDY_CHILD=1")
		output, err := cmd.CombinedOutput()
		t.Log(string(output))
		require(t, err)
		return
	}
	l := newCaddyLab(t)
	l.policy = filepath.Join(t.TempDir(), "api.state")
	l.checkPort = PortAvailable
	preview := "site-3f9a1c20." + panelDomain
	newAuthority(l, panelDomain, preview)
	l.applyManagement = l.reload
	api := panelAPI(t)
	shop := route("shop.test", echoServer(t, "one"))
	hidden := privateRoute(privateName, echoServer(t, "two"))
	l.install(nil, []site.Site{shop})
	l.install([]site.Site{shop}, []site.Site{shop, hidden})
	base, err := Render([]site.Site{shop, hidden})
	require(t, err)
	ctx := t.Context()
	require(t, l.Toggle(ctx, base, apiID, true, socketOK))
	loads := l.loads
	require(t, l.OpenPanel(ctx, base, panelDomain))
	l.until(func() error { return l.ProbePanel(ctx, panelDomain) })
	require(t, l.KeepPanel(panelDomain))
	if l.loads != loads+1 {
		t.Error("reloads", l.loads-loads)
	}
	if got := l.PanelCertificate(ctx, panelDomain); got.Status != "issued" && got.Status != "expiring" {
		t.Error(got)
	}
	// Nobody can say from where they come.
	resp, body := l.from("127.0.0.9", "https://"+panelDomain, "/assets/app.js", management.VisitorHeader, "203.0.113.9")
	if resp.StatusCode != 200 || body != panelDomain+"|/assets/app.js|127.0.0.9" {
		t.Error(resp.StatusCode, body)
	}
	for name, want := range map[string]string{"Cache-Control": "no-store", "CDN-Cache-Control": "no-store", "X-Robots-Tag": "noindex, nofollow", "Strict-Transport-Security": "max-age=2592000", "X-Frame-Options": "DENY", "Alt-Svc": `h3=":443"; ma=2592000`} {
		if got := strings.Join(resp.Header.Values(name), "|"); got != want {
			t.Errorf("%s %q", name, got)
		}
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Error("no policy")
	}
	if resp, _ = l.from("127.0.0.1", "http://"+panelDomain, "/x?y=1"); resp.StatusCode != 308 || resp.Header.Get("Location") != "https://"+panelDomain+"/x?y=1" {
		t.Error(resp.StatusCode, resp.Header)
	}
	// Another name in the request gets an empty answer and never reaches the API.
	for _, host := range []string{"other.example.com", "ks-" + apiID + ".localhost:9443", panelDomain + ":9443", "shop.test"} {
		req, err := http.NewRequest("GET", "https://"+panelDomain+"/", nil)
		require(t, err)
		req.Host = host
		client := http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{ServerName: panelDomain, InsecureSkipVerify: true}}}
		resp, err := client.Do(req)
		require(t, err)
		data, err := io.ReadAll(resp.Body)
		require(t, err)
		resp.Body.Close()
		if len(data) > 0 || resp.Header.Get(management.PanelHeader) != "" {
			t.Error(host, resp.StatusCode, string(data))
		}
	}
	// The preview gets a certificate only now, and asks for access first.
	l.until(func() error {
		resp, _ = l.from("127.0.0.9", "https://"+preview, "/")
		if resp.StatusCode != 401 || resp.Header.Get("X-Keelstead-Access") != "private" {
			return fmt.Errorf("%d %v", resp.StatusCode, resp.Header)
		}
		return nil
	})
	if resp, body = l.from("127.0.0.9", "https://"+preview, site.PreviewPath, management.VisitorHeader, "203.0.113.9"); resp.StatusCode != 200 || body != preview+"|"+site.PreviewPath+"|127.0.0.9" {
		t.Error(resp.StatusCode, body)
	}
	require(t, l.Verify(ctx, shop))
	require(t, l.Verify(ctx, hidden))
	// Without the API nothing opens, and the tunnel is not needed to close.
	require(t, api.Close())
	if resp, _ = l.from("127.0.0.1", "https://"+panelDomain, "/"); resp.StatusCode != 503 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Error(resp.StatusCode, resp.Header)
	}
	require(t, l.ClosePanel(ctx, base, apiID))
	if err = l.ProbePanel(ctx, panelDomain); err == nil {
		t.Error("still there")
	}
	require(t, l.Verify(ctx, shop))
	require(t, l.Verify(ctx, hidden))
}
