// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"slices"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// ProxyChange changes the running version of a reverse proxy. What is left out
// stays as it is. Address is one of those that DNS gives for the upstream now.
type ProxyChange struct {
	Upstream string `json:"upstream,omitempty"`
	Address  string `json:"address,omitempty"`
	Health   string `json:"healthPath,omitempty"`
	KeepHost *bool  `json:"keepHost,omitempty"`
	Follow   *bool  `json:"follow,omitempty"`
	// Label is the operator's name for a new version.
	Label string `json:"label,omitempty"`
}

// OnlyFollow says that the version online can stay.
func (c ProxyChange) OnlyFollow() bool {
	return c.Follow != nil && c.Upstream == "" && c.Address == "" && c.Health == "" && c.KeepHost == nil
}

// selectedProxy leaves the rules on addresses to the host, which can say what is
// wrong with one.
func selectedProxy(raw []byte, in *Selection) bool {
	var wire struct {
		Proxy json.RawMessage `json:"proxy"`
	}
	var v ProxyChange
	if json.Unmarshal(raw, &wire) != nil {
		return false
	}
	f := exactFields(wire.Proxy, len(raw), &v)
	in.Proxy = &v
	for name := range f {
		if !slices.Contains([]string{"upstream", "address", "healthPath", "keepHost", "follow", "label"}, name) {
			return false
		}
	}
	return len(f) > 0 && f["upstream"] == (v.Upstream != "") && f["address"] == (v.Address != "") && f["healthPath"] == (v.Health != "") &&
		(!f["label"] || v.Label != "" && site.ValidLabel(v.Label)) &&
		len(v.Upstream) <= maxUpstream && len(v.Address) <= 60 && len(v.Health) <= maxHealthPath
}

const maxUpstream = 300

// validProxy checks the form of a reverse proxy. The host asks DNS, and knows
// what this server uses itself.
func (s Setup) validProxy() SetupError {
	rest := s
	rest.Type, rest.Access, rest.Domain, rest.Health, rest.Upstream, rest.Shown, rest.KeepHost, rest.Follow, rest.Daily = "", "", "", "", "", "", nil, false, ""
	if !reflect.DeepEqual(rest, Setup{}) || s.Spec().Validate() != nil || !s.validAddress() || s.Daily != "" && !dailyTime(s.Daily) {
		return badSetup
	}
	if _, err := netip.ParseAddrPort(s.Shown); s.Shown != "" && err != nil {
		return badSetup
	}
	if s.Upstream == "" || len(s.Upstream) > maxUpstream {
		return SetupError{Code: string(site.OriginInvalid), Field: FieldUpstream}
	}
	return SetupError{}
}

// FieldUpstream names the address of a service in a refusal.
const FieldUpstream = "upstream"

// ProxyTarget is where one version of a reverse proxy sends visitors.
type ProxyTarget struct {
	Upstream string `json:"upstream"`
	// Address is the pinned one, with its port.
	Address string `json:"address"`
	Health  string `json:"healthPath"`
	// KeepHost sends the domain of the visitor, and not the name of the upstream.
	KeepHost bool `json:"keepHost"`
	Follow   bool `json:"follow"`
	// Local is a service on this server, and Private one in a private network.
	Local   bool `json:"local"`
	Private bool `json:"private"`
	// CanFollow is true for a public HTTPS name.
	CanFollow bool `json:"canFollow"`
}

func TargetOf(c site.Candidate, health string, follow bool) ProxyTarget {
	o := c.Origin
	return ProxyTarget{o.URL, o.Address, health, c.Host == site.SendsVisitor, follow && o.CanFollow(), o.Local(), o.Private(), o.CanFollow()}
}

// ProxyReview is what a change of a reverse proxy would do.
type ProxyReview struct {
	Current *ProxyTarget `json:"current,omitempty"`
	Next    ProxyTarget  `json:"next"`
	// Version is false if the version online stays, because only the switch for
	// new addresses changes.
	Version bool `json:"newVersion"`
}

// Unfollows says that a change only turns the switch for new addresses off.
func (r *ProxyReview) unfollows() bool { return r != nil && !r.Version && !r.Next.Follow }

// ProxySettings are the runtime settings of a reverse proxy with a version
// online.
type ProxySettings struct {
	ProxyTarget
	// Host is the name of the upstream, for a sentence about it.
	Host string `json:"host"`
	// Editable is false on an inventory that knows none of these settings.
	Editable bool `json:"editable"`
	// Previous is the address before the last change of it, at ChangedAt.
	Previous  string `json:"previousAddress,omitempty"`
	ChangedAt string `json:"changedAt,omitempty"`
	// Found is another address that DNS gives now.
	Found *FoundAddress `json:"found,omitempty"`
}

// FoundAddress waits for the operator, or could not be taken by itself. Problem
// is the code of the reason. Address is empty if DNS gives only what the rules
// refuse.
type FoundAddress struct {
	Host    string `json:"host"`
	Current string `json:"current"`
	Address string `json:"address"`
	Since   string `json:"since"`
	Problem string `json:"problem,omitempty"`
}

// UpstreamCheckAction asks the service at an address before anything is saved.
const UpstreamCheckAction = "upstream_check"

// UpstreamInput is the address in a form. Environment names the site whose
// settings are open, and Domain the one that a new site will have. Only the
// settings of a site can name an Address: one of those that DNS gives for the
// upstream, or the one the site uses now.
type UpstreamInput struct {
	Upstream    string `json:"upstream"`
	Address     string `json:"address,omitempty"`
	Health      string `json:"healthPath,omitempty"`
	KeepHost    *bool  `json:"keepHost,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Environment string `json:"environmentId,omitempty"`
}

func UpstreamBody(raw []byte) (in UpstreamInput, ok bool) {
	f := exactObject(raw, &in)
	for name := range f {
		if !slices.Contains([]string{"upstream", "address", "healthPath", "keepHost", "domain", "environmentId"}, name) {
			return in, false
		}
	}
	if _, err := site.Domain(in.Domain); in.Domain != "" && err != nil || f["environmentId"] && (!backup.ValidID(in.Environment) || in.Domain != "") || in.Address != "" && in.Environment == "" {
		return in, false
	}
	return in, in.Upstream != "" && len(in.Upstream) <= maxUpstream && len(in.Address) <= maxUpstream && len(in.Health) <= maxHealthPath
}

// UpstreamCheck is a destination that the rules allow. Code says why its service
// is not ready, and is empty if the health path answered 200.
type UpstreamCheck struct {
	ProxyTarget
	Host string `json:"host"`
	Code string `json:"code,omitempty"`
	// Status is what the service answered at Path instead of 200.
	Status int    `json:"status,omitempty"`
	Path   string `json:"path,omitempty"`
}
