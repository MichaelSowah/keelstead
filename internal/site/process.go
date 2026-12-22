// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Process is the desired long-running command for a production role.
// Arguments are public configuration. Secrets belong in site settings.
type Process struct {
	Role              string
	Args              []string
	GraceSeconds      int
	Generation        string
	Enabled, Draining bool
	GroupID           string `json:",omitempty"`
	Group             string `json:",omitempty"`
	Slot              int    `json:",omitempty"`
	Replicas          int    `json:",omitempty"`
	// Siblings are populated from one inventory read. Never accept an
	// unrelated Docker container just because it names a different slot.
	Peers map[string]WorkerIdentity `json:"-"`
	// Physical observations do not change promotion inputs.
	Legacy       bool   `json:"-"`
	ContainerID  string `json:"-"`
	DeploymentID string `json:"-"`
}

const MaxReplicas = 32

type WorkerIdentity struct {
	GroupID, Generation, ContainerID string
	Slot                             int
	Legacy                           bool
}

func (p Process) ContainerName(s Site) string {
	name := "keelstead-" + s.ID + "-" + p.Role
	if p.GroupID != "" && !p.Legacy {
		name += "-" + p.GroupID + "-" + strconv.Itoa(p.Slot)
	}
	return name
}

func ValidGroup(name string) bool {
	if len(name) < 1 || len(name) > 32 || name[0] == '-' || name[len(name)-1] == '-' {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// LaravelScheduler is shared by exact CLI commands and the dashboard preset.
// Wrappers and queue:work retain their own signal and shutdown semantics.
func (p Process) LaravelScheduler() bool {
	return p.Role == "scheduler" && slices.Equal(p.Args, []string{"php", "artisan", "schedule:work"})
}

func (p Process) ValidRole() bool {
	return p.Role == "worker" || p.Role == "scheduler"
}

func (p Process) Validate() error {
	if !p.ValidRole() || p.GraceSeconds < 1 || p.GraceSeconds > 60 || len(p.Args) == 0 || len(p.Args) > 128 || strings.TrimSpace(p.Args[0]) == "" {
		return errors.New("expected a production process command and a drain timeout of 1 to 60 seconds")
	}
	size := 0
	for _, a := range p.Args {
		size += len(a)
		if size > 16384 || strings.ContainsRune(a, 0) || !utf8.ValidString(a) {
			return errors.New("invalid process arguments")
		}
	}
	return nil
}

func (s Site) CanRunProcesses() bool {
	return !s.Recovery && s.EnvironmentName == "production" && s.ApplicationID == s.ID && s.ID != "" && s.Active.ID != "" && s.Revision > 0 && s.Container()
}
