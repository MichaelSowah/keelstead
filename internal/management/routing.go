// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// RoutingApply puts the saved draft of a site into use.
const RoutingApply = "routing-apply"

// RoutingSaveAction saves the draft. It is not a job.
const RoutingSaveAction = "routing_draft"

// RoutingRead reports whether an action only reads the Routing tab.
func RoutingRead(action string) bool { return action == "routing" || action == "routing_version" }

// RoutingDocument is what the Routing tab edits, whole and in its own words.
// The server keeps site.Routing. A field that this release does not connect
// is refused with another value than its default, so nobody believes it works.
type RoutingDocument struct {
	HTTPS    bool            `json:"https"`
	Redirect string          `json:"redirect"`
	Index    string          `json:"index"`
	Rules    []RoutingRule   `json:"rules"`
	Version  string          `json:"version"`
	Connect  int             `json:"connect"`
	Read     int             `json:"read"`
	Write    int             `json:"write"`
	Wait     int             `json:"wait"`
	Stream   string          `json:"stream"`
	Buffer   string          `json:"buffer"`
	Preserve bool            `json:"preserve"`
	RealIP   bool            `json:"ip"`
	Forward  bool            `json:"forward"`
	Headers  []RoutingHeader `json:"headers"`
	// Zstandard + gzip, gzip or Off.
	Compression string `json:"compression"`
	// The largest request in MB, or null for no limit.
	Limit  *int   `json:"limit"`
	Cache  string `json:"cache"`
	Access bool   `json:"access"`
	Format string `json:"format"`
	Keep   int    `json:"keep"`
	Errors bool   `json:"errors"`
	// Last, see Text.
	RoutingAccess
}

type RoutingRule struct {
	Type string `json:"type"` // Redirect or Rewrite
	Path string `json:"path"`
	Dest string `json:"dest"`
	Code string `json:"code,omitempty"` // Only a redirect has one.
}

type RoutingHeader struct {
	Type  string `json:"type"` // Request or Response
	Name  string `json:"name"`
	Value string `json:"value"`
}

const (
	bothCompressions = "Zstandard + gzip"
	noCompression    = "Off"
)

// RoutingOf shows saved settings. None are the behaviour of a site before
// v0.4.4.
func RoutingOf(r *site.Routing, code int, kind string) RoutingDocument {
	if r == nil {
		r = &site.Routing{Format: 1}
	}
	if code == 0 {
		code = site.DefaultRedirect
	}
	d := RoutingDocument{
		HTTPS: !r.HTTP, Redirect: strconv.Itoa(code), Index: "index.html", Rules: []RoutingRule{}, Headers: []RoutingHeader{},
		Version: "Automatic", Connect: 3, Stream: "Automatic", Buffer: "Automatic", Preserve: kind != "proxy", Cache: shownAs(cachePolicies, r.CachePolicy),
		RealIP: r.RealIP, Forward: r.ForwardedServer, Compression: noCompression, Format: "JSON", Keep: site.DefaultLogDays,
		Errors: r.Errors != nil, RoutingAccess: accessOf(r),
	}
	for _, x := range r.Redirects {
		d.Rules = append(d.Rules, RoutingRule{"Redirect", x.From, x.To, strconv.Itoa(x.Code)})
	}
	for _, x := range r.Rewrites {
		d.Rules = append(d.Rules, RoutingRule{Type: "Rewrite", Path: x.From, Dest: x.To})
	}
	for _, h := range r.Headers {
		on := "Response"
		if h.On == "request" {
			on = "Request"
		}
		d.Headers = append(d.Headers, RoutingHeader{on, h.Name, h.Value})
	}
	switch r.Compression {
	case "gzip":
		d.Compression = "gzip"
	case "zstd":
		d.Compression = bothCompressions
	}
	if r.MaxBody > 0 {
		d.Limit = &r.MaxBody
	}
	if r.Logs != nil {
		d.Access, d.Keep = true, r.Logs.Days
		if r.Logs.Format == "console" {
			d.Format = "Console"
		}
	}
	return d
}

// RoutingError names the place to correct: one row of a list, or one field.
// Its text is for the terminal. It never repeats a value.
type RoutingError struct {
	Code, Area, Field string
	Row               *int
	// Command comes with upgrade_required.
	Command string
}

func (e *RoutingError) Error() string {
	text := map[string]string{
		"rule_health":       "this rule covers the health path of the site",
		"rule_overlap":      "two rules cover the same path",
		"rule_loop":         "the rules lead in a circle",
		"not_connected":     "this setting comes later and keeps its default",
		"routing_too_large": "the routing settings are too large",
		"page_outdated":     "this page is older than the server; reload it",
		"names_required":    "nobody has a name and a password for this site; add one under Settings → Security, or choose another version",
		"password_missing":  "this name needs a password",
		"https_required":    "this needs HTTPS for every visitor",
		"upgrade_required":  "this setting needs a newer inventory; run " + e.Command + " first",
	}[e.Code]
	if text == "" {
		text = "this value is not allowed"
	}
	if e.Row != nil {
		text = fmt.Sprintf("%s %d: %s", e.Area, *e.Row+1, text)
	} else if e.Field != "" {
		text = e.Field + ": " + text
	}
	return text
}

func wrongField(code, field string) *RoutingError { return &RoutingError{Code: code, Field: field} }
func wrongRow(code, area string, row int, field string) *RoutingError {
	return &RoutingError{Code: code, Area: area, Field: field, Row: &row}
}

// ParseRoutingDocument reads a document of the dashboard. It checks its form
// only, because a saved draft can be older than the site around it. A field
// that is left out has its default. An unknown one is refused.
func ParseRoutingDocument(raw []byte, kind string) (RoutingDocument, error) {
	d := RoutingOf(nil, 0, kind)
	if len(raw) > site.MaxRouting {
		return d, &RoutingError{Code: "routing_too_large"}
	}
	in := json.NewDecoder(bytes.NewReader(raw))
	in.DisallowUnknownFields()
	if !validEscapes(raw) || in.Decode(&d) != nil {
		return d, &RoutingError{Code: "invalid"}
	}
	if _, err := in.Token(); err != io.EOF || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return d, &RoutingError{Code: "invalid"}
	}
	if d.Rules == nil {
		d.Rules = []RoutingRule{}
	}
	if d.Headers == nil {
		d.Headers = []RoutingHeader{}
	}
	d.fill()
	return d, nil
}

// Settings checks every value for a site and returns what it keeps, with the
// code for further names. The checks of the settings themselves are in
// site.Routing. This only finds the row to point at.
func (d RoutingDocument) Settings(kind, health string) (*site.Routing, int, error) {
	usual := RoutingOf(nil, 0, kind)
	for _, f := range []struct {
		name string
		same bool
	}{
		{"index", d.Index == usual.Index}, {"version", d.Version == usual.Version}, {"connect", d.Connect == usual.Connect},
		{"read", d.Read == 0}, {"write", d.Write == 0}, {"wait", d.Wait == 0}, {"stream", d.Stream == usual.Stream},
		{"buffer", d.Buffer == usual.Buffer}, {"preserve", d.Preserve == usual.Preserve},
	} {
		if !f.same {
			return nil, 0, wrongField("not_connected", f.name)
		}
	}
	code, ok := redirectCode(d.Redirect)
	if !ok {
		return nil, 0, wrongField("invalid", "redirect")
	}
	r := site.Routing{Format: site.RoutingFormat, HTTP: !d.HTTPS, RealIP: d.RealIP, ForwardedServer: d.Forward}
	switch d.Compression {
	case noCompression:
	case "gzip":
		r.Compression = "gzip"
	case bothCompressions:
		r.Compression = "zstd"
	default:
		return nil, 0, wrongField("invalid", "compression")
	}
	if d.Limit != nil {
		if r.MaxBody = *d.Limit; r.MaxBody < 1 || r.Validate() != nil {
			return nil, 0, wrongField("invalid", "limit")
		}
	}
	// The format and the days are kept in the draft with the log turned off,
	// and must be right then too.
	logs := site.Routing{Format: site.RoutingFormat, Logs: &site.AccessLog{Format: strings.ToLower(d.Format), Days: site.DefaultLogDays}}
	if d.Format != "JSON" && d.Format != "Console" {
		return nil, 0, wrongField("invalid", "format")
	}
	if logs.Logs.Days = d.Keep; logs.Validate() != nil {
		return nil, 0, wrongField("invalid", "keep")
	}
	if d.Access {
		r.Logs = logs.Logs
	}
	if err := d.addRules(&r, health); err != nil {
		return nil, 0, err
	}
	if err := d.addHeaders(&r); err != nil {
		return nil, 0, err
	}
	if err := d.addAccess(&r); err != nil {
		return nil, 0, err
	}
	if _, err := r.Document(); err != nil {
		return nil, 0, &RoutingError{Code: "invalid"}
	}
	r = r.Current()
	return &r, code, nil
}

func redirectCode(text string) (int, bool) {
	code, err := strconv.Atoi(text)
	return code, err == nil && strconv.Itoa(code) == text && slices.Contains([]int{301, 302, 307, 308}, code)
}

// anywhere is a destination that no rule can cover.
const anywhere = "/"

func validRules(rows ...site.Rewrite) bool {
	return site.Routing{Format: site.RoutingFormat, Rewrites: rows}.Validate() == nil
}

func coversHealth(health string, rows ...site.Rewrite) bool {
	return (&site.Routing{Rewrites: rows}).Covers(health)
}

// status reads the code of a redirect. A field that is wrong is named.
func (x RoutingRule) status() (code int, field string) {
	ok := x.Code == ""
	switch x.Type {
	case "Redirect":
		code, ok = redirectCode(x.Code)
	case "Rewrite":
	default:
		return 0, "type"
	}
	if !ok {
		return 0, "code"
	}
	return code, ""
}

func (d RoutingDocument) addRules(r *site.Routing, health string) error {
	if len(d.Rules) > site.MaxRules {
		return &RoutingError{Code: "invalid", Area: "rules"}
	}
	var all []site.Rewrite
	right := true
	for _, x := range d.Rules {
		code, field := x.status()
		right = right && field == ""
		all = append(all, site.Rewrite{From: x.Path, To: x.Dest})
		if x.Type == "Redirect" {
			r.Redirects = append(r.Redirects, site.Redirect{From: x.Path, To: x.Dest, Code: code})
		} else {
			r.Rewrites = append(r.Rewrites, site.Rewrite{From: x.Path, To: x.Dest})
		}
	}
	// The list is checked once. Only a wrong one is searched for its first
	// wrong row.
	if right && validRules(all...) && !coversHealth(health, all...) {
		return nil
	}
	return d.wrongRule(all, health)
}

func (d RoutingDocument) wrongRule(all []site.Rewrite, health string) error {
	var err error = &RoutingError{Code: "invalid", Area: "rules"}
	end := len(all)
	var paths []site.Rewrite
	for i, x := range all {
		paths = append(paths, site.Rewrite{From: x.From, To: anywhere})
		if code, field := d.Rules[i].wrong(paths, health); field != "" {
			err, end = wrongRow(code, "rules", i, field), i
			break
		}
	}
	// Each row before that one is right by itself, so only a circle can be
	// wrong there. The row that closes it is the one to correct.
	if i := sort.Search(end, func(i int) bool { return !validRules(all[:i+1]...) }); i < end {
		return wrongRow("rule_loop", "rules", i, "dest")
	}
	return err
}

// wrong checks a rule, whose path is the last one, against the paths before it.
func (x RoutingRule) wrong(paths []site.Rewrite, health string) (code, field string) {
	path := paths[len(paths)-1]
	if _, field = x.status(); field != "" {
		return "invalid", field
	}
	if !validRules(path) {
		return "invalid", "path"
	}
	// Two sources, because a destination may be the same as one of them.
	if !validRules(site.Rewrite{From: "/a", To: x.Dest}) && !validRules(site.Rewrite{From: "/b", To: x.Dest}) {
		return "invalid", "dest"
	}
	if coversHealth(health, path) {
		return "rule_health", "path"
	}
	if !validRules(paths...) {
		return "rule_overlap", "path"
	}
	return "", ""
}

func (d RoutingDocument) addHeaders(r *site.Routing) error {
	const area = "headers"
	if len(d.Headers) > site.MaxHeaders {
		return &RoutingError{Code: "invalid", Area: area}
	}
	for i, x := range d.Headers {
		h := site.Header{On: strings.ToLower(x.Type), Name: x.Name, Value: x.Value}
		if x.Type != "Request" && x.Type != "Response" {
			return wrongRow("invalid", area, i, "type")
		}
		plain := h
		plain.Value = "x"
		if (site.Routing{Format: site.RoutingFormat, Headers: []site.Header{plain}}).Validate() != nil {
			return wrongRow("invalid", area, i, "name")
		}
		if (site.Routing{Format: site.RoutingFormat, Headers: []site.Header{h}}).Validate() != nil {
			return wrongRow("invalid", area, i, "value")
		}
		// What is left is a header that is there twice.
		if r.Headers = append(r.Headers, h); r.Validate() != nil {
			return wrongRow("invalid", area, i, "name")
		}
	}
	return nil
}

// Same reports whether two documents lead to the same configuration. The order
// of a redirect and a rewrite has no meaning, because no two rules overlap.
func (d RoutingDocument) Same(other RoutingDocument) bool { return len(RoutingChanges(d, other)) == 0 }

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// RoutingChanges lists in plain words what differs. A review, the history and
// the terminal show it.
func RoutingChanges(before, after RoutingDocument) []string {
	out := []string{}
	field := func(name, from, to string) {
		if from != to {
			out = append(out, name+": "+from+" → "+to)
		}
	}
	limit := func(n *int) string {
		if n == nil {
			return "no limit"
		}
		return strconv.Itoa(*n) + " MB"
	}
	logs := func(d RoutingDocument) string {
		if !d.Access {
			return "off"
		}
		return fmt.Sprintf("%s, %d days", d.Format, d.Keep)
	}
	field("Force HTTPS", onOff(before.HTTPS), onOff(after.HTTPS))
	field("Redirect code of further names", before.Redirect, after.Redirect)
	rule := func(r RoutingRule) (string, string) {
		to := r.Dest
		if r.Code != "" {
			to += " (" + r.Code + ")"
		}
		return strings.ToLower(r.Type) + " " + r.Path, to
	}
	out = append(out, listChanges(before.Rules, after.Rules, rule)...)
	out = append(out, listChanges(before.Headers, after.Headers, func(h RoutingHeader) (string, string) {
		return strings.ToLower(h.Type) + " header " + h.Name, h.Value
	})...)
	field("X-Real-IP", onOff(before.RealIP), onOff(after.RealIP))
	field("X-Forwarded-Server", onOff(before.Forward), onOff(after.Forward))
	field("Compression", before.Compression, after.Compression)
	field("Largest request", limit(before.Limit), limit(after.Limit))
	field("Access logs", logs(before), logs(after))
	more := accessChanges(before, after, field)
	return append(out, more...)
}

func listChanges[T any](before, after []T, words func(T) (name, value string)) []string {
	var out []string
	find := func(rows []T, name string) (string, bool) {
		for _, row := range rows {
			if n, value := words(row); strings.EqualFold(n, name) {
				return value, true
			}
		}
		return "", false
	}
	for _, row := range before {
		if name, _ := words(row); !found(find(after, name)) {
			out = append(out, "Removed "+name)
		}
	}
	for _, row := range after {
		name, value := words(row)
		old, there := find(before, name)
		switch {
		case !there:
			out = append(out, "Added "+name+" → "+value)
		case old != value:
			out = append(out, "Changed "+name+": "+old+" → "+value)
		}
	}
	return out
}

func found(_ string, ok bool) bool { return ok }

// RoutingLabel is one line for a version in the history.
func RoutingLabel(changes []string) string {
	switch len(changes) {
	case 0:
		return "No difference"
	case 1:
		return changes[0]
	}
	return fmt.Sprintf("%s, and %d more", changes[0], len(changes)-1)
}

// RoutingState is everything the Routing tab reads. Lines are the Caddyfile
// for reading, as the tab copies it.
type RoutingState struct {
	// Active is the number of the version in use, or zero without one.
	Active   int64           `json:"active"`
	Document RoutingDocument `json:"document"`
	Lines    []string        `json:"lines"`
	Draft    RoutingDraft    `json:"draft"`
	// Names are the further names of the site. They change under Domains.
	Names   []RoutingName    `json:"names"`
	Managed RoutingFacts     `json:"managed"`
	History []RoutingVersion `json:"history"`
	// Upgrade is the command to run before anything can be saved here.
	Refusal string `json:"refusal,omitempty"`
	Upgrade string `json:"upgrade,omitempty"`
	// SettingsUpgrade is the command to run before the settings of v0.4.7 can be
	// saved, when everything else already can.
	SettingsUpgrade string `json:"settingsUpgrade,omitempty"`
}

// RoutingDraft has a document only when there is something to continue. The
// next save must send its number, also after the draft was discarded.
type RoutingDraft struct {
	Number   int64            `json:"number"`
	Saved    string           `json:"savedAt,omitempty"`
	Document *RoutingDocument `json:"document,omitempty"`
	Lines    []string         `json:"lines,omitempty"`
	Changes  []string         `json:"changes"`
	// Error is why a draft that was saved before can no longer be applied.
	Error *RoutingProblem `json:"error,omitempty"`
}

type RoutingProblem struct {
	Code  string `json:"code"`
	Area  string `json:"area,omitempty"`
	Row   *int   `json:"row,omitempty"`
	Field string `json:"field,omitempty"`
	// Command comes with upgrade_required.
	Command string `json:"command,omitempty"`
}

func (e *RoutingError) Problem() *RoutingProblem {
	return &RoutingProblem{e.Code, e.Area, e.Row, e.Field, e.Command}
}

// describe adds the place to the answer that refuses a draft.
func (p *RoutingProblem) describe(body map[string]any) {
	if p == nil {
		return
	}
	if p.Area != "" {
		body["area"] = p.Area
	}
	if p.Row != nil {
		body["row"] = *p.Row
	}
	if p.Field != "" {
		body["field"] = p.Field
	}
	if p.Command != "" {
		body["command"] = p.Command
	}
}

// ProblemOf returns the place to correct, or nil for any other error.
func ProblemOf(err error) *RoutingProblem {
	var wrong *RoutingError
	if !errors.As(err, &wrong) {
		return nil
	}
	return wrong.Problem()
}

type RoutingName struct {
	Name   string `json:"name"`
	Serves bool   `json:"serves"`
}

// RoutingFacts are decided elsewhere and shown for reading.
type RoutingFacts struct {
	Domain string `json:"domain"`
	Type   string `json:"type"`
	Port   int    `json:"port,omitempty"`
	Health string `json:"healthPath"`
	// Online is false for a site that visitors cannot reach. Its settings
	// start when it goes online.
	Online bool `json:"online"`
	// KeepHost is only there for a proxy with a version online. It changes under
	// the runtime settings, as a new version.
	KeepHost *bool `json:"keepHost,omitempty"`
}

type RoutingVersion struct {
	Number  int64  `json:"number"`
	Applied string `json:"appliedAt"`
	Label   string `json:"label"`
	Active  bool   `json:"active"`
}

// RoutingVersionDetail is one version to look at or to load as the draft.
type RoutingVersionDetail struct {
	RoutingVersion
	Document RoutingDocument `json:"document"`
	Lines    []string        `json:"lines"`
	// Changes lead from the settings in use to this version.
	Changes []string `json:"changes"`
}

// RoutingSave is one save of the draft. Number is the draft it replaces.
type RoutingSave struct {
	Number   int64           `json:"number"`
	Document json.RawMessage `json:"document"`
}

// maxRoutingBody leaves room for the number around the largest document.
const maxRoutingBody = site.MaxRouting + 128

// ParseRoutingSave checks the envelope. The agent knows the site, so it checks
// the document.
func ParseRoutingSave(raw []byte) (RoutingSave, string) {
	var in RoutingSave
	if len(raw) > maxRoutingBody {
		return in, "routing_too_large"
	}
	f := exactFields(raw, maxRoutingBody, &in)
	if len(f) != 2 || !f["number"] || !f["document"] || in.Number < 0 || in.Number > 1<<53 {
		return in, "invalid"
	}
	if len(in.Document) > site.MaxRouting {
		return in, "routing_too_large"
	}
	return in, ""
}
