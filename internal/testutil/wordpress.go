// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// WordPress answers for api.wordpress.org and downloads.wordpress.org without a
// network.
type WordPress struct {
	mu       sync.Mutex
	files    map[string][]byte
	asked    []string
	releases []string
	// Broken answers a path with this instead, until it is removed.
	Broken map[string]func(*http.Request) (*http.Response, error)
}

func NewWordPress() *WordPress {
	return &WordPress{files: map[string][]byte{}, Broken: map[string]func(*http.Request) (*http.Response, error){}}
}

// Asked lists every request, with its host.
func (w *WordPress) Asked() []string { w.mu.Lock(); defer w.mu.Unlock(); return slices.Clone(w.asked) }

func (w *WordPress) put(where string, content any) {
	body, ok := content.([]byte)
	if !ok {
		body, _ = json.Marshal(content)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files[where] = body
}

// PutZip replaces the bytes of a package, without its checksums.
func (w *WordPress) PutZip(path string, body []byte) { w.put("downloads.wordpress.org"+path, body) }

// Core gives out a version of WordPress with these files. The first one is the
// newest.
func (w *WordPress) Core(version string, files map[string]string) {
	w.releases = append(w.releases, version)
	offers := []map[string]any{}
	for _, v := range w.releases {
		offers = append(offers, map[string]any{"response": "upgrade", "version": v, "locale": "en_US", "php_version": "7.4"})
	}
	sums := map[string]string{}
	for name, text := range files {
		sums[name] = sumMD5(text)
	}
	w.put("api.wordpress.org/core/version-check/1.7/", map[string]any{"offers": offers, "translations": []any{}})
	w.put("api.wordpress.org/core/checksums/1.0/?locale=en_US&version="+version, map[string]any{"checksums": sums})
	w.PutZip("/release/wordpress-"+version+".zip", PackageZip("wordpress", files))
}

// Language adds a translation of a version.
func (w *WordPress) Language(version, code, name string, files map[string]string) {
	w.put("api.wordpress.org/translations/core/1.0/?version="+version, map[string]any{"translations": []any{
		map[string]string{"language": code, "version": version, "native_name": name}, map[string]string{"language": "../x", "version": version, "native_name": "Wrong"}}})
	w.PutZip("/translation/core/"+version+"/"+code+".zip", PackageZip("", files))
}

// Plugin gives out a plugin with checksums, as wordpress.org does.
func (w *WordPress) Plugin(slug, version string, files map[string]string, more map[string]any) {
	w.listing("plugin", slug, version, more)
	sums := map[string]any{}
	for name, text := range files {
		sums[name] = map[string]any{"md5": []string{strings.Repeat("0", 32), sumMD5(text)}, "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}
	}
	w.put("downloads.wordpress.org/plugin-checksums/"+slug+"/"+version+".json", map[string]any{"plugin": slug, "version": version, "files": sums})
	w.PutZip("/plugin/"+slug+"."+version+".zip", PackageZip(slug, files))
}

// Theme gives out a theme, which has no checksums.
func (w *WordPress) Theme(slug, version string, files map[string]string, more map[string]any) {
	w.listing("theme", slug, version, more)
	w.PutZip("/theme/"+slug+"."+version+".zip", PackageZip(slug, files))
}

func (w *WordPress) listing(kind, slug, version string, more map[string]any) {
	answer := map[string]any{"name": slug, "slug": slug, "version": version, "requires": false, "requires_php": "7.4", "tested": "7.2"}
	maps.Copy(answer, more)
	w.put("api.wordpress.org/"+kind+"s/info/1.2/?"+slug, answer)
}

// Found answers a search with these, which need a listing.
func (w *WordPress) Found(kind, words string, slugs ...string) {
	list := []json.RawMessage{}
	w.mu.Lock()
	for _, slug := range slugs {
		list = append(list, w.files["api.wordpress.org/"+kind+"s/info/1.2/?"+slug])
	}
	w.mu.Unlock()
	w.put("api.wordpress.org/"+kind+"s/info/1.2/?search="+words, map[string]any{"info": map[string]int{"results": len(list)}, kind + "s": list})
}

func sumMD5(text string) string { sum := md5.Sum([]byte(text)); return hex.EncodeToString(sum[:]) }

// PackageZip has every file below one folder, or at the top.
func PackageZip(top string, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if top != "" {
			name = top + "/" + name
		}
		f, err := z.Create(name)
		if err == nil {
			_, err = io.WriteString(f, files[strings.TrimPrefix(name, top+"/")])
		}
		if err != nil {
			panic(err)
		}
	}
	if err := z.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func (w *WordPress) RoundTrip(r *http.Request) (*http.Response, error) {
	where := r.URL.Host + r.URL.Path
	q := r.URL.Query()
	if slug := q.Get("request[slug]"); slug != "" {
		where += "?" + slug
	} else if words := q.Get("request[search]"); words != "" {
		where += "?search=" + words
	} else if r.URL.RawQuery != "" {
		where += "?" + r.URL.RawQuery
	}
	w.mu.Lock()
	w.asked = append(w.asked, r.URL.Scheme+"://"+where)
	body, ok := w.files[where]
	broken := w.Broken[r.URL.Path]
	w.mu.Unlock()
	if broken != nil {
		return broken(r)
	}
	code := http.StatusOK
	if !ok {
		code, body = http.StatusNotFound, []byte(`{"error":"Not found."}`)
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
}
