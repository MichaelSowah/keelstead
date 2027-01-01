// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Registry is a private image registry with one account. Like the public ones
// it has a token service and a blob storage on other addresses, and it sends
// the client there. It remembers who received the password.
type Registry struct {
	// Host is what stands before the first slash of an image.
	Host               string
	Username, Password string
	// Config are further values that the next images say about themselves.
	Config                   map[string]any
	registry, token, storage *httptest.Server

	mu   sync.Mutex
	mode Mode
	got  map[string]bool
	asks int
	data map[string][]byte
	kind map[string]string
}

// Mode is how the registry behaves. The zero value works.
type Mode struct {
	// Basic asks for the password itself instead of a token.
	Basic bool
	// Denied answers a wrong login with this status. Zero means 401. GitHub's
	// registry uses 403.
	Denied int
	// NoAccess accepts the login, and refuses every image.
	NoAccess bool
	// Public needs no login at all.
	Public bool
	// Elsewhere sends every image request to this address.
	Elsewhere string
	// Delay holds back every answer. Noise fills refusals with this much text.
	Delay time.Duration
	Noise int
}

// NewRegistry starts one that knows a single account.
func NewRegistry(t testing.TB, username, password string) *Registry {
	t.Helper()
	r := &Registry{Username: username, Password: password, got: map[string]bool{}, data: map[string][]byte{}, kind: map[string]string{}}
	start := func(name string, serve http.HandlerFunc) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			r.note(name, q)
			if d := r.Mode().Delay; d > 0 {
				select {
				case <-time.After(d):
				case <-q.Context().Done():
				}
			}
			serve(w, q)
		}))
		t.Cleanup(s.Close)
		return s
	}
	r.storage = start("storage", r.serveBlob)
	r.token = start("token", r.serveToken)
	r.registry = start("registry", r.serve)
	r.Host = r.registry.Listener.Addr().String()
	return r
}

// Set changes how it behaves from now on.
func (r *Registry) Set(m Mode) { r.mu.Lock(); defer r.mu.Unlock(); r.mode = m }

// Mode is how it behaves now.
func (r *Registry) Mode() Mode { r.mu.Lock(); defer r.mu.Unlock(); return r.mode }

// Account changes the only account, as an operator does with a new token.
func (r *Registry) Account(username, password string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Username, r.Password = username, password
}

// Got names the addresses that received a password, in order. Asks counts all
// requests.
func (r *Registry) Got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var names []string
	for name := range r.got {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
func (r *Registry) Asks() int { r.mu.Lock(); defer r.mu.Unlock(); return r.asks }

func (r *Registry) note(name string, q *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asks++
	body := ""
	if q.Method == "POST" {
		_ = q.ParseForm()
		body = q.PostForm.Encode()
	}
	_, password, basic := q.BasicAuth()
	if basic && password != "" || strings.Contains(body, "password") {
		r.got[name] = true
	}
}

func (r *Registry) known(q *http.Request) bool {
	name, password, basic := q.BasicAuth()
	if !basic {
		name, password = q.PostForm.Get("username"), q.PostForm.Get("password")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return name == r.Username && password == r.Password
}

func (r *Registry) refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	text := "refused by the test registry " + strings.Repeat("x", r.Mode().Noise)
	json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]string{"code": code, "message": text}}})
}

const issued = "issued-by-the-token-service"

func (r *Registry) serveToken(w http.ResponseWriter, q *http.Request) {
	m := r.Mode()
	// Docker sends the login in the address line's header or in a form.
	_, _, login := q.BasicAuth()
	login = login || q.PostForm.Get("password") != ""
	if login && !r.known(q) {
		if m.Denied != 0 {
			r.refuse(w, m.Denied, "DENIED")
			return
		}
		r.refuse(w, 401, "UNAUTHORIZED")
		return
	}
	token := "anonymous"
	if login {
		token = issued
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"token": token, "access_token": token, "expires_in": 300})
}

func (r *Registry) serve(w http.ResponseWriter, q *http.Request) {
	m := r.Mode()
	w.Header().Set("Docker-Distribution-Api-Version", "registry/2.0")
	image := q.URL.Path != "/v2/"
	allowed := m.Public && image || q.Header.Get("Authorization") == "Bearer "+issued || m.Basic && r.known(q)
	switch {
	case !allowed && m.Basic:
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
	case !allowed && (q.Header.Get("Authorization") == "" || !image):
		scope := ""
		if parts := strings.Split(strings.TrimPrefix(q.URL.Path, "/v2/"), "/"); len(parts) > 2 {
			scope = `,scope="repository:` + strings.Join(parts[:len(parts)-2], "/") + `:pull"`
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+r.token.URL+`/token",service="test"`+scope)
	}
	if !allowed {
		r.refuse(w, 401, "UNAUTHORIZED")
		return
	}
	if !image {
		w.WriteHeader(200)
		return
	}
	if m.NoAccess {
		r.refuse(w, 403, "DENIED")
		return
	}
	if m.Elsewhere != "" {
		http.Redirect(w, q, m.Elsewhere+q.URL.Path, http.StatusTemporaryRedirect)
		return
	}
	if at := strings.LastIndex(q.URL.Path, "/blobs/"); at > 0 {
		http.Redirect(w, q, r.storage.URL+q.URL.Path[at:], http.StatusTemporaryRedirect)
		return
	}
	r.mu.Lock()
	data, kind := r.data[q.URL.Path], r.kind[q.URL.Path]
	r.mu.Unlock()
	if data == nil {
		r.refuse(w, 404, "MANIFEST_UNKNOWN")
		return
	}
	send(w, q, kind, data)
}

func (r *Registry) serveBlob(w http.ResponseWriter, q *http.Request) {
	r.mu.Lock()
	data := r.data[q.URL.Path]
	r.mu.Unlock()
	if data == nil {
		http.NotFound(w, q)
		return
	}
	send(w, q, "application/octet-stream", data)
}

func send(w http.ResponseWriter, q *http.Request, kind string, data []byte) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.Header().Set("Docker-Content-Digest", digest(data))
	if q.Method != "HEAD" {
		w.Write(data)
	}
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Push stores an image for this processor and returns its digest. The program,
// if there is one, is a static file that the container starts.
func (r *Registry) Push(t testing.TB, repository, tag string, program []byte) string {
	t.Helper()
	var plain, packed bytes.Buffer
	w := tar.NewWriter(&plain)
	content := []byte(repository + ":" + tag)
	for name, data := range map[string][]byte{"version": content, "app": program} {
		if data == nil {
			continue
		}
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0555, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	z := gzip.NewWriter(&packed)
	if w.Close() != nil {
		t.Fatal("cannot write the layer")
	}
	if _, err := z.Write(plain.Bytes()); err != nil || z.Close() != nil {
		t.Fatal("cannot pack the layer")
	}
	about := map[string]any{"Entrypoint": []string{"/app"}, "User": "65532:65532"}
	maps.Copy(about, r.Config)
	config, _ := json.Marshal(map[string]any{"architecture": runtime.GOARCH, "os": "linux",
		"config": about,
		"rootfs": map[string]any{"type": "layers", "diff_ids": []string{digest(plain.Bytes())}}})
	const kind = "application/vnd.docker.distribution.manifest.v2+json"
	part := func(kind string, data []byte) map[string]any {
		return map[string]any{"mediaType": kind, "size": len(data), "digest": digest(data)}
	}
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "mediaType": kind,
		"config": part("application/vnd.docker.container.image.v1+json", config),
		"layers": []any{part("application/vnd.docker.image.rootfs.diff.tar.gzip", packed.Bytes())}})
	id := digest(manifest)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, blob := range [][]byte{config, packed.Bytes()} {
		r.data["/blobs/"+digest(blob)] = blob
	}
	for _, name := range []string{tag, id} {
		path := "/v2/" + repository + "/manifests/" + name
		r.data[path], r.kind[path] = manifest, kind
	}
	return id
}

// Encoded are the forms in which a secret could be written down by mistake.
func Encoded(username, secret string) []string {
	return []string{secret, base64.StdEncoding.EncodeToString([]byte(secret))[:len(secret)], base64.StdEncoding.EncodeToString([]byte(username + ":" + secret))}
}
