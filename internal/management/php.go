// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

// Reasons why the settings of PHP cannot be changed here.
const (
	PHPSetByImage       = "image"
	PHPUpgradeNeeded    = "upgrade_required"
	PHPNotYetOnline     = "deployment_required"
	phpUpgradeCommand   = "keelstead inventory upgrade --to=34"
	phpDirectiveList    = "list"
	phpWholeSite        = "/"
	bytesInRoutingLimit = 1_000_000
)

// PHPModel is the form for the settings of PHP. All memory is in MiB. With the
// reason PHPSetByImage or PHPNotYetOnline there are no rows. RouteLimit is the
// largest request that the route RoutePath lets through, in bytes, and null if
// it has no limit.
type PHPModel struct {
	Rows           map[string]PHPRow `json:"rows,omitempty"`
	Allowed        []site.PHPRow     `json:"allowed,omitempty"`
	ServerMemory   int64             `json:"serverMemory"`
	OpcacheMemory  int64             `json:"opcacheMemory"`
	TmpMemory      int64             `json:"tmpMemory"`
	SiteMemory     int64             `json:"siteMemory"`
	RoutePath      string            `json:"routePath"`
	RouteLimit     *int64            `json:"routeLimitBytes"`
	Reason         string            `json:"reason,omitempty"`
	UpgradeCommand string            `json:"upgradeCommand,omitempty"`
}

// PHPRow is one field: what it accepts, and Active, what the version online has.
type PHPRow struct {
	site.PHPRow
	Active   any    `json:"active"`
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// PHPFor describes the version online of a PHP site with this memory limit.
// Ready says that the inventory can save settings.
func PHPFor(s site.Site, ready bool) (*PHPModel, error) {
	m := &PHPModel{ServerMemory: site.PHPServerMemory, OpcacheMemory: site.PHPOpcacheMemory, TmpMemory: site.PHPTmpMemory,
		SiteMemory: s.MemoryLimit(), RoutePath: phpWholeSite}
	if s.Route != nil && s.Route.Rules != nil && s.Route.Rules.MaxBody > 0 {
		limit := int64(s.Route.Rules.MaxBody) * bytesInRoutingLimit
		m.RouteLimit = &limit
	}
	files := s.Active.FromFiles()
	switch {
	case s.Revision > 0 && !files:
		m.Reason = PHPSetByImage
		return m, nil
	case s.Revision == 0:
		m.Reason = PHPNotYetOnline
		return m, nil
	case !ready:
		m.Reason, m.UpgradeCommand = PHPUpgradeNeeded, phpUpgradeCommand
	}
	v, err := s.Active.PHP()
	if err != nil {
		return nil, err
	}
	m.Allowed, m.Rows = site.AllowedDirectives(), map[string]PHPRow{}
	values := map[string]any{"threads": v.Threads, "scriptMemory": v.ScriptMemory, "executionTime": v.ExecutionTime, "inputTime": v.InputTime,
		"inputVars": v.InputVars, "uploadLimit": v.UploadLimit, "postLimit": v.PostLimit, "opcache": v.OPcache, "directives": v.Directives}
	for _, row := range append(site.PHPRows(), site.PHPRow{Name: "opcache", Kind: "switch"}, site.PHPRow{Name: "directives", Kind: phpDirectiveList}) {
		m.Rows[row.Name] = PHPRow{PHPRow: row, Active: values[row.Name], Editable: ready, Reason: m.Reason}
	}
	return m, nil
}

// PHPReview compares two versions. Memory is what Next needs if every thread
// uses its limit, and Limit what the site has then, both in MiB. More than the
// limit is a warning.
type PHPReview struct {
	Current site.PHPSettings `json:"current"`
	Next    site.PHPSettings `json:"next"`
	Memory  int64            `json:"memoryMiB"`
	Limit   int64            `json:"limitMiB"`
}

var phpFields = []string{"threads", "scriptMemory", "executionTime", "inputTime", "inputVars", "uploadLimit", "postLimit", "opcache", "directives"}

// selectedPHP reads all settings as strictly as every other body. A form that
// leaves one out would silently reset it.
func selectedPHP(raw []byte, in *Selection) bool {
	var wire struct {
		PHP json.RawMessage `json:"php"`
	}
	var list struct {
		Directives []json.RawMessage `json:"directives"`
	}
	var v site.PHPSettings
	if json.Unmarshal(raw, &wire) != nil || json.Unmarshal(wire.PHP, &list) != nil {
		return false
	}
	f := exactFields(wire.PHP, len(raw), &v)
	if len(f) != len(phpFields) || slices.ContainsFunc(phpFields, func(name string) bool { return !f[name] }) {
		return false
	}
	for _, raw := range list.Directives {
		var d site.Directive
		if k := exactFields(raw, len(raw), &d); len(k) != 2 || !k["name"] || !k["value"] {
			return false
		}
	}
	in.PHP = &v
	return v.Valid() == nil
}
