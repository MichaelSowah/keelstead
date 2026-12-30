// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// Real Caddy opens a copy only for a browser that the API accepts, for this
// one site, and adds the policy of copies there too.
func TestCaddyCopy(t *testing.T) {
	l := newCaddyLab(t)
	l.policy = filepath.Join(t.TempDir(), "api.state")
	require(t, os.WriteFile(l.policy, []byte(apiID), 0600))
	base, err := Render(nil)
	require(t, err)
	require(t, os.WriteFile(l.path, Management{ID: apiID}.render(base).File, 0644))
	require(t, os.MkdirAll(filepath.Dir(management.HTTP), 0755))
	require(t, os.RemoveAll(management.HTTP))
	socket, err := net.Listen("unix", management.HTTP)
	require(t, err)
	api := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/check" || r.Header.Get("X-Keelstead-Site") != copyID || !strings.Contains(r.Header.Get("Cookie"), management.PreviewCookie+"=good") {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "closed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go api.Serve(socket)
	t.Cleanup(func() { api.Close() })
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "img-src *")
		fmt.Fprint(w, r.Host, " cookie:", r.Header.Get("Cookie"), " env:", r.Header.Get("X-Keelstead-Environment"))
	}))
	t.Cleanup(app.Close)
	ask := func(cookie string) (*http.Response, string) {
		t.Helper()
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", managementAddress)
			}}}
		req, err := http.NewRequest("GET", "https://"+copyName+":9443/page", nil)
		require(t, err)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		var resp *http.Response
		l.until(func() error { resp, err = client.Do(req); return err })
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require(t, err)
		return resp, string(body)
	}
	container := stagingRoute("stage.test", uint16(app.Listener.Addr().(*net.TCPAddr).Port))
	files := filesSite(2, "b", "")
	files.ID, files.Domain, files.Mode, files.EnvironmentName, files.Recovery = copyID, "stage.test", "local", "production", true
	public := filepath.Join(static.Root, files.ID, files.Active.Digest, "public")
	require(t, os.MkdirAll(public, 0755))
	require(t, os.WriteFile(filepath.Join(public, "page"), []byte("a static copy"), 0644))
	var from []site.Site
	for name, s := range map[string]site.Site{"container": container, "static": files} {
		l.install(from, []site.Site{s})
		from = []site.Site{s}
		for _, cookie := range []string{"", management.PreviewCookie + "=bad"} {
			if resp, body := ask(cookie); resp.StatusCode != 401 || body != "closed" {
				t.Fatal(name, "opens for everyone", resp.StatusCode, body)
			}
		}
		resp, body := ask("a=b; " + management.PreviewCookie + "=good")
		want := "a static copy"
		if name == "container" {
			want = copyName + ":9443 cookie:a=b env:staging"
		}
		if resp.StatusCode != 200 || strings.ReplaceAll(body, "a=b;", "a=b") != want || !strings.Contains(strings.Join(resp.Header.Values("Content-Security-Policy"), " "), stageCSP) ||
			resp.Header.Get("X-Keelstead-Access") != "private" || resp.Header.Get("X-Robots-Tag") != "noindex" {
			t.Fatal(name, resp.StatusCode, body, resp.Header)
		}
	}
}
