// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

func navigation(path string) bool {
	switch path {
	case "/", "/login", "/environments", "/server", "/server/activity":
		return true
	}
	for _, prefix := range []string{"/environments/", "/jobs/"} {
		if tail, ok := strings.CutPrefix(path, prefix); ok {
			id, err := uuid.Parse(tail)
			return err == nil && id != uuid.Nil && id.String() == tail
		}
	}
	return false
}

type asset struct {
	data  []byte
	media string
}

type dashboard struct {
	files   map[string]asset
	version string
}

func (d dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.EscapedPath() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	path := r.URL.Path
	shell := navigation(path)
	if shell {
		if d.files == nil {
			http.Error(w, "Dashboard not built", http.StatusServiceUnavailable)
			return
		}
		path = "/index.html"
	} else if !strings.HasPrefix(path, "/assets/") {
		http.NotFound(w, r)
		return
	}
	f, ok := d.files[path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !shell {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Type", f.media)
	w.Header().Set("Content-Length", strconv.Itoa(len(f.data)))
	if r.Method == http.MethodGet {
		w.Write(f.data)
	}
}

func apiVersion(version string, d dashboard) string {
	return fmt.Sprintf("keelstead-api %s %s", version, d.version)
}
