// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

type Definition struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Role     string            `json:"role"`
	Template []string          `json:"argv"`
	Fields   map[string]string `json:"fields,omitempty"`
}

func Catalogue() []Definition {
	return []Definition{
		{"laravel-queue-v1", "Laravel queue worker", "worker", []string{"php", "artisan", "queue:work", "[--queue=LIST]"}, map[string]string{"queues": "queue-list"}},
		{"laravel-scheduler-v1", "Laravel scheduler", "scheduler", []string{"php", "artisan", "schedule:work"}, nil},
		{"app-worker-v1", "Generic worker", "worker", []string{"/app/bin/worker", "GROUP"}, nil},
		{"app-scheduler-v1", "Generic scheduler", "scheduler", []string{"/app/bin/scheduler"}, nil},
	}
}

func ResolveDefinition(role, id, group, queues string) []string {
	if role == "worker" && !site.ValidGroup(group) || role == "scheduler" && group != "" {
		return nil
	}
	for _, d := range Catalogue() {
		if d.ID != id || d.Role != role || queues != "" && d.Fields == nil {
			continue
		}
		args := d.Template
		switch id {
		case "app-worker-v1":
			args[1] = group
		case "laravel-queue-v1":
			if queues == "" {
				return args[:3]
			}
			list := strings.Split(queues, ",")
			if len(list) > 4 {
				return nil
			}
			for _, q := range list {
				if !site.ValidGroup(q) {
					return nil
				}
			}
			args[3] = "--queue=" + queues
		}
		return args
	}
	return nil
}

// Identify the definition without disclosing stored arguments, including queue names.
func DefinitionID(p site.Process) string {
	for _, d := range Catalogue() {
		if d.Role != p.Role {
			continue
		}
		q := ""
		if d.ID == "laravel-queue-v1" && len(p.Args) == 4 {
			q = strings.TrimPrefix(p.Args[3], "--queue=")
		}
		if args := ResolveDefinition(d.Role, d.ID, p.Group, q); args != nil && slices.Equal(args, p.Args) {
			return d.ID
		}
	}
	return ""
}

type ProcessSlot struct {
	Slot  int    `json:"slot"`
	State string `json:"state"`
}
type ProcessGroup struct {
	Group      string        `json:"group"`
	Definition string        `json:"definitionId"`
	Drain      int           `json:"drainSeconds"`
	Saved      int           `json:"savedReplicas,omitempty"`
	Desired    int           `json:"desired"`
	Running    int           `json:"running"`
	Unknown    int           `json:"unknown"`
	Draining   int           `json:"draining"`
	State      string        `json:"state"`
	Slots      []ProcessSlot `json:"slots,omitempty"`
}
type Processes struct {
	Definitions []Definition   `json:"definitions"`
	Groups      []ProcessGroup `json:"groups"`
	Total       int            `json:"total"`
	Scheduler   ProcessGroup   `json:"scheduler"`
	Owner       string         `json:"owner"`
	Blocker     string         `json:"blocker,omitempty"`
	Eligible    bool           `json:"eligible"`
	Stopped     bool           `json:"stopped"`
}
