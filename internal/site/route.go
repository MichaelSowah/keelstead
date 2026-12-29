// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Route is what an operator added to the way visitors reach a site. A site
// without any of it has none, and then its part of the Caddyfile is the same as
// before v0.4.4.
type Route struct {
	// Names are the further names, sorted. A name that waits after a restore
	// is not in here.
	Names []Name `json:",omitempty"`
	// Code is how the names that do not serve the site redirect to the main one.
	Code int `json:",omitzero"`
	// Certificates are the imported ones in use, sorted by ID. Every other name
	// has an automatic certificate.
	Certificates []Certificate `json:",omitempty"`
	// Rules are the applied settings.
	Rules *Routing `json:",omitempty"`
}

// Name is a further name of a site. It redirects to the main one or serves the
// site itself.
type Name struct {
	Name   string
	Serves bool
}

// Certificate is an imported certificate. Its ID names its files for Caddy.
type Certificate struct {
	ID string
	// Fingerprint is the SHA-256 of the certificate, in small hex digits.
	Fingerprint string
	// Names are the names of the site that use it, sorted.
	Names []string
	// Covers are all names in the certificate, also those that nobody uses.
	// Caddy offers a loaded certificate to every site.
	Covers []string
}

const (
	MaxNames        = 20
	DefaultRedirect = 301

	// RoutingFormat is the latest format of Routing that this version knows.
	RoutingFormat  = 2
	MaxRules       = 100
	MaxHeaders     = 50
	MaxHeaderValue = 1024
	MaxRouting     = 64 << 10
)

// Routing holds the settings of one site. Every value that is left out means
// the behaviour of a site without settings, so a later version can add more. An
// earlier version refuses what it does not know, and never ignores it.
type Routing struct {
	Format int `json:"format"`
	// HTTP answers visitors without HTTPS too, in place of redirecting them.
	HTTP      bool       `json:"http,omitempty"`
	Redirects []Redirect `json:"redirects,omitempty"`
	Rewrites  []Rewrite  `json:"rewrites,omitempty"`
	Headers   []Header   `json:"headers,omitempty"`
	// RealIP sends X-Real-IP to the application, and ForwardedServer sends
	// X-Forwarded-Server.
	RealIP          bool `json:"real_ip,omitempty"`
	ForwardedServer bool `json:"forwarded_server,omitempty"`
	// Compression is empty, "gzip" or "zstd" for both.
	Compression string `json:"compression,omitempty"`
	// MaxBody is the largest request in MB. Zero sets no limit.
	MaxBody int        `json:"max_body,omitempty"`
	Logs    *AccessLog `json:"logs,omitempty"`

	// Everything below came with format 2. See Current.

	// Access are the rules for addresses, networks and bots.
	Access []AccessRule `json:"access,omitempty"`
	// Exceptions are addresses and networks that need no Cloudflare and no
	// login, and that no bot filter stops.
	Exceptions []string `json:"exceptions,omitempty"`
	// CloudflareOnly refuses visitors who do not come through Cloudflare.
	CloudflareOnly bool `json:"cloudflare_only,omitempty"`
	BotFilter      bool `json:"bot_filter,omitempty"`
	// Login turns basic authentication on.
	Login  *Login    `json:"login,omitempty"`
	Errors *ErrorLog `json:"errors,omitempty"`
	// Assets is for images, styles, scripts and fonts. CachePolicy is for every
	// other answer: empty for what the application says, "no-store",
	// "revalidate" or "private".
	Assets      *AssetCache `json:"assets,omitempty"`
	CachePolicy string      `json:"cache_policy,omitempty"`
	// Clear is the command that empties the application's own cache, when an
	// operator asks for it. It belongs to the page Cache, not to the Routing tab.
	Clear *ClearCommand `json:"clear,omitempty"`
}

// From is an exact path or ends in /*. To is one path on the same site.
type Redirect struct {
	From string `json:"from"`
	To   string `json:"to"`
	Code int    `json:"code"`
}

type Rewrite struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Header is sent to the application (On is "request") or to the visitor
// ("response").
type Header struct {
	On    string `json:"on"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type AccessLog struct {
	Format string `json:"format"` // json or console
	Days   int    `json:"days"`
}

// Clean returns the route in the one form that is compared and saved: sorted,
// and none at all when nothing is left in it.
func (r *Route) Clean() *Route {
	if r == nil || len(r.Names)+len(r.Certificates) == 0 && r.Rules == nil {
		return nil
	}
	out := Route{Names: slices.Clone(r.Names), Code: r.Code}
	if r.Rules != nil {
		rules := r.Rules.Current()
		out.Rules = &rules
	}
	slices.SortFunc(out.Names, func(a, b Name) int { return strings.Compare(a.Name, b.Name) })
	if len(out.Names) == 0 {
		out.Names, out.Code = nil, 0
	}
	for _, c := range r.Certificates {
		c.Names = slices.Sorted(slices.Values(c.Names))
		out.Certificates = append(out.Certificates, c)
	}
	slices.SortFunc(out.Certificates, func(a, b Certificate) int { return strings.Compare(a.ID, b.ID) })
	return &out
}

// Serving lists the names that answer with the site itself, the main one first.
func (r *Route) Serving(main string) []string {
	names := []string{main}
	if r != nil {
		for _, n := range r.Names {
			if n.Serves {
				names = append(names, n.Name)
			}
		}
	}
	return names
}

// Redirecting lists the names that only lead to the main one.
func (r *Route) Redirecting() []string {
	var names []string
	if r != nil {
		for _, n := range r.Names {
			if !n.Serves {
				names = append(names, n.Name)
			}
		}
	}
	return names
}

// Certificate returns the imported certificate that a name uses.
func (r *Route) Certificate(name string) (Certificate, bool) {
	if r != nil {
		for _, c := range r.Certificates {
			if slices.Contains(c.Names, name) {
				return c, true
			}
		}
	}
	return Certificate{}, false
}

// Lists reports whether the certificate has exactly this name.
func (c Certificate) Lists(name string) bool {
	return slices.ContainsFunc(c.Covers, func(n string) bool { return strings.EqualFold(n, name) })
}

// Fits reports whether the certificate is valid for a name, also through a
// wildcard. That stands for one label only.
func (c Certificate) Fits(name string) bool {
	_, parent, found := strings.Cut(name, ".")
	return c.Lists(name) || found && c.Lists("*."+parent)
}

// Validate checks a route together with the main name of its site.
func (r *Route) Validate(main string) error {
	if r == nil {
		return nil
	}
	if len(r.Names) > MaxNames {
		return fmt.Errorf("a site has at most %d further names", MaxNames)
	}
	all := []string{main}
	for _, n := range r.Names {
		if name, err := Domain(n.Name); err != nil || name != n.Name || PreviewHost(name) {
			return errors.New("invalid name of a site")
		}
		if slices.Contains(all, n.Name) {
			return errors.New("a site has the same name twice")
		}
		all = append(all, n.Name)
	}
	if len(r.Names) > 0 && !redirectCode(r.Code) {
		return errors.New("choose 301, 302, 307 or 308 for the redirect")
	}
	used := map[string]bool{}
	for _, c := range r.Certificates {
		if len(c.Names) == 0 || !certificatePrint.MatchString(c.Fingerprint) {
			return errors.New("a certificate in use needs a name and a fingerprint")
		}
		for _, name := range c.Names {
			if used[name] || !slices.Contains(all, name) || !c.Fits(name) {
				return errors.New("a certificate does not fit its names")
			}
			used[name] = true
		}
	}
	if r.Rules == nil {
		return nil
	}
	return r.Rules.Validate()
}

func redirectCode(code int) bool { return slices.Contains([]int{301, 302, 307, 308}, code) }

// ParseRouting reads a saved or submitted document and checks every value.
func ParseRouting(data []byte) (*Routing, error) {
	if len(data) > MaxRouting {
		return nil, errors.New("the routing settings are too large")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var r Routing
	if err := d.Decode(&r); err != nil {
		return nil, errors.New("these routing settings are not valid for this version of Keelstead")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("these routing settings are not valid for this version of Keelstead")
	}
	// An empty list and none are the same settings, also in a comparison.
	if len(r.Redirects) == 0 {
		r.Redirects = nil
	}
	if len(r.Rewrites) == 0 {
		r.Rewrites = nil
	}
	if len(r.Headers) == 0 {
		r.Headers = nil
	}
	if len(r.Access) == 0 {
		r.Access = nil
	}
	if len(r.Exceptions) == 0 {
		r.Exceptions = nil
	}
	if r.Login != nil && len(r.Login.OpenPaths) == 0 {
		r.Login.OpenPaths = nil
	}
	if r.Assets != nil && len(r.Assets.Except) == 0 {
		r.Assets.Except = nil
	}
	return &r, r.Validate()
}

// Document returns the settings as they are saved.
func (r Routing) Document() ([]byte, error) {
	r = r.Current()
	if err := r.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(r)
	if err == nil && len(data) > MaxRouting {
		err = errors.New("the routing settings are too large")
	}
	return data, err
}

var (
	certificatePrint = regexp.MustCompile(`^[0-9a-f]{64}$`)

	rulePath       = regexp.MustCompile(`^/[a-zA-Z0-9_./-]*$`)
	customHeader   = regexp.MustCompile(`(?i)^X-[a-z0-9-]+$`)
	reservedHeader = regexp.MustCompile(`(?i)^X-(Real-IP|Forwarded|Keelstead|Accel|Original|Rewrite|Sendfile|HTTP-Method)`)
	policyHeader   = regexp.MustCompile(`(?i)^(Referrer-Policy|Permissions-Policy|Content-Language)$`)
	headerValue    = regexp.MustCompile(`^[a-zA-Z0-9_ .,:;()=/-]+$`)
)

// Validate allows only what can stand in a Caddyfile as it is. Braces, quotes,
// line breaks and backslashes are in none of the patterns.
func (r Routing) Validate() error {
	if r.Format < 1 || r.Format > RoutingFormat {
		return errors.New("these routing settings need another version of Keelstead")
	}
	if len(r.Redirects)+len(r.Rewrites) > MaxRules {
		return fmt.Errorf("a site has at most %d redirects and rewrites", MaxRules)
	}
	for _, x := range r.Redirects {
		if !redirectCode(x.Code) {
			return errors.New("choose 301, 302, 307 or 308 for the redirect")
		}
	}
	if err := checkRules(r.rules()); err != nil {
		return err
	}
	if len(r.Headers) > MaxHeaders {
		return fmt.Errorf("a site has at most %d headers", MaxHeaders)
	}
	seen := map[string]bool{}
	for _, h := range r.Headers {
		allowed := customHeader.MatchString(h.Name) && !reservedHeader.MatchString(h.Name) ||
			h.On == "response" && policyHeader.MatchString(h.Name)
		if h.On != "request" && h.On != "response" || !allowed || len(h.Name) > 64 {
			return errors.New("choose an own X- header or a supported policy header")
		}
		if len(h.Value) > MaxHeaderValue || !headerValue.MatchString(h.Value) || strings.TrimSpace(h.Value) == "" {
			return errors.New("a header needs a plain value without quotes")
		}
		key := h.On + strings.ToLower(h.Name)
		if seen[key] {
			return errors.New("this header is set twice")
		}
		seen[key] = true
	}
	if r.Compression != "" && r.Compression != "gzip" && r.Compression != "zstd" {
		return errors.New("choose a supported compression")
	}
	if r.MaxBody < 0 || r.MaxBody > 4096 {
		return errors.New("choose a largest request from 1 to 4096 MB, or no limit")
	}
	if l := r.Logs; l != nil && (l.Format != "json" && l.Format != "console" || l.Days < 1 || l.Days > 365) {
		return errors.New("choose JSON or Console and 1 to 365 days for the access log")
	}
	return r.validateNew()
}

func (r Routing) rules() []Rewrite {
	all := slices.Clone(r.Rewrites)
	for _, x := range r.Redirects {
		all = append(all, Rewrite{x.From, x.To})
	}
	return all
}

// Covers reports whether a redirect or a rewrite takes this path away from the
// application. That must never happen to the health path of a site.
func (r *Routing) Covers(path string) bool {
	if r == nil {
		return false
	}
	path, _, _ = strings.Cut(path, "?")
	path = cleanPath(path)
	return slices.ContainsFunc(r.rules(), func(x Rewrite) bool { return pathMatches(strings.ToLower(x.From), path) })
}

// cleanPath brings a requested path into the form that Caddy compares with a
// rule: decoded, without empty or relative parts and in lower case. A rule has
// this form already, apart from its letters. See validRulePath.
func cleanPath(text string) string {
	if decoded, err := url.PathUnescape(text); err == nil {
		text = decoded
	}
	clean := path.Clean(text)
	if strings.HasSuffix(text, "/") && clean != "/" {
		clean += "/"
	}
	return strings.ToLower(clean)
}

// pathMatches wants both sides in lower case, because Caddy does not look at
// upper and lower case.
func pathMatches(rule, path string) bool {
	if prefix, ok := strings.CutSuffix(rule, "*"); ok {
		return strings.HasPrefix(path, prefix)
	}
	return rule == path
}

func validRulePath(path string) bool {
	return harmlessPath(path) && !strings.HasPrefix(strings.ToLower(path), "/.well-known")
}

func harmlessPath(path string) bool {
	return rulePath.MatchString(path) && len(path) <= 1024 && !strings.Contains(path, "..") && !strings.Contains(path, "//") &&
		!strings.Contains(path+"/", "/./")
}

func checkRules(rules []Rewrite) error {
	lower := make([]Rewrite, len(rules)) // As Caddy compares them.
	for i, x := range rules {
		from, wild := strings.CutSuffix(x.From, "*")
		if !validRulePath(from) || from == "/" || wild && !strings.HasSuffix(from, "/") {
			return errors.New("use a path such as /old or /blog/*, not the whole site or a certificate path")
		}
		if !validRulePath(x.To) {
			return errors.New("use a path on the same site as the destination, such as /articles")
		}
		x = Rewrite{strings.ToLower(x.From), strings.ToLower(x.To)}
		for _, y := range lower[:i] {
			if pathMatches(x.From, y.From) || pathMatches(y.From, x.From) {
				return errors.New("two redirects or rewrites have the same path")
			}
		}
		lower[i] = x
	}
	// With no overlap at most one rule follows a destination. A chain that is
	// longer than the list has been somewhere twice.
	next := make([]int, len(rules))
	for i, x := range lower {
		next[i] = slices.IndexFunc(lower, func(y Rewrite) bool { return pathMatches(y.From, x.To) })
	}
	for at := range next {
		for range next {
			if at = next[at]; at < 0 {
				break
			}
		}
		if at >= 0 {
			return errors.New("the redirects and rewrites lead in a circle")
		}
	}
	return nil
}
