// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// GitHub answers for api.github.com and codeload.github.com without a network.
// It is the Transport of a client in a test.
type GitHub struct {
	mu    sync.Mutex
	repos map[string]*Repo
	good  map[string]bool
	asked []string
	// Leaks are requests that sent the token to another host than the API.
	leaks []string
	// Answer replaces an answer, if it is not nil and returns one.
	Answer func(*http.Request) *http.Response
}

// Repo has one branch. A private one is only there for a token.
type Repo struct {
	Private bool
	Branch  string
	Commits []RepoCommit
	Forks   []RepoCommit // GitHub answers for these too.
	Tag     string       // The commit of a tag that has the name of the branch.
}

type RepoCommit struct {
	ID, Message, Author string
	At                  time.Time
	Files               map[string]string
}

func NewGitHub(tokens ...string) *GitHub {
	g := &GitHub{repos: map[string]*Repo{}, good: map[string]bool{}}
	for _, t := range tokens {
		g.good[t] = true
	}
	return g
}

func (g *GitHub) Repo(name string, private bool) *Repo {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := &Repo{Private: private, Branch: "main"}
	g.repos[name] = r
	return r
}

// Push adds a commit on top of the branch and returns its ID.
func (g *GitHub) Push(name, message string, files map[string]string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.repos[name]
	id := fmt.Sprintf("%x", sha1.Sum(fmt.Append(nil, name, message, len(r.Commits))))
	r.Commits = append([]RepoCommit{{id, message, "Ada Example", time.Date(2026, 12, 20, 10, len(r.Commits), 0, 0, time.UTC), files}}, r.Commits...)
	return id
}

func (g *GitHub) Revoke(token string) { g.mu.Lock(); defer g.mu.Unlock(); delete(g.good, token) }

// Asked lists the requests as "METHOD host/path".
func (g *GitHub) Asked() []string { g.mu.Lock(); defer g.mu.Unlock(); return slices.Clone(g.asked) }

func (g *GitHub) Leaks() []string { g.mu.Lock(); defer g.mu.Unlock(); return slices.Clone(g.leaks) }

// Reply builds an answer. Headers are pairs.
func Reply(q *http.Request, status int, body []byte, headers ...string) *http.Response {
	h := http.Header{}
	for i := 0; i < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{StatusCode: status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: h, Request: q, ContentLength: -1, Body: io.NopCloser(bytes.NewReader(body))}
}

func (g *GitHub) RoundTrip(q *http.Request) (*http.Response, error) {
	if err := q.Context().Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, q.Method+" "+q.URL.Host+q.URL.Path)
	token := strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer ")
	if token != "" && q.URL.Host != "api.github.com" || q.URL.Scheme != "https" {
		g.leaks = append(g.leaks, q.URL.String())
	}
	if g.Answer != nil {
		if res := g.Answer(q); res != nil {
			return res, nil
		}
	}
	if q.URL.Host == "codeload.github.com" {
		return g.archive(q), nil
	}
	if q.URL.Host != "api.github.com" {
		return nil, fmt.Errorf("no such host: %s", q.URL.Host)
	}
	if token != "" && !g.good[token] {
		return Reply(q, http.StatusUnauthorized, []byte(`{"message":"Bad credentials"}`)), nil
	}
	if q.URL.Path == "/user" {
		return Reply(q, http.StatusOK, []byte(`{"login":"ada"}`)), nil
	}
	parts := strings.Split(strings.TrimPrefix(q.URL.Path, "/repos/"), "/")
	var r *Repo
	if len(parts) >= 2 {
		r = g.repos[parts[0]+"/"+parts[1]]
	}
	if r == nil || r.Private && token == "" {
		return Reply(q, http.StatusNotFound, []byte(`{"message":"Not Found"}`)), nil
	}
	switch {
	case len(parts) == 2:
		data, _ := json.Marshal(map[string]any{"default_branch": r.Branch, "private": r.Private})
		return Reply(q, http.StatusOK, data), nil
	case len(parts) == 3 && parts[2] == "commits":
		return r.list(q), nil
	case len(parts) > 3 && parts[2] == "branches":
		if name := strings.Join(parts[3:], "/"); name == r.Branch && len(r.Commits) > 0 {
			data, _ := json.Marshal(map[string]any{"name": name, "commit": commitJSON(r.Commits[0])})
			return Reply(q, http.StatusOK, data), nil
		}
	case len(parts) > 3 && parts[2] == "compare":
		return r.compare(q, strings.Join(parts[3:], "/")), nil
	case len(parts) == 4 && parts[2] == "tarball":
		if _, ok := r.find(parts[3]); ok {
			return Reply(q, http.StatusFound, nil, "Location", "https://codeload.github.com/"+parts[0]+"/"+parts[1]+"/legacy.tar.gz/"+parts[3]+"?token=SHORTLIVED"), nil
		}
	}
	return Reply(q, http.StatusNotFound, nil), nil
}

func (r *Repo) find(id string) (RepoCommit, bool) {
	all := slices.Concat(r.Commits, r.Forks)
	i := slices.IndexFunc(all, func(c RepoCommit) bool { return c.ID == id })
	if i < 0 {
		return RepoCommit{}, false
	}
	return all[i], true
}

// compare answers for base...head. The changed files come last, and there can
// be a lot of them.
func (r *Repo) compare(q *http.Request, what string) *http.Response {
	base, head, _ := strings.Cut(what, "...")
	if _, ok := r.find(head); !ok || len(r.Commits) == 0 || r.Commits[0].ID != base {
		return Reply(q, http.StatusNotFound, []byte(`{"message":"Not Found"}`))
	}
	status, ahead := "diverged", 1
	if slices.ContainsFunc(r.Commits, func(c RepoCommit) bool { return c.ID == head }) {
		if status, ahead = "behind", 0; base == head {
			status = "identical"
		}
	}
	return Reply(q, http.StatusOK, fmt.Appendf(nil, `{"base_commit":{"status":"ahead"},"status":%q,"ahead_by":%d,"files":[{"patch":"%s`, status, ahead, strings.Repeat("x", 9<<20)))
}

func commitJSON(c RepoCommit) map[string]any {
	return map[string]any{"sha": c.ID, "commit": map[string]any{"message": c.Message, "author": map[string]any{"name": c.Author, "date": c.At}}}
}

func (r *Repo) list(q *http.Request) *http.Response {
	from := q.URL.Query().Get("sha")
	if from == r.Branch && r.Tag != "" {
		from = r.Tag
	}
	list := r.Commits
	if at := slices.IndexFunc(list, func(c RepoCommit) bool { return c.ID == from }); at >= 0 {
		list = list[at:]
	} else if from != r.Branch {
		one, ok := r.find(from)
		if !ok {
			return Reply(q, http.StatusNotFound, []byte(`{"message":"Not Found"}`))
		}
		list = []RepoCommit{one}
	}
	n, _ := strconv.Atoi(q.URL.Query().Get("per_page"))
	out := []any{}
	for _, c := range list[:min(n, len(list))] {
		out = append(out, commitJSON(c))
	}
	data, _ := json.Marshal(out)
	return Reply(q, http.StatusOK, data)
}

// archive is what git archive writes: one folder around everything, and the
// commit as a comment at the start.
func (g *GitHub) archive(q *http.Request) *http.Response {
	parts := strings.Split(strings.Trim(q.URL.Path, "/"), "/")
	if len(parts) != 4 || g.repos[parts[0]+"/"+parts[1]] == nil || q.URL.Query().Get("token") != "SHORTLIVED" {
		return Reply(q, http.StatusNotFound, nil)
	}
	c, ok := g.repos[parts[0]+"/"+parts[1]].find(parts[3])
	if !ok {
		return Reply(q, http.StatusNotFound, nil)
	}
	return Reply(q, http.StatusOK, GitArchive(c.ID, parts[1]+"-"+c.ID[:7], c.Files), "Content-Type", "application/x-gzip")
}

func GitArchive(id, top string, files map[string]string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	if id != "" {
		_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": id}})
	}
	_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: top + "/", Mode: 0775})
	for _, name := range names {
		_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: top + "/" + name, Mode: 0664, Size: int64(len(files[name]))})
		_, _ = io.WriteString(w, files[name])
	}
	_ = w.Close()
	_ = z.Close()
	return b.Bytes()
}
