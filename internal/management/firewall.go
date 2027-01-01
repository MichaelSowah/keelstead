// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"slices"
)

const (
	FirewallRead   = "firewall"
	FirewallChange = "firewall_change"
	FirewallSettle = "firewall_settle"
	ServiceRestart = "service_restart"

	// maxToolBody fits the longest list of open ports.
	maxToolBody = 8192
)

var toolPaths = map[string]string{
	"/api/v1/server/firewall":         FirewallChange,
	"/api/v1/server/firewall/settle":  FirewallSettle,
	"/api/v1/server/services/restart": ServiceRestart,
}

// ToolAction reports a change of the firewall or a restart.
func ToolAction(action string) bool {
	return action == FirewallChange || action == FirewallSettle || action == ServiceRestart
}

// toolRefusals are the refusals of these actions, besides invalid.
var toolRefusals = []string{"firewall_missing", "firewall_other", "firewall_broken", "firewall_name", "firewall_family", "firewall_ipv6", "firewall_exists",
	"firewall_changed", "firewall_ssh", "firewall_waiting", "firewall_gone", "firewall_reconnect", "firewall_units", "firewall_failed",
	"tool_busy", "service_missing", "restart_waited", "restart_failed"}

func ToolRefusal(code string) bool { return slices.Contains(toolRefusals, code) }

// FirewallRule is one line of the page. Only an answer says where it comes from
// and whether the page can change it.
type FirewallRule struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Port     string `json:"port"`
	Protocol string `json:"protocol"`
	Family   string `json:"family"`
	Source   string `json:"source"`
	Action   string `json:"action"`
	Terminal bool   `json:"terminal,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

type FirewallListener struct {
	Name string `json:"name"`
	Port string `json:"port"`
}

// FirewallWait is a change that the server takes back without an answer.
type FirewallWait struct {
	Seconds int `json:"seconds"`
}

// FirewallState is the page. Problem says why UFW cannot be used here. Busy is
// there while a change is still being made, and Failed says how the last one
// ended if it did not work.
type FirewallState struct {
	Enabled   bool               `json:"enabled"`
	SSH       []int              `json:"ssh"`
	Transfer  int                `json:"transfer,omitempty"`
	Listeners []FirewallListener `json:"listeners"`
	Rules     []FirewallRule     `json:"rules"`
	Pending   *FirewallWait      `json:"pending,omitempty"`
	Problem   string             `json:"problem,omitempty"`
	Busy      bool               `json:"busy,omitempty"`
	Failed    string             `json:"failed,omitempty"`
}

// FirewallInput is one change: on, off, add, edit or remove.
type FirewallInput struct {
	Action  string        `json:"action"`
	ID      string        `json:"id,omitempty"`
	Rule    *FirewallRule `json:"rule,omitempty"`
	Allowed []string      `json:"allowed,omitempty"`
}

// RestartServices are the services of Keelstead itself. No other one can be
// restarted here.
var RestartServices = []string{"agent", "api", "sftp"}

// RunningJob is a job that a restart waits for.
type RunningJob struct {
	Operation string `json:"operation"`
	Domain    string `json:"domain"`
}

// proven is what a body carries beside the change. It goes into fields of its
// own, which are cleared after use.
type proven struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

// ParseFirewall reads a change exactly. The rules for its values are in the
// package firewall.
func ParseFirewall(raw []byte) (in FirewallInput, ok bool) {
	in, _, ok = parseFirewall(raw)
	return
}

func parseFirewall(raw []byte) (in FirewallInput, p proven, ok bool) {
	var body struct {
		proven
		Action  string          `json:"action"`
		ID      string          `json:"id"`
		Rule    json.RawMessage `json:"rule"`
		Allowed []string        `json:"allowed"`
	}
	got := exactFields(raw, maxToolBody, &body)
	want := map[string][]string{"on": {"allowed"}, "off": {}, "add": {"rule"}, "edit": {"id", "rule"}, "remove": {"id"}}[body.Action]
	if got == nil || want == nil {
		return in, p, false
	}
	p = body.proven
	in = FirewallInput{Action: body.Action, ID: body.ID, Allowed: body.Allowed}
	if got["rule"] {
		in.Rule = new(FirewallRule)
		fields := exactObject(body.Rule, in.Rule)
		for _, name := range []string{"name", "port", "protocol", "family", "source", "action"} {
			if !fields[name] {
				return in, p, false
			}
		}
		if len(fields) != 6 {
			return in, p, false
		}
	}
	return in, p, onlyFields(got, append(want, "action"))
}

// onlyFields allows the named fields, all of them, and a password and a code.
func onlyFields(got map[string]bool, want []string) bool {
	for name := range got {
		if name != "password" && name != "code" && !slices.Contains(want, name) {
			return false
		}
	}
	return !slices.ContainsFunc(want, func(name string) bool { return !got[name] })
}

func ParseSettle(raw []byte) (keep, ok bool) {
	var in struct {
		Keep bool `json:"keep"`
	}
	got := exactObject(raw, &in)
	return in.Keep, len(got) == 1 && got["keep"]
}

func ParseRestart(raw []byte) (service string, ok bool) {
	service, _, ok = parseRestart(raw)
	return
}

func parseRestart(raw []byte) (string, proven, bool) {
	var in struct {
		proven
		Service string `json:"service"`
	}
	got := exactObject(raw, &in)
	return in.Service, in.proven, !got["password"] && onlyFields(got, []string{"service"}) && slices.Contains(RestartServices, in.Service)
}

// parseTools fills q for a valid request of one of these actions. Password and
// code do not stay in the body.
func parseTools(r *http.Request, q *Request) (mine bool) {
	action, ok := toolPaths[r.URL.Path]
	if !ok {
		return false
	}
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Idempotency-Key")) != 0 {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxToolBody+1))
	defer clear(data)
	if err != nil || len(data) > maxToolBody {
		return true
	}
	var body any
	var p proven
	switch action {
	case FirewallChange:
		body, p, ok = parseFirewall(data)
	case FirewallSettle:
		var keep bool
		keep, ok = ParseSettle(data)
		body = map[string]bool{"keep": keep}
	case ServiceRestart:
		var service string
		service, p, ok = parseRestart(data)
		body = map[string]string{"service": service}
	}
	if !ok || len(p.Password) > 1024 || p.Code != "" && !SixDigits.MatchString(p.Code) {
		return true
	}
	if q.Body, err = json.Marshal(body); err != nil {
		return true
	}
	q.Action, q.Password, q.Code = action, []byte(p.Password), []byte(p.Code)
	return true
}
