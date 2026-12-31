// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	apiHost      = "api.wordpress.org"
	downloadHost = "downloads.wordpress.org"
	// answerSize is the largest answer that is read. The page of a plugin with
	// its whole history fits.
	answerSize = 8 << 20
	// English is the language that every WordPress has.
	English = "en_US"
)

// Client reads wordpress.org. It talks to two fixed hosts over HTTPS, follows no
// redirect, and tells them only names and versions, never which site asks. A test
// answers in place of them with a Transport of its own.
type Client struct{ Transport http.RoundTripper }

// Error is a refusal. Its text never holds an answer or an address.
type Error string

const (
	Unreachable Error = "wordpress_unreachable"
	NotFound    Error = "wordpress_not_found"
	TooLarge    Error = "wordpress_too_large"
	// WrongFile is for a package that differs from its checksums.
	WrongFile Error = "wordpress_wrong_file"
)

func (e Error) Error() string {
	switch e {
	case NotFound:
		return "wordpress.org does not have this package"
	case TooLarge:
		return "the package from wordpress.org is larger than the limit"
	case WrongFile:
		return "the package differs from the checksums of wordpress.org"
	}
	return "wordpress.org did not answer as expected"
}

// The kinds of packages.
const (
	Core     = "core"
	Plugin   = "plugin"
	Theme    = "theme"
	Language = "language"
)

// Package is one ZIP at wordpress.org. Name is empty for WordPress itself, and
// the code of a language, such as de_DE, for that.
type Package struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version"`
}

var (
	slug     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)
	release  = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){1,2}$`)
	version  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z+_-]*(\.[0-9A-Za-z+_-]+)*$`)
	language = regexp.MustCompile(`^[a-z]{2,3}(_[A-Za-z0-9]{2,12}){0,2}$`)
)

// ValidSlug accepts the name of a plugin or theme at wordpress.org, which is also
// the name of its folder.
func ValidSlug(s string) bool { return slug.MatchString(s) }

// ValidRelease accepts a finished version of WordPress, such as 7.2 or 7.2.1.
func ValidRelease(s string) bool { return release.MatchString(s) }

// Line is what the releases that only repair a version have in common, such as 7.2
// for 7.2.1.
func Line(version string) string {
	parts := strings.SplitN(version, ".", 3)
	return strings.Join(parts[:min(2, len(parts))], ".")
}

func ValidLanguage(s string) bool { return language.MatchString(s) }

func validVersion(s string) bool { return len(s) <= 40 && version.MatchString(s) }

// path is where the package is. Only checked names become part of it.
func (p Package) path() (string, bool) {
	switch p.Kind {
	case Core:
		return "/release/wordpress-" + p.Version + ".zip", p.Name == "" && ValidRelease(p.Version)
	case Plugin, Theme:
		return "/" + p.Kind + "/" + p.Name + "." + p.Version + ".zip", ValidSlug(p.Name) && validVersion(p.Version)
	case Language:
		return "/translation/core/" + p.Version + "/" + p.Name + ".zip", ValidLanguage(p.Name) && validVersion(p.Version)
	}
	return "", false
}

// Offer is a version of WordPress that wordpress.org gives out today. PHP is the
// oldest one that it runs on.
type Offer struct{ Version, PHP string }

// Offers lists the newest release first, then the newest one of each older line,
// such as 7.1.5.
func (c Client) Offers(ctx context.Context) ([]Offer, error) {
	var answer struct {
		Offers []struct {
			Version, Locale string
			PHP             string `json:"php_version"`
		}
	}
	if err := c.read(ctx, apiHost, "/core/version-check/1.7/", nil, &answer); err != nil {
		return nil, err
	}
	var out []Offer
	for _, o := range answer.Offers {
		if !ValidRelease(o.Version) || o.Locale != "" && o.Locale != English {
			continue
		}
		if !slices.ContainsFunc(out, func(v Offer) bool { return v.Version == o.Version }) {
			out = append(out, Offer{o.Version, o.PHP})
		}
	}
	if len(out) == 0 {
		return nil, Unreachable
	}
	return out, nil
}

// Translation is WordPress in one language. Package has the newest one for the
// version that was asked about, which can come from an older line.
type Translation struct {
	Name    string
	Package Package
}

// Languages lists the translations for a version by their own names. English is
// not among them, because every WordPress has it.
func (c Client) Languages(ctx context.Context, core string) ([]Translation, error) {
	if !ValidRelease(core) {
		return nil, NotFound
	}
	var answer struct {
		Translations []struct {
			Language, Version string
			Native            string `json:"native_name"`
		}
	}
	if err := c.read(ctx, apiHost, "/translations/core/1.0/", url.Values{"version": {core}}, &answer); err != nil {
		return nil, err
	}
	var out []Translation
	for _, t := range answer.Translations {
		p := Package{Language, t.Language, t.Version}
		if _, ok := p.path(); ok {
			out = append(out, Translation{cmp.Or(line(t.Native, 60), t.Language), p})
		}
	}
	slices.SortStableFunc(out, func(a, b Translation) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// Info is what the directory says about a plugin or a theme.
type Info struct {
	Package
	Title, Author string
	// Needs is the oldest WordPress, Tested the newest one its author has tried,
	// and PHP the oldest PHP. Each can be empty.
	Needs, Tested, PHP string
	// Plugins are the names of others that it needs.
	Plugins []string
}

// Newest finds a plugin or a theme in the directory by its name.
func (c Client) Newest(ctx context.Context, kind, name string) (Info, error) {
	if kind != Plugin && kind != Theme || !ValidSlug(name) {
		return Info{}, NotFound
	}
	query := url.Values{"action": {kind + "_information"}, "request[slug]": {name}, "request[fields][sections]": {"0"}, "request[fields][versions]": {"0"},
		"request[fields][requires]": {"1"}, "request[fields][requires_php]": {"1"}}
	var answer infoAnswer
	if err := c.read(ctx, apiHost, "/"+kind+"s/info/1.2/", query, &answer); err != nil {
		return Info{}, err
	}
	out, ok := answer.info(kind)
	if !ok || !strings.EqualFold(out.Name, name) {
		return Info{}, NotFound
	}
	return out, nil
}

// searchResults is how many a search gives.
const searchResults = 20

// Search finds plugins or themes by words, the best ones first. The address of a
// page at wordpress.org finds exactly that one.
func (c Client) Search(ctx context.Context, kind, words string) ([]Info, error) {
	if kind != Plugin && kind != Theme || !ValidSearch(words) {
		return nil, NotFound
	}
	if at := pageAddress.FindStringSubmatch(words); at != nil {
		if at[1] != kind+"s" {
			return nil, nil
		}
		one, err := c.Newest(ctx, kind, at[2])
		if err == NotFound {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		return []Info{one}, nil
	}
	query := url.Values{"action": {"query_" + kind + "s"}, "request[search]": {words}, "request[per_page]": {strconv.Itoa(searchResults)}, "request[page]": {"1"},
		"request[fields][sections]": {"0"}, "request[fields][versions]": {"0"}, "request[fields][description]": {"0"}, "request[fields][requires]": {"1"}, "request[fields][requires_php]": {"1"}}
	var answer struct{ Plugins, Themes []infoAnswer }
	if err := c.read(ctx, apiHost, "/"+kind+"s/info/1.2/", query, &answer); err != nil {
		return nil, err
	}
	var out []Info
	for _, a := range append(answer.Plugins, answer.Themes...) {
		if i, ok := a.info(kind); ok && len(out) < searchResults {
			out = append(out, i)
		}
	}
	return out, nil
}

var pageAddress = regexp.MustCompile(`^https://(?:[a-z-]{2,10}\.)?wordpress\.org/(plugins|themes)/([A-Za-z0-9][A-Za-z0-9_-]{0,99})/?$`)

// ValidSearch accepts a few words or an address.
func ValidSearch(words string) bool {
	return strings.TrimSpace(words) == words && words != "" && len(words) <= 200 && utf8.ValidString(words) && !strings.ContainsFunc(words, unicode.IsControl)
}

// The directory writes false for a text that it does not have.
type looseText string

func (t *looseText) UnmarshalJSON(raw []byte) error {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		*t = looseText(s)
	}
	return nil
}

type looseList []string

func (l *looseList) UnmarshalJSON(raw []byte) error {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		*l = list
	}
	return nil
}

// A theme has its author as an object, a plugin as a link.
type looseAuthor string

func (a *looseAuthor) UnmarshalJSON(raw []byte) error {
	var one struct {
		Name string `json:"display_name"`
	}
	var text string
	if json.Unmarshal(raw, &one) == nil {
		*a = looseAuthor(one.Name)
	} else if json.Unmarshal(raw, &text) == nil {
		*a = looseAuthor(text)
	}
	return nil
}

type infoAnswer struct {
	Name     looseText
	Slug     string
	Version  looseText
	Author   looseAuthor
	Requires looseText
	Tested   looseText
	PHP      looseText `json:"requires_php"`
	Plugins  looseList `json:"requires_plugins"`
}

var tag = regexp.MustCompile(`<[^>]*>`)

func (a infoAnswer) info(kind string) (Info, bool) {
	text := func(s string) string { return line(html.UnescapeString(tag.ReplaceAllString(s, "")), 120) }
	out := Info{Package: Package{kind, a.Slug, string(a.Version)}, Title: text(string(a.Name)), Author: text(string(a.Author)),
		Needs: plainVersion(string(a.Requires)), Tested: plainVersion(string(a.Tested)), PHP: plainVersion(string(a.PHP))}
	for _, p := range a.Plugins {
		if ValidSlug(p) {
			out.Plugins = append(out.Plugins, p)
		}
	}
	_, ok := out.path()
	out.Title = cmp.Or(out.Title, out.Name)
	return out, ok
}

func plainVersion(s string) string {
	if validVersion(s) {
		return s
	}
	return ""
}

// Sums are the right contents of a package: every file that it has, by its name in
// the package, with its checksums.
type Sums map[string]Sum

// Sum has a SHA-256 if wordpress.org knows it, and always an MD5. A file can have
// had more than one content under the same version.
type Sum struct{ MD5, SHA256 []string }

type sumText []string

func (s *sumText) UnmarshalJSON(raw []byte) error {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		*s = sumText{one}
		return nil
	}
	return json.Unmarshal(raw, (*[]string)(s))
}

// Sums asks for the checksums of a package. For WordPress itself they come from
// another host than the package. There are none for themes and languages, and a
// plugin can lack them too: ok is false then.
func (c Client) Sums(ctx context.Context, p Package) (sums Sums, ok bool, err error) {
	if _, valid := p.path(); !valid {
		return nil, false, NotFound
	}
	sums = Sums{}
	switch p.Kind {
	case Core:
		var answer struct {
			Checksums map[string]string
		}
		if err = c.read(ctx, apiHost, "/core/checksums/1.0/", url.Values{"version": {p.Version}, "locale": {English}}, &answer); err != nil {
			return nil, false, err
		}
		for name, sum := range answer.Checksums {
			sums[name] = Sum{MD5: []string{sum}}
		}
		if len(sums) == 0 {
			return nil, false, Unreachable // Every finished version has them.
		}
		return sums, true, nil
	case Plugin:
		var answer struct {
			Files map[string]struct{ MD5, SHA256 sumText }
		}
		err = c.read(ctx, downloadHost, "/plugin-checksums/"+p.Name+"/"+p.Version+".json", nil, &answer)
		if err == NotFound {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		for name, sum := range answer.Files {
			sums[name] = Sum{sum.MD5, sum.SHA256}
		}
		return sums, len(sums) > 0, nil
	}
	return nil, false, nil
}

// Download writes the package and returns its size. It stops at the first byte
// above limit.
func (c Client) Download(ctx context.Context, p Package, limit int64, dst io.Writer) (int64, error) {
	where, ok := p.path()
	if !ok {
		return 0, NotFound
	}
	res, err := c.get(ctx, downloadHost, where, nil)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.ContentLength > limit {
		return res.ContentLength, TooLarge
	}
	out := &disk{w: dst}
	n, err := io.Copy(out, io.LimitReader(res.Body, limit+1))
	switch {
	case out.err != nil:
		return n, out.err
	case err != nil:
		return n, errors.Join(Unreachable, ctx.Err())
	case n > limit:
		return n, TooLarge
	}
	return n, nil
}

// disk remembers an error of the disk, which is not that of wordpress.org.
type disk struct {
	w   io.Writer
	err error
}

func (d *disk) Write(p []byte) (n int, err error) {
	n, err = d.w.Write(p)
	d.err = err
	return
}

// transport takes no proxy from the environment, which could point elsewhere.
var transport = &http.Transport{ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxResponseHeaderBytes: 64 << 10}

func (c Client) read(ctx context.Context, host, path string, query url.Values, out any) error {
	res, err := c.get(ctx, host, path, query)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if json.NewDecoder(io.LimitReader(res.Body, answerSize)).Decode(out) != nil {
		return errors.Join(Unreachable, ctx.Err())
	}
	return nil
}

// get accepts only a plain answer. The caller closes its body.
func (c Client) get(ctx context.Context, host, path string, query url.Values) (*http.Response, error) {
	u := url.URL{Scheme: "https", Host: host, Path: path, RawQuery: query.Encode()}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, Unreachable
	}
	r.Header.Set("User-Agent", "Keelstead")
	t := c.Transport
	if t == nil {
		t = transport
	}
	client := http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(r)
	if err != nil {
		return nil, errors.Join(Unreachable, ctx.Err())
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, NotFound
	}
	return nil, Unreachable
}

// line makes text of somebody else safe to show in one line.
func line(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !strconv.IsPrint(r) || r == 0xfffd {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit-1]) + "…"
	}
	return s
}
