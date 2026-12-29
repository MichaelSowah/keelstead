// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/testutil"
)

const (
	token = "github_pat_Zq7very_private_0451"
	shop  = "Example-Org/shop"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return fmt.Sprint(err)
}

// clean checks an error, which people and logs will see.
func clean(t *testing.T, err error) {
	t.Helper()
	if text := fmt.Sprintf("%v %+v", err, err); strings.Contains(text, token) || strings.Contains(text, "SHORTLIVED") || strings.Contains(text, "://") {
		t.Error("the error tells too much:", text)
	}
}

func TestCommitsAndArchive(t *testing.T) {
	g := testutil.NewGitHub(token)
	repo := g.Repo(shop, true)
	for i := range 105 {
		g.Push(shop, fmt.Sprintf("Change %d\n\nmore", i), map[string]string{"index.php": fmt.Sprint(i)})
	}
	c := Client{Transport: g}
	branch, err := c.DefaultBranch(t.Context(), shop, token)
	must(t, err)
	list, err := c.Newest(t.Context(), shop, branch, token, nil)
	must(t, err)
	if branch != "main" || len(list) != Commits || list[0].Message != "Change 104" || list[0].Author != "Ada Example" || list[0].At.IsZero() || list[0].ID != repo.Commits[0].ID {
		t.Fatal(branch, len(list), list[0])
	}
	var b bytes.Buffer
	n, err := c.Archive(t.Context(), shop, list[3].ID, token, 1<<20, &b)
	must(t, err)
	if n != int64(b.Len()) || !bytes.Equal(b.Bytes(), testutil.GitArchive(list[3].ID, "shop-"+list[3].ID[:7], map[string]string{"index.php": "101"})) {
		t.Fatal(n)
	}
	if one, err := c.One(t.Context(), shop, list[7].ID, token); err != nil || one != list[7] {
		t.Fatal(one, err)
	}
	other := Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		q.Set("sha", list[8].ID)
		r.URL.RawQuery = q.Encode()
		return g.RoundTrip(r)
	})}
	if _, err := other.One(t.Context(), shop, list[7].ID, token); code(err) != NotFound {
		t.Fatal("takes another commit", err)
	}
	must(t, c.CheckToken(t.Context(), token))
	if len(g.Leaks()) != 0 {
		t.Fatal(g.Leaks())
	}
	// The same without a token, on a public repository.
	repo.Private = false
	_, err = c.Archive(t.Context(), shop, list[0].ID, "", 1<<20, &bytes.Buffer{})
	must(t, err)
	if n, err = c.Archive(t.Context(), shop, list[0].ID, "", 10, &bytes.Buffer{}); !errors.Is(err, ErrTooLarge) || n != 11 {
		t.Fatal(n, err)
	}
}

func TestRefusals(t *testing.T) {
	now := time.Unix(1798000000, 0)
	reset := now.Add(37 * time.Minute)
	for name, x := range map[string]struct {
		status  int
		body    string
		headers []string
		token   string
		want    string
		until   time.Time
	}{
		"wrong token":              {401, `{"message":"Bad credentials"}`, nil, token, TokenRefused, time.Time{}},
		"missing right":            {403, `{"message":"Resource not accessible by personal access token"}`, nil, token, TokenRefused, time.Time{}},
		"not approved":             {403, `{"message":"The 'Example' organization forbids access"}`, nil, token, PendingApproval, time.Time{}},
		"single sign-on":           {403, "", []string{"X-GitHub-SSO", "required; url=https://github.com/orgs/x/sso"}, token, PendingApproval, time.Time{}},
		"private or missing":       {404, "", nil, "", NotFound, time.Time{}},
		"forbidden, no token":      {403, "", nil, "", NotFound, time.Time{}},
		"empty repository":         {409, "", nil, "", NotFound, time.Time{}},
		"renamed":                  {301, "", []string{"Location", "https://api.github.com/repositories/1"}, token, NotFound, time.Time{}},
		"limit":                    {403, "", []string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", fmt.Sprint(reset.Unix())}, "", RateLimited, reset},
		"limit with a token":       {429, "", []string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", fmt.Sprint(reset.Unix())}, token, RateLimited, reset},
		"second limit":             {403, "", []string{"Retry-After", "90"}, token, RateLimited, now.Add(90 * time.Second)},
		"limit without a time":     {429, "", nil, "", RateLimited, now.Add(time.Minute)},
		"limit with a far time":    {429, "", []string{"X-RateLimit-Reset", "99999999999"}, "", RateLimited, now.Add(time.Minute)},
		"GitHub is down":           {502, "<html>" + token, nil, token, Unreachable, time.Time{}},
		"no JSON":                  {200, "<html>", nil, token, Unreachable, time.Time{}},
		"a commit that is no hash": {200, `[{"sha":"../../user"}]`, nil, token, Unreachable, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			g := testutil.NewGitHub(token)
			g.Answer = func(q *http.Request) *http.Response {
				return testutil.Reply(q, x.status, []byte(x.body), x.headers...)
			}
			c := Client{Transport: g, Now: func() time.Time { return now }}
			_, err := c.Newest(t.Context(), shop, "main", x.token, nil)
			var e *Error
			if !errors.As(err, &e) || e.Code != x.want || !e.Until.Equal(x.until) {
				t.Fatal(err)
			}
			clean(t, err)
		})
	}
}

// The token goes to one host only, and a download to GitHub's own hosts only.
func TestRedirects(t *testing.T) {
	id := strings.Repeat("a", 40)
	for name, to := range map[string]string{
		"another host":        "https://evil.example/x?token=SHORTLIVED",
		"a similar host":      "https://codeload.github.com.evil.example/x",
		"no encryption":       "http://codeload.github.com/x",
		"another port":        "https://codeload.github.com:8443/x",
		"a user in it":        "https://codeload.github.com@evil.example/x",
		"credentials":         "https://a:b@codeload.github.com/x",
		"cloud metadata":      "https://169.254.169.254/latest",
		"back to the API":     "https://api.github.com/user",
		"not an address":      "://",
		"round and round":     "https://codeload.github.com/again",
		"without an address ": "",
	} {
		t.Run(name, func(t *testing.T) {
			g := testutil.NewGitHub(token)
			g.Answer = func(q *http.Request) *http.Response {
				return testutil.Reply(q, http.StatusFound, nil, "Location", to)
			}
			_, err := Client{Transport: g}.Archive(t.Context(), shop, id, token, 1<<20, &bytes.Buffer{})
			want := Moved
			if to == "://" {
				want = Unreachable // The library already refuses it.
			}
			if code(err) != want || len(g.Leaks()) != 0 {
				t.Fatal(err, g.Leaks())
			}
			clean(t, err)
			for _, asked := range g.Asked()[1:] {
				if asked != "GET codeload.github.com/again" {
					t.Fatal("asked", asked)
				}
			}
			if len(g.Asked()) > 1+maxRedirects {
				t.Fatal(g.Asked())
			}
		})
	}
	// An archive straight from the API host is no archive of GitHub either.
	g := testutil.NewGitHub(token)
	g.Answer = func(q *http.Request) *http.Response { return testutil.Reply(q, 200, []byte("x")) }
	if _, err := (Client{Transport: g}).Archive(t.Context(), shop, id, token, 1<<20, &bytes.Buffer{}); code(err) != Moved {
		t.Fatal(err)
	}
}

type fullDisk struct{}

var errFull = errors.New("no space left")

func (fullDisk) Write([]byte) (int, error) { return 0, errFull }

func TestArchiveStops(t *testing.T) {
	g := testutil.NewGitHub()
	g.Repo(shop, false)
	id := g.Push(shop, "one", map[string]string{"a": "b"})
	c := Client{Transport: g}
	if _, err := c.Archive(t.Context(), shop, id, "", 1<<20, fullDisk{}); !errors.Is(err, errFull) || code(err) == Unreachable {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Archive(ctx, shop, id, "", 1<<20, &bytes.Buffer{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{"a/b": "a/b", "https://github.com/a/b": "a/b", "https://github.com/a/b.git": "a/b", "https://github.com/a/b/": "a/b", "github.com/a/b": "a/b", "git@github.com:a/b.git": "a/b", "A-1/b.c_d-e": "A-1/b.c_d-e"} {
		if got, ok := ParseRepository(in); !ok || got != want {
			t.Error(in, got, ok)
		}
	}
	for _, in := range []string{"", "a", "a/", "/b", "a/b/c", "a/..", "a/.", "-a/b", "a-/b", "a--b/c", "a/b?x=1", "a/b#x", "a/b c", "https://gitlab.com/a/b", "http://github.com/a/b", "https://github.com/a/b/tree/main", "a%2f/b", strings.Repeat("a", 40) + "/b", "a/" + strings.Repeat("b", 101), "../b"} {
		if got, ok := ParseRepository(in); ok {
			t.Error("accepted", in, got)
		}
	}
	for _, in := range []string{"main", "feature/one", "v1.2", "release-2026", "über"} {
		if !ValidBranch(in) {
			t.Error("refused", in)
		}
	}
	bad := []string{"", "@", "-x", "a..b", "a b", "a\n", "a~1", "a^", "a:b", "a?", "a*", "a[", `a\b`, "/a", "a/", "a//b", ".a", "a/.b", "a.lock", "a.", "a@{1}", strings.Repeat("a", 40), strings.Repeat("a", 251)}
	for _, in := range bad {
		if ValidBranch(in) {
			t.Error("accepted", in)
		}
	}
	// Nothing invalid reaches GitHub.
	g := testutil.NewGitHub()
	c := Client{Transport: g}
	_, one := c.Newest(t.Context(), "a/../../user", "main", token, nil)
	_, two := c.Newest(t.Context(), shop, "main&sha=x y", token, nil)
	_, three := c.Archive(t.Context(), shop, "main", token, 1, nil)
	_, four := c.One(t.Context(), shop, "main", token)
	if !slices.Equal([]string{code(one), code(two), code(three), code(four)}, []string{NotFound, NotFound, NotFound, NotFound}) || len(g.Asked()) != 0 {
		t.Fatal(one, two, three, four, g.Asked())
	}
	if transport.Proxy != nil {
		t.Fatal("a proxy could read the archive address")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// GitHub answers for commits of every fork, so this is the only way to know.
func TestContains(t *testing.T) {
	hub := testutil.NewGitHub("good")
	r := hub.Repo("acme/shop", true)
	first := hub.Push("acme/shop", "one", nil)
	tip := hub.Push("acme/shop", "two", nil)
	fork := strings.Repeat("f", 40)
	r.Forks = []testutil.RepoCommit{{ID: fork}}
	c := Client{Transport: hub}
	for id, want := range map[string]bool{first: true, tip: true, fork: false} {
		if got, err := c.Contains(t.Context(), "acme/shop", tip, id, "good"); err != nil || got != want {
			t.Error(id, got, err)
		}
	}
	// "ahead" and "diverged" both have commits that the branch does not have.
	for body, want := range map[string]string{
		`{"status":"identical","ahead_by":0}`: "yes", `{"ahead_by":0,"status":"behind","behind_by":4}`: "yes",
		`{"status":"ahead","ahead_by":1}`: "no", `{"status":"diverged","ahead_by":2,"behind_by":1}`: "no",
		`{"status":"ahead","ahead_by":0}`: "", `{"status":"behind","ahead_by":1}`: "", `{"status":"behind"}`: "", `{"ahead_by":0}`: "", `{"status":"behind","ahead_by":"0"}`: "",
		`{"status":"behind","ahead_by":null}`: "", `{}`: "", `[]`: "", `{"files":[{"status":"behind","ahead_by":0}]}`: "", `{"status":"beh`: "", "": "",
	} {
		hub.Answer = func(q *http.Request) *http.Response { return testutil.Reply(q, 200, []byte(body)) }
		got, err := c.Contains(t.Context(), "acme/shop", tip, first, "good")
		if got != (want == "yes") || (err == nil) != (want != "") || err != nil && code(err) != Unreachable {
			t.Error(body, got, err)
		}
	}
	hub.Answer = nil
	for _, bad := range [][2]string{{"main", first}, {"mallory:main", first}, {tip, "main"}, {first, tip}} {
		if got, err := c.Contains(t.Context(), "acme/shop", bad[0], bad[1], "good"); got || code(err) != NotFound {
			t.Error(bad, got, err)
		}
	}
	if len(hub.Leaks()) != 0 {
		t.Fatal("the token went elsewhere")
	}
}

// A tag can have the name of a branch, and GitHub then takes the tag.
func TestBranchNotTag(t *testing.T) {
	hub := testutil.NewGitHub()
	r := hub.Repo("acme/shop", false)
	r.Branch = "release/1.0#a"
	hub.Push("acme/shop", "one", nil)
	tip := hub.Push("acme/shop", "two", nil)
	r.Forks, r.Tag = []testutil.RepoCommit{{ID: strings.Repeat("f", 40)}}, strings.Repeat("f", 40)
	c := Client{Transport: hub}
	list, err := c.Newest(t.Context(), "acme/shop", r.Branch, "", nil)
	if err != nil || len(list) != 2 || list[0].ID != tip {
		t.Fatal(list, err)
	}
	if one, err := c.Branch(t.Context(), "acme/shop", r.Branch, ""); err != nil || one != list[0] {
		t.Fatal(one, err)
	}
	for body, want := range map[string]string{
		`{"name":"release/1.0#a","commit":{"sha":"` + tip + `"}}`:     "",
		`{"name":"main","commit":{"sha":"` + tip + `"}}`:              Unreachable,
		`{"name":"release/1.0#a","commit":{"sha":"../../user"}}`:      Unreachable,
		`{"name":"release/1.0#a","commit":{"sha":"` + tip[:7] + `"}}`: Unreachable,
	} {
		hub.Answer = func(q *http.Request) *http.Response { return testutil.Reply(q, 200, []byte(body)) }
		if _, err := c.Branch(t.Context(), "acme/shop", r.Branch, ""); want == "" != (err == nil) || err != nil && code(err) != want {
			t.Error(body, err)
		}
	}
	// The list must begin with the commit that the branch has.
	hub.Answer = func(q *http.Request) *http.Response {
		if strings.Contains(q.URL.Path, "/branches/") {
			return nil
		}
		return testutil.Reply(q, 200, []byte(`[{"sha":"`+r.Tag+`"}]`))
	}
	if _, err := c.Newest(t.Context(), "acme/shop", r.Branch, "", nil); code(err) != Unreachable {
		t.Fatal(err)
	}
}
