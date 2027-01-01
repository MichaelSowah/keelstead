// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package standin

import (
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

var quiet = log.New(io.Discard, "", 0)

// Collection is a WebDAV folder at /backups. Change its fields only under Lock.
type Collection struct {
	sync.Mutex
	*httptest.Server
	User, Password string
	// Token, if set, is accepted in place of both, as offsite.json has it.
	Token string
	Files map[string][]byte
	// Status answers every request of a method with this.
	Status   map[string]int
	Spoil    bool
	Redirect string
	Seen     []string
}

func NewCollection(t testing.TB) *Collection {
	c := &Collection{User: "robot", Password: "dav-SECRET", Files: map[string][]byte{}, Status: map[string]int{}}
	c.Server = httptest.NewUnstartedServer(http.HandlerFunc(c.serve))
	c.Server.Config.ErrorLog = quiet
	c.Server.StartTLS()
	t.Cleanup(c.Server.Close)
	return c
}

func (c *Collection) Address() string { return c.URL + "/backups" }

func (c *Collection) Keys() []string {
	c.Lock()
	defer c.Unlock()
	return slices.Sorted(maps.Keys(c.Files))
}

func (c *Collection) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	c.Lock()
	defer c.Unlock()
	if err != nil {
		return
	}
	c.Seen = append(c.Seen, r.Method+" "+r.URL.Path)
	user, password, _ := r.BasicAuth()
	allowed := c.Token != "" && r.Header.Get("Authorization") == "Bearer "+c.Token || user == c.User && password == c.Password
	name, ours := strings.CutPrefix(r.URL.Path, "/backups/")
	file, found := c.Files[name]
	switch {
	case c.Redirect != "":
		http.Redirect(w, r, c.Redirect, http.StatusTemporaryRedirect)
	case !allowed:
		http.Error(w, "secret detail", 401)
	case c.Status[r.Method] != 0:
		http.Error(w, "secret detail", c.Status[r.Method])
	case !ours && r.Method == "PUT":
		w.WriteHeader(409)
	case r.Method == "PUT" && found && r.Header.Get("If-None-Match") == "*":
		w.WriteHeader(412)
	case r.Method == "PUT":
		c.Files[name] = body
		w.WriteHeader(201)
	case !found:
		w.WriteHeader(404)
	case r.Method == "GET":
		if file = slices.Clone(file); c.Spoil {
			file[0]++
		}
		_, _ = w.Write(file)
	case r.Method == "DELETE":
		delete(c.Files, name)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}
