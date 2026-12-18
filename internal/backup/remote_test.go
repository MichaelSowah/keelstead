// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestRemote(t *testing.T) {
	id := uuid.NewString()
	archive, marker := "/sets/"+id+".tar.age", "/sets/"+id+".json"
	payload := bytes.Repeat([]byte("ciphertext"), 10000)
	receipt := []byte("receipt")
	sum := fmt.Sprintf("%x", sha256.Sum256(payload))
	var mu sync.Mutex
	objects := map[string][]byte{}
	var puts []string
	var fail, corrupt, redirect string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		name := r.URL.Path
		if name != archive && name != marker || r.Header.Get("Authorization") != "Bearer synthetic-test" {
			t.Error("unexpected request")
			w.WriteHeader(403)
			return
		}
		if name == redirect {
			http.Redirect(w, r, "/other", 307)
			return
		}
		if r.Method == "PUT" {
			if r.Header.Get("If-None-Match") != "*" || objects[name] != nil {
				t.Error("unsafe overwrite")
			}
			if name == fail {
				http.Error(w, "synthetic-test", 503)
				return
			}
			b, err := io.ReadAll(r.Body)
			if err != nil || int64(len(b)) != r.ContentLength {
				t.Error("incomplete request")
			}
			objects[name] = b
			puts = append(puts, name)
			w.WriteHeader(201)
			return
		}
		data, ok := objects[name]
		if !ok {
			w.WriteHeader(404)
			return
		}
		if name == corrupt {
			data = data[:len(data)-1]
		}
		w.Write(data)
	}))
	defer srv.Close()
	remote, err := NewRemote(fmt.Appendf(nil, `{"url":"%s/sets/", "token":"synthetic-test"}`, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	push := func() error {
		return remote.Push(t.Context(), id, bytes.NewReader(payload), int64(len(payload)), sum, receipt)
	}
	if push() == nil {
		t.Fatal("untrusted certificate")
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	transport := remote.client.Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.RootCAs = pool
	remote.client.Transport = transport
	test := func(broken, offline, jump string, count int, ok bool) {
		t.Helper()
		mu.Lock()
		corrupt, fail, redirect = broken, offline, jump
		mu.Unlock()
		err := push()
		mu.Lock()
		defer mu.Unlock()
		if (err == nil) != ok || len(puts) != count || err != nil && strings.Contains(err.Error(), "synthetic-test") {
			t.Fatalf("puts=%d err=%v", len(puts), err)
		}
	}
	test("", "", archive, 0, false)
	test(archive, "", "", 1, false)
	test("", marker, "", 1, false)
	test("", "", "", 2, true)
	test("", "", "", 2, true)
	test(marker, "", "", 2, false)
	mu.Lock()
	defer mu.Unlock()
	if puts[0] != archive || puts[1] != marker || !bytes.Equal(objects[archive], payload) || !bytes.Equal(objects[marker], receipt) {
		t.Fatal("wrong upload order or bytes")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if remote.Push(ctx, id, bytes.NewReader(payload), int64(len(payload)), sum, receipt) == nil {
		t.Fatal("cancelled upload")
	}
}

func TestRemoteConfig(t *testing.T) {
	for _, url := range []string{"", "http://storage.example", "https://user@storage.example", "https://storage.example/x?a=b", "https://storage.example/#here", "https://storage.example/a/../b", "https://storage.example/%2e%2e"} {
		if _, err := NewRemote(fmt.Appendf(nil, `{"url":%q,"token":"some-token"}`, url)); err == nil {
			t.Fatal(url)
		}
	}
	for _, data := range []string{`{"url":"https://storage.example"}`, `{"url":"https://storage.example","token":"a","unknown":true}`, `{"url":"https://storage.example","token":"a"}{}`} {
		if _, err := NewRemote([]byte(data)); err == nil {
			t.Fatal("invalid config")
		}
	}
}

func TestRemoteBasicAuth(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "operator" || password != "synthetic" {
			t.Error("missing basic auth")
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	remote, err := NewRemote(fmt.Appendf(nil, `{"url":"%s","username":"operator","token":"synthetic"}`, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	remote.client.Transport = server.Client().Transport
	if found, err := remote.check(t.Context(), "example", 1, ""); found || err != nil {
		t.Fatal(found, err)
	}
}
