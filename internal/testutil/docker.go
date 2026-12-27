// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Docker answers the image requests of the Docker API and really asks the
// test registries. Its status codes and texts are those of Docker 29.10.2.
type Docker struct {
	// URL is what a client connects to.
	URL string

	mu    sync.Mutex
	hosts map[string]*Registry
	sent  []Sent
	have  map[string]bool
	// BadLogin answers a refused login with status 500, as Docker does for
	// some registries.
	BadLogin bool
}

// Sent is a login that arrived with a request.
type Sent struct{ Path, Server, Username, Password string }

// NewDocker starts one that knows each registry under a name such as ghcr.io.
func NewDocker(t testing.TB, hosts map[string]*Registry) *Docker {
	t.Helper()
	d := &Docker{hosts: hosts, have: map[string]bool{}}
	s := httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(s.Close)
	d.URL = "tcp://" + s.Listener.Addr().String()
	return d
}

// Sent lists the logins that arrived since the last call.
func (d *Docker) Sent() []Sent {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.sent
	d.sent = nil
	return out
}

// Forget removes every image.
func (d *Docker) Forget() { d.mu.Lock(); defer d.mu.Unlock(); clear(d.have) }

type login struct {
	Username, Password, ServerAddress string
}

func fail(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"message": text})
}

var apiPath = regexp.MustCompile(`^/v[0-9.]+(/.*)$`)

func (d *Docker) serve(w http.ResponseWriter, q *http.Request) {
	match := apiPath.FindStringSubmatch(q.URL.Path)
	if match == nil {
		fail(w, 404, "page not found")
		return
	}
	path := match[1]
	var l login
	if raw := q.Header.Get("X-Registry-Auth"); raw != "" {
		data, err := base64.URLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(data, &l) != nil {
			fail(w, 400, "invalid X-Registry-Auth header")
			return
		}
	}
	if path == "/auth" {
		if err := json.NewDecoder(q.Body).Decode(&l); err != nil {
			fail(w, 400, "invalid login")
			return
		}
	}
	if l != (login{}) {
		d.mu.Lock()
		d.sent = append(d.sent, Sent{path, l.ServerAddress, l.Username, l.Password})
		d.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case path == "/auth":
		r := d.registry(l.ServerAddress)
		if r == nil {
			fail(w, 500, "dial tcp: lookup "+l.ServerAddress+": no such host")
			return
		}
		status, _, text := r.ask(q, "/v2/", l)
		switch {
		case status == 200:
			json.NewEncoder(w).Encode(map[string]string{"Status": "Login Succeeded"})
		case d.BadLogin:
			fail(w, 500, `Get "https://`+l.ServerAddress+`/v2/": denied: `+text)
		default:
			fail(w, status, text)
		}
	case strings.HasPrefix(path, "/distribution/"):
		image := strings.TrimSuffix(strings.TrimPrefix(path, "/distribution/"), "/json")
		status, digest, text := d.manifest(q, image, l)
		if status != 200 {
			fail(w, status, text)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Descriptor": map[string]string{"digest": digest}, "Platforms": []any{map[string]string{"os": "linux", "architecture": runtime.GOARCH}}})
	case path == "/images/create":
		image := q.URL.Query().Get("fromImage") + "@" + q.URL.Query().Get("tag")
		status, _, text := d.manifest(q, image, l)
		if status != 200 {
			fail(w, status, "error from registry: "+text)
			return
		}
		d.mu.Lock()
		d.have[image] = true
		d.mu.Unlock()
		fmt.Fprintln(w, `{"status":"Download complete"}`)
	case strings.HasPrefix(path, "/images/"):
		image := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		d.mu.Lock()
		have := d.have[image]
		d.mu.Unlock()
		if !have {
			fail(w, 404, "No such image")
			return
		}
		_, digest, _ := strings.Cut(image, "@")
		json.NewEncoder(w).Encode(map[string]any{"Id": digest, "Config": map[string]any{}, "Os": "linux", "Architecture": runtime.GOARCH,
			"RepoDigests": []string{strings.TrimPrefix(strings.TrimPrefix(image, "docker.io/"), "library/")}, "Descriptor": map[string]string{"digest": digest}})
	default:
		fail(w, 404, "page not found")
	}
}

// Docker Hub has another name for the login than for its images.
func (d *Docker) registry(server string) *Registry {
	if server == "https://index.docker.io/v1/" {
		server = "docker.io"
	}
	return d.hosts[server]
}

func (d *Docker) manifest(q *http.Request, image string, l login) (int, string, string) {
	host, rest, _ := strings.Cut(image, "/")
	r := d.hosts[host]
	if r == nil {
		return 500, "", "dial tcp: lookup " + host + ": no such host"
	}
	if d.registry(l.ServerAddress) != r {
		l = login{} // Docker sends a login only to the server it names.
	}
	path, id, digest := strings.Cut(rest, "@")
	if !digest {
		at := strings.LastIndex(rest, ":")
		path, id = rest[:at], rest[at+1:]
	}
	return r.ask(q, "/v2/"+path+"/manifests/"+id, l)
}

var challenge = regexp.MustCompile(`^Bearer realm="([^"]+)",service="([^"]*)"(?:,scope="([^"]*)")?$`)

// ask does what Docker does: the request, the login it is asked for, and the
// request again.
func (r *Registry) ask(q *http.Request, path string, l login) (int, string, string) {
	send := func(address string, header func(http.Header)) (*http.Response, string) {
		next, _ := http.NewRequestWithContext(q.Context(), "GET", address, nil)
		header(next.Header)
		response, err := http.DefaultClient.Do(next)
		if err != nil {
			return nil, ""
		}
		defer response.Body.Close()
		text, _ := io.ReadAll(response.Body)
		return response, string(text)
	}
	basic := func(h http.Header) {
		if l.Password != "" {
			h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(l.Username+":"+l.Password)))
		}
	}
	response, text := send("http://"+r.Host+path, func(http.Header) {})
	if response != nil && response.StatusCode == 401 {
		if parts := challenge.FindStringSubmatch(response.Header.Get("WWW-Authenticate")); parts != nil {
			var issued struct{ Token string }
			response, text = send(parts[1]+"?"+url.Values{"service": {parts[2]}, "scope": {parts[3]}}.Encode(), basic)
			if response != nil && response.StatusCode == 200 && json.Unmarshal([]byte(text), &issued) == nil {
				response, text = send("http://"+r.Host+path, func(h http.Header) { h.Set("Authorization", "Bearer "+issued.Token) })
			}
		} else {
			response, text = send("http://"+r.Host+path, basic)
		}
	}
	if response == nil {
		return 500, "", "the registry closed the connection"
	}
	return response.StatusCode, response.Header.Get("Docker-Content-Digest"), text
}
