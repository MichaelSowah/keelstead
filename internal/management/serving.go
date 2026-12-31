// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"fmt"

	"github.com/keelstead/keelstead/internal/site"
)

// Serving is where a version answers and its limits, in MiB and seconds. A
// value is left out if nobody wrote it down or the type of site has none.
type Serving struct {
	Port   int    `json:"port,omitempty"`
	Health string `json:"healthPath,omitempty"`
	Memory int64  `json:"memory,omitempty"`
	Grace  int    `json:"grace,omitempty"`
}

// Limits are what the container of an earlier version ran with.
type Limits struct {
	Memory int64 `json:"memory,omitempty"`
	Grace  int   `json:"grace,omitempty"`
}

func ServingOf(v site.Serving) *Serving {
	return &Serving{Port: v.Port, Health: v.Health, Memory: v.MemoryMiB, Grace: v.GraceSeconds}
}

// Limit is one runtime setting: what the running version has, and what the
// next one gets. Active is null while nothing runs or nobody knows. Reason
// tells why it cannot be changed here: "fixed" by the type of site, or
// "upgrade_required".
type Limit struct {
	Active   any    `json:"active"`
	Saved    any    `json:"saved"`
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

// RuntimeSettings has only the values this type of site knows. Workers and
// Scheduler restart with the site and get the same memory. Free is in MiB,
// and null if it could not be read.
type RuntimeSettings struct {
	Port      *Limit `json:"port,omitempty"`
	Health    *Limit `json:"healthPath,omitempty"`
	Memory    *Limit `json:"memory,omitempty"`
	Grace     *Limit `json:"grace,omitempty"`
	Workers   int    `json:"workers"`
	Scheduler bool   `json:"scheduler"`
	Free      *int64 `json:"free"`
	// PHP is there for every PHP site.
	PHP *PHPModel `json:"php,omitempty"`
	// Static is there for a static site with a version online.
	Static *StaticModel `json:"static,omitempty"`
	// Proxy is there for a reverse proxy with a version online.
	Proxy *ProxySettings `json:"proxy,omitempty"`
	// Image is there for every Docker site.
	Image *ImageModel `json:"image,omitempty"`
	// WordPress is the mode of a site that runs it. Its panel is read by itself.
	WordPress string `json:"wordpress,omitempty"`
}

// Failure is why a new version did not go online: where it did not answer,
// which folder it needs, or how much memory was missing, in MiB.
type Failure struct {
	Port   int    `json:"port,omitempty"`
	Health string `json:"healthPath,omitempty"`
	Status int    `json:"status,omitempty"` // What the page answered instead of 200.
	// Folder is the path that the image or its program needs.
	Folder string `json:"folder,omitempty"`
	Needed int64  `json:"needed,omitempty"`
	Free   *int64 `json:"free,omitempty"`
}

// HasFailure reports a code that Failure says more about.
func HasFailure(code string) bool { return code == "readiness_failed" || NamesFolder(code) }

const capacityResult = "capacity: %d MiB needed, %d MiB free"

// CapacityResult is the result text of a job that found too little memory.
func CapacityResult(needed, free int64) string { return fmt.Sprintf(capacityResult, needed, free) }

// ParseCapacity reads the two numbers back, or returns nil.
func ParseCapacity(result string) *Failure {
	var needed, free int64
	if _, err := fmt.Sscanf(result, capacityResult, &needed, &free); err != nil || needed <= 0 || free < 0 || CapacityResult(needed, free) != result {
		return nil
	}
	return &Failure{Needed: needed, Free: &free}
}
