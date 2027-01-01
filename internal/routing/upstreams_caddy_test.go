// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// upstreamLab stands for services on the internet: their addresses lead to
// servers inside this container, which has no network.
type upstreamLab struct {
	*caddyLab
	key  *ecdsa.PrivateKey
	der  []byte
	real map[string]string
}

func newUpstreamLab(t *testing.T) *upstreamLab {
	l := &upstreamLab{real: map[string]string{}}
	if os.Getenv("KEELSTEAD_TEST_CADDY") == "1" {
		var err error
		l.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require(t, err)
		cert := &x509.Certificate{SerialNumber: big.NewInt(7), DNSNames: []string{"one.example.org"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		l.der, err = x509.CreateCertificate(rand.Reader, cert, cert, &l.key.PublicKey, l.key)
		require(t, err)
		path := filepath.Join(t.TempDir(), "origin.pem")
		require(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: l.der}), 0644))
		t.Setenv("SSL_CERT_FILE", path)
	}
	l.caddyLab = newCaddyLab(t)
	return l
}

func (l *upstreamLab) handler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/socket":
			conn, buf, _ := http.NewResponseController(w).Hijack()
			defer conn.Close()
			fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			io.Copy(conn, buf)
		case "/slow":
			for i := range 20 {
				fmt.Fprintf(w, "%s %d\n", name, i)
				http.NewResponseController(w).Flush()
				time.Sleep(100 * time.Millisecond)
			}
		case "/upload":
			n, err := io.Copy(io.Discard, r.Body)
			fmt.Fprint(w, n, err)
		case "/inside":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
		default:
			sni := ""
			if r.TLS != nil {
				sni = r.TLS.ServerName
			}
			fmt.Fprintf(w, "%s host=%s forwarded=%s sni=%s", name, r.Host, r.Header.Get("X-Forwarded-Host"), sni)
		}
	})
}

// serve starts a service behind a public address.
func (l *upstreamLab) serve(address, name string) {
	srv := httptest.NewUnstartedServer(l.handler(name))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{l.der}, PrivateKey: l.key}}}
	srv.StartTLS()
	l.Cleanup(srv.Close)
	l.real[address] = srv.Listener.Addr().String()
}

func (l *upstreamLab) moves(from, to []site.Site) {
	l.Helper()
	config := func(sites []site.Site) Config {
		cfg, err := Render(sites)
		require(l.T, err)
		for domain, p := range cfg.pins {
			if real := l.real[p.address]; real != "" {
				p.address = real
				cfg.pins[domain] = p
			}
		}
		return cfg
	}
	require(l.T, l.Install(l.Context(), config(from), config(to), false))
}

type traffic struct {
	stop  chan struct{}
	wait  sync.WaitGroup
	sent  atomic.Int64
	lost  atomic.Int64
	first atomic.Value
}

// visitors ask all the time, half of them on new connections, half over
// HTTP/1.1 and half over HTTP/2.
func (l *upstreamLab) visitors(url string) *traffic {
	v := &traffic{stop: make(chan struct{})}
	for i := range 8 {
		tr := &http.Transport{DisableKeepAlives: i%2 == 0, ForceAttemptHTTP2: i >= 4, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
			}}
		client := http.Client{Timeout: 10 * time.Second, Transport: tr}
		v.wait.Go(func() {
			for {
				select {
				case <-v.stop:
					return
				default:
				}
				v.sent.Add(1)
				resp, err := client.Get(url)
				if err == nil {
					var body []byte
					body, err = io.ReadAll(resp.Body)
					resp.Body.Close()
					if err == nil && (resp.StatusCode != 200 || !strings.Contains(string(body), "host=")) {
						err = fmt.Errorf("%d %q", resp.StatusCode, body)
					}
				}
				if err != nil {
					v.lost.Add(1)
					v.first.CompareAndSwap(nil, err.Error())
				}
			}
		})
	}
	return v
}

func (v *traffic) end(t *testing.T, what string, most int64) {
	t.Helper()
	close(v.stop)
	v.wait.Wait()
	t.Logf("%s: %d requests, %d lost, first: %v", what, v.sent.Load(), v.lost.Load(), v.first.Load())
	if v.lost.Load() > most || v.sent.Load() < 200 {
		t.Fatal("lost requests")
	}
}

const upstreamName = "https://one.example.org"

// The destination of a proxy against a real Caddy, while visitors use it.
func TestCaddyUpstreams(t *testing.T) {
	l := newUpstreamLab(t)
	l.serve("11.22.33.44:443", "first")
	l.serve("11.22.33.45:443", "second")
	l.serve("11.22.33.45:8444", "ports")
	old := forwardSite(1, upstreamName, "11.22.33.44:443", "")
	url := "https://files.test:8443"
	l.moves(nil, []site.Site{old})
	says := func(want string) {
		t.Helper()
		l.until(func() error {
			if resp, body := l.ask("GET", url+"/", nil); resp.StatusCode != 200 || body != want {
				return fmt.Errorf("%d %q, expected %q", resp.StatusCode, body, want)
			}
			return nil
		})
	}
	l.until(func() error { return l.Verify(t.Context(), old) })
	says("first host=one.example.org forwarded=files.test:8443 sni=one.example.org")

	now := old
	next := func(url, address, host string) {
		t.Helper()
		s := forwardSite(now.Revision+1, url, address, host)
		s.Forwarded = now.Active.Host != "" || now.Forwarded
		l.moves([]site.Site{now}, []site.Site{s})
		now = s
	}
	// The rules change once. See F-1 for what a reload means to visitors.
	next(upstreamName, "11.22.33.44:443", site.SendsUpstream)
	if l.loads != 2 {
		t.Fatal("reloads:", l.loads)
	}
	says("first host=one.example.org forwarded=files.test:8443 sni=one.example.org")

	// A new address, sixty times, while requests run.
	conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{ServerName: "files.test", InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
	require(t, err)
	defer conn.Close()
	fmt.Fprint(conn, "GET /socket HTTP/1.1\r\nHost: files.test:8443\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	socket := bufio.NewReader(conn)
	resp, err := http.ReadResponse(socket, nil)
	if err != nil || resp.StatusCode != 101 {
		t.Fatal(resp, err)
	}
	slow := make(chan string, 1)
	go func() { _, body := l.ask("GET", url+"/slow", nil); slow <- body }()
	time.Sleep(300 * time.Millisecond)
	load := l.visitors(url + "/")
	started := time.Now()
	for i := range 60 {
		next(upstreamName, []string{"11.22.33.45:443", "11.22.33.44:443"}[i%2], site.SendsUpstream)
		time.Sleep(50 * time.Millisecond)
	}
	t.Log("60 new addresses in", time.Since(started).Round(time.Millisecond))
	load.end(t, "a new version with a new binding", 0)
	if l.loads != 2 {
		t.Fatal("reloads:", l.loads)
	}
	// What began on the earlier address ended there.
	if body := <-slow; strings.Count(body, "first ") != 20 {
		t.Fatalf("%q", body)
	}
	fmt.Fprint(conn, "still here\n")
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if line, err := socket.ReadString('\n'); err != nil || line != "still here\n" {
		t.Fatal(line, err)
	}

	// The other way: the same version, and its binding moves in place.
	next(upstreamName, "11.22.33.44:443", site.SendsUpstream)
	dir := filepath.Join("/etc/caddy/keelstead/.upstreams", proxyID, now.Active.Digest, "https/upstream")
	load = l.visitors(url + "/")
	places := []string{filepath.Join(dir, l.real["11.22.33.44:443"]), filepath.Join(dir, l.real["11.22.33.45:443"])}
	for i := range 60 {
		require(t, os.Rename(places[i%2], places[(i+1)%2]))
		time.Sleep(50 * time.Millisecond)
	}
	load.end(t, "the binding of a version moved in place", 1<<40) // Only measured.

	next("https://one.example.org:8444", "11.22.33.45:8444", site.SendsUpstream)
	says("ports host=one.example.org:8444 forwarded=files.test:8443 sni=one.example.org")
	next("https://one.example.org:8444", "11.22.33.45:8444", site.SendsVisitor)
	says("ports host=files.test:8443 forwarded=files.test:8443 sni=one.example.org")

	// The certificate has to fit the approved name, whatever is sent.
	next("https://two.example.org", "11.22.33.44:443", site.SendsVisitor)
	if resp, body := l.ask("GET", url+"/", nil); resp.StatusCode != 502 || body != "" {
		t.Fatal(resp.StatusCode, body)
	}

	// Plain HTTP on this server.
	plain := httptest.NewServer(l.handler("local"))
	defer plain.Close()
	port := plain.URL[strings.LastIndex(plain.URL, ":")+1:]
	next("http://localhost:"+port, "127.0.0.1:"+port, site.SendsVisitor)
	says("local host=files.test:8443 forwarded=files.test:8443 sni=")
	next("http://localhost:"+port, "127.0.0.1:"+port, site.SendsUpstream)
	says("local host=localhost:" + port + " forwarded=files.test:8443 sni=")

	const size = 200 << 20
	req, err := http.NewRequest("POST", url+"/upload", io.LimitReader(zeros{}, size))
	require(t, err)
	client := http.Client{Timeout: time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:8443")
		}}}
	resp, err = client.Do(req)
	require(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != fmt.Sprint(size, " <nil>") {
		t.Fatalf("upload: %q", body)
	}
	// A redirect goes to the visitor. Caddy never opens it.
	if resp, _ := l.ask("GET", url+"/inside", nil); resp.StatusCode != 302 || resp.Header.Get("Location") != "http://169.254.169.254/latest/meta-data" {
		t.Fatal(resp)
	}
	// Back to the first version: it answers as it did, without a reload.
	next(upstreamName, "11.22.33.44:443", "")
	says("first host=one.example.org forwarded=files.test:8443 sni=one.example.org")
	if l.loads != 2 {
		t.Fatal("reloads:", l.loads)
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }
