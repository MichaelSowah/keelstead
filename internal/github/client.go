// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package github reads commits and archives of a repository. It talks to two
// fixed addresses over HTTPS and to nothing else. A token goes only to the
// first one.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	apiHost = "api.github.com"
	// answerSize is the largest answer that is read. 100 commits with long
	// messages fit.
	answerSize = 8 << 20
	// Commits is how many commits GitHub sends in one answer.
	Commits      = 100
	maxRedirects = 3
)

// The hosts where GitHub keeps archives.
var archiveHosts = []string{"codeload.github.com"}

// Client is ready to use. Its addresses cannot be changed. A test answers in
// place of them with a Transport of its own.
type Client struct {
	Transport http.RoundTripper
	Now       func() time.Time
}

// Error is a refusal of GitHub. Its text never holds an answer or an address,
// because both can carry a secret.
type Error struct {
	Code string
	// Until is when GitHub accepts requests again, for RateLimited.
	Until time.Time
}

const (
	TokenRefused    = "token_refused"
	NotFound        = "not_found"
	RateLimited     = "rate_limited"
	PendingApproval = "pending_approval"
	Unreachable     = "github_unreachable"
	Moved           = "unexpected_address"
)

var texts = map[string]string{
	TokenRefused:    "GitHub refused the token, or the token may not read the contents of this repository",
	NotFound:        "GitHub does not show this repository or branch",
	RateLimited:     "GitHub accepts no more requests for now",
	PendingApproval: "the organization has not approved this token yet",
	Unreachable:     "GitHub did not answer as expected",
	Moved:           "GitHub sent the download to an unexpected address",
}

func (e *Error) Error() string {
	if e.Code == RateLimited && !e.Until.IsZero() {
		return texts[e.Code] + ", try again at " + e.Until.UTC().Format("15:04 UTC")
	}
	return texts[e.Code]
}

var (
	owner  = regexp.MustCompile(`^[A-Za-z0-9](?:-?[A-Za-z0-9])*$`)
	name   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	commit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

// ValidOwner accepts the name of a user or an organization.
func ValidOwner(s string) bool { return len(s) <= 39 && owner.MatchString(s) }

func ValidCommit(s string) bool { return commit.MatchString(s) }

// ParseRepository reads owner/name or the address of a repository.
func ParseRepository(s string) (string, bool) {
	for _, prefix := range []string{"https://github.com/", "github.com/", "git@github.com:"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			s = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
			break
		}
	}
	who, what, ok := strings.Cut(s, "/")
	return s, ok && ValidOwner(who) && name.MatchString(what) && what != "." && what != ".."
}

// ValidBranch follows the rules of Git for names, without control characters
// and the few that Git itself refuses.
func ValidBranch(s string) bool {
	// GitHub would read such a name as a commit, also as one of a fork.
	if ValidCommit(s) {
		return false
	}
	if s == "" || len(s) > 250 || s == "@" || strings.HasPrefix(s, "-") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") || strings.Contains(s, "@{") {
		return false
	}
	if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f || r == 0xfffd || strings.ContainsRune(`~^:?*[\`, r) }) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(s, "/"), func(p string) bool {
		return p == "" || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".lock")
	})
}

// Commit is one commit of a branch.
type Commit struct {
	ID, Message, Author string
	At                  time.Time
}

// DefaultBranch is the branch that GitHub shows first.
func (c Client) DefaultBranch(ctx context.Context, repository, token string) (string, error) {
	var out struct {
		Branch string `json:"default_branch"`
	}
	if err := c.read(ctx, repository, "", nil, token, &out); err != nil {
		return "", err
	}
	if !ValidBranch(out.Branch) {
		return "", &Error{Code: Unreachable}
	}
	return out.Branch, nil
}

// Branch reads the newest commit of a branch. Only this address never takes a
// tag or a short ID with the same name.
func (c Client) Branch(ctx context.Context, repository, branch, token string) (Commit, error) {
	if !ValidBranch(branch) {
		return Commit{}, &Error{Code: NotFound}
	}
	var out struct {
		Name   string
		Commit commitAnswer
	}
	if err := c.read(ctx, repository, "/branches/"+branch, nil, token, &out); err != nil {
		return Commit{}, err
	}
	if out.Name != branch {
		return Commit{}, &Error{Code: Unreachable}
	}
	return out.Commit.commit()
}

// Newest lists the newest commits of a branch, at most Commits. An earlier list
// of the same branch saves the second request if nothing is new.
func (c Client) Newest(ctx context.Context, repository, branch, token string, earlier []Commit) ([]Commit, error) {
	tip, err := c.Branch(ctx, repository, branch, token)
	if err != nil {
		return nil, err
	}
	if len(earlier) > 0 && earlier[0].ID == tip.ID {
		return earlier, nil
	}
	list, err := c.commits(ctx, repository, tip.ID, Commits, token)
	if err == nil && list[0].ID != tip.ID {
		return nil, &Error{Code: Unreachable}
	}
	return list, err
}

type commitAnswer struct {
	SHA    string
	Commit struct {
		Message string
		Author  struct {
			Name string
			Date time.Time
		}
	}
}

func (a commitAnswer) commit() (Commit, error) {
	if !ValidCommit(a.SHA) {
		return Commit{}, &Error{Code: Unreachable}
	}
	first, _, _ := strings.Cut(a.Commit.Message, "\n")
	return Commit{a.SHA, line(first, 200), line(a.Commit.Author.Name, 100), a.Commit.Author.Date.UTC()}, nil
}

// commits lists what is at and below the commit from.
func (c Client) commits(ctx context.Context, repository, from string, limit int, token string) ([]Commit, error) {
	var answer []commitAnswer
	if err := c.read(ctx, repository, "/commits", url.Values{"sha": {from}, "per_page": {strconv.Itoa(limit)}}, token, &answer); err != nil {
		return nil, err
	}
	if len(answer) == 0 {
		return nil, &Error{Code: NotFound}
	}
	var out []Commit
	for _, a := range answer[:min(len(answer), limit)] {
		one, err := a.commit()
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	return out, nil
}

// One reads one commit. It does not prove that a branch of the repository has
// it: GitHub also answers for commits of any fork. Contains does.
func (c Client) One(ctx context.Context, repository, id, token string) (Commit, error) {
	if !ValidCommit(id) {
		return Commit{}, &Error{Code: NotFound}
	}
	list, err := c.commits(ctx, repository, id, 1, token)
	if err != nil {
		return Commit{}, err
	}
	if list[0].ID != id {
		return Commit{}, &Error{Code: NotFound}
	}
	return list[0], nil
}

// Contains asks whether the commit tip has another one below it, or is the same.
// GitHub describes the comparison as git log tip..id. So nothing may be ahead:
// "ahead" and "diverged" both say that id has commits which tip does not have.
func (c Client) Contains(ctx context.Context, repository, tip, id, token string) (bool, error) {
	if !ValidCommit(tip) || !ValidCommit(id) {
		return false, &Error{Code: NotFound}
	}
	res, err := c.found(ctx, repository, "/compare/"+tip+"..."+id, url.Values{"per_page": {"1"}}, token)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	var status string
	var ahead *int
	// The changed files come last and can be very long. Nothing needs them.
	in := json.NewDecoder(io.LimitReader(res.Body, answerSize))
	for start, _ := in.Token(); start == json.Delim('{') && in.More() && (status == "" || ahead == nil); {
		name, err := in.Token()
		var value json.RawMessage
		if err != nil || in.Decode(&value) != nil {
			break
		}
		if name == "status" {
			err = json.Unmarshal(value, &status)
		} else if name == "ahead_by" {
			err = json.Unmarshal(value, &ahead)
		}
		if err != nil {
			status = ""
			break
		}
	}
	if ahead != nil {
		switch status {
		case "identical", "behind":
			if *ahead == 0 {
				return true, nil
			}
		case "ahead", "diverged":
			if *ahead > 0 {
				return false, nil
			}
		}
	}
	return false, errors.Join(&Error{Code: Unreachable}, ctx.Err())
}

// CheckToken asks GitHub whether the token is good. It says nothing about the
// repositories that it can read.
func (c Client) CheckToken(ctx context.Context, token string) error {
	res, err := c.get(ctx, "/user", nil, token)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// line makes text of GitHub safe to show in one line.
func line(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if !strconv.IsPrint(r) || r == 0xfffd {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit-1]) + "…"
	}
	return strings.TrimSpace(s)
}

func (c Client) client() *http.Client {
	t := c.Transport
	if t == nil {
		t = transport
	}
	// Every redirect is looked at before anything is sent there.
	return &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// transport takes no proxy from the environment, which could point elsewhere.
var transport = &http.Transport{ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxResponseHeaderBytes: 64 << 10}

func (c Client) read(ctx context.Context, repository, path string, query url.Values, token string, out any) error {
	res, err := c.found(ctx, repository, path, query, token)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if json.NewDecoder(io.LimitReader(res.Body, answerSize)).Decode(out) != nil {
		return errors.Join(&Error{Code: Unreachable}, ctx.Err())
	}
	return nil
}

// found asks the API and accepts only a plain answer.
func (c Client) found(ctx context.Context, repository, path string, query url.Values, token string) (*http.Response, error) {
	res, err := c.repository(ctx, repository, path, query, token)
	if err != nil || res.StatusCode == http.StatusOK {
		return res, err
	}
	res.Body.Close()
	if res.StatusCode/100 == 3 {
		return nil, &Error{Code: NotFound} // Renamed or moved to another owner.
	}
	return nil, &Error{Code: Unreachable}
}

func (c Client) repository(ctx context.Context, repository, path string, query url.Values, token string) (*http.Response, error) {
	if clean, ok := ParseRepository(repository); !ok || clean != repository {
		return nil, &Error{Code: NotFound}
	}
	return c.get(ctx, "/repos/"+repository+path, query, token)
}

// get asks the API. The caller closes the body of an answer without an error.
func (c Client) get(ctx context.Context, path string, query url.Values, token string) (*http.Response, error) {
	u := url.URL{Scheme: "https", Host: apiHost, Path: path, RawQuery: query.Encode()}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, &Error{Code: Unreachable}
	}
	r.Header.Set("Accept", "application/vnd.github+json")
	r.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	r.Header.Set("User-Agent", "Keelstead")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.client().Do(r)
	if err != nil {
		return nil, errors.Join(&Error{Code: Unreachable}, ctx.Err())
	}
	if res.StatusCode < 400 {
		return res, nil
	}
	defer res.Body.Close()
	return nil, c.refusal(res, token != "")
}

// refusal turns an answer into one of a few codes.
func (c Client) refusal(res *http.Response, token bool) error {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	limited := res.Header.Get("X-RateLimit-Remaining") == "0" || res.Header.Get("Retry-After") != "" || res.StatusCode == http.StatusTooManyRequests
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return &Error{Code: TokenRefused}
	case limited && (res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests):
		until := now().Add(time.Minute)
		if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && n > 0 && n <= 86400 {
			until = now().Add(time.Duration(n) * time.Second)
		} else if n, err := strconv.ParseInt(res.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if at := time.Unix(n, 0); at.After(now()) && at.Before(now().Add(24*time.Hour)) {
				until = at
			}
		}
		return &Error{RateLimited, until.UTC()}
	case res.StatusCode == http.StatusForbidden && token:
		if strings.HasPrefix(res.Header.Get("X-GitHub-SSO"), "required") {
			return &Error{Code: PendingApproval}
		}
		var why struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&why)
		if text := strings.ToLower(why.Message); strings.Contains(text, "organization") || strings.Contains(text, "approv") {
			return &Error{Code: PendingApproval}
		}
		return &Error{Code: TokenRefused}
	case res.StatusCode < 500:
		// 404 also hides a private repository, and 409 is an empty one.
		return &Error{Code: NotFound}
	}
	return &Error{Code: Unreachable}
}

// Archive downloads one commit as tar.gz into dst and returns its size. It
// stops at the first byte above limit.
func (c Client) Archive(ctx context.Context, repository, id, token string, limit int64, dst io.Writer) (int64, error) {
	if !ValidCommit(id) {
		return 0, &Error{Code: NotFound}
	}
	res, err := c.repository(ctx, repository, "/tarball/"+id, nil, token)
	if err != nil {
		return 0, err
	}
	// From here on no request has the token. GitHub puts a short-lived one of
	// its own into the address.
	for range maxRedirects {
		if res.StatusCode == http.StatusOK {
			break
		}
		res.Body.Close()
		if res, err = c.follow(ctx, res); err != nil {
			return 0, err
		}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !slices.Contains(archiveHosts, res.Request.URL.Host) {
		return 0, &Error{Code: Moved}
	}
	if res.ContentLength > limit {
		return res.ContentLength, ErrTooLarge
	}
	out := &target{w: dst}
	n, err := io.Copy(out, io.LimitReader(res.Body, limit+1))
	switch {
	case out.err != nil:
		return n, out.err
	case err != nil:
		return n, errors.Join(&Error{Code: Unreachable}, ctx.Err())
	case n > limit:
		return n, ErrTooLarge
	}
	return n, nil
}

// target remembers an error of the disk, which is not GitHub's.
type target struct {
	w   io.Writer
	err error
}

func (t *target) Write(p []byte) (n int, err error) {
	n, err = t.w.Write(p)
	t.err = err
	return
}

var ErrTooLarge = errors.New("the archive is larger than the limit")

func (c Client) follow(ctx context.Context, res *http.Response) (*http.Response, error) {
	if res.StatusCode < 300 || res.StatusCode > 399 {
		return nil, &Error{Code: Moved}
	}
	to, err := res.Location()
	if err != nil || to.Scheme != "https" || to.User != nil || !slices.Contains(archiveHosts, to.Host) {
		return nil, &Error{Code: Moved}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, to.String(), nil)
	if err != nil {
		return nil, &Error{Code: Moved}
	}
	r.Header.Set("User-Agent", "Keelstead")
	next, err := c.client().Do(r)
	if err != nil {
		return nil, errors.Join(&Error{Code: Unreachable}, ctx.Err())
	}
	if next.StatusCode >= 400 {
		next.Body.Close()
		return nil, c.refusal(next, false)
	}
	return next, nil
}

// Address is the page of a commit, for people.
func Address(repository, id string) string {
	return "https://github.com/" + repository + "/commit/" + id
}
