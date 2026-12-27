// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"cmp"
	"errors"
)

// Serving is where one version answers and what its container was given. A
// value is empty if nobody wrote it down. The port is the one inside the
// container, not the one on this server.
type Serving struct {
	Port         int    `json:",omitzero"`
	Health       string `json:",omitzero"`
	MemoryMiB    int64  `json:",omitzero"`
	GraceSeconds int    `json:",omitzero"`
}

const (
	defaultMemory = 256
	defaultGrace  = 15
	maxGrace      = 60
)

var (
	ServingUpgrade = errors.New("this choice requires inventory schema 31; run keelstead inventory upgrade --to=31 first")
	ErrGrace       = errors.New("the grace period requires 1 to 60 seconds for container sites")
	ErrPort        = errors.New("the port must be between 1 and 65535, without 10000 to 19999")
)

// As is the site with the port, health path and memory of one of its versions.
// A version without a record has those of the site.
func (s Site) As(c Candidate) Site {
	s.Port = cmp.Or(c.Serving.Port, s.Port)
	s.Health = cmp.Or(c.Serving.Health, s.Health)
	if c.Serving.MemoryMiB != 0 {
		s.MemoryMiB = c.Serving.MemoryMiB
	}
	if s.MemoryMiB == defaultMemory {
		s.MemoryMiB = 0
	}
	return s
}

// Serve completes what a new version was given with the values of the site.
func (s Site) Serve(v Serving) Serving {
	v.Health = cmp.Or(v.Health, s.Health)
	if s.Container() {
		v.Port = cmp.Or(v.Port, s.Port)
		v.MemoryMiB = cmp.Or(v.MemoryMiB, s.MemoryLimit())
		v.GraceSeconds = cmp.Or(v.GraceSeconds, s.GraceLimit())
	}
	return v
}

// Moves reports whether a version answers elsewhere than the site does now.
func (s Site) Moves(v Serving) bool {
	return v.Port != 0 && v.Port != s.Port || v.Health != "" && v.Health != s.Health
}

// GraceLimit is what the next version of the site gets.
func (s Site) GraceLimit() int { return cmp.Or(s.GraceSeconds, defaultGrace) }

// Grace is how long the container of this version may finish its requests. A
// version from before inventory 31 has the time every container had then.
func (c Candidate) Grace() int { return cmp.Or(c.Serving.GraceSeconds, defaultGrace) }

// ValidateServing checks only the values that are given.
func (s Site) ValidateServing(v Serving) error {
	if v.Port != 0 && v.Port != s.Port {
		// The range belongs to upstreams on this server.
		if !s.Container() || v.Port < 1 || v.Port > 65535 || v.Port >= 10000 && v.Port <= 19999 {
			return InField("port", ErrPort)
		}
	}
	if v.Health != "" {
		if s.Type == "static" && v.Health != s.Health {
			return InField("healthPath", errors.New("a static site has a fixed readiness path"))
		}
		if err := validateHealth(v.Health); err != nil {
			return InField("healthPath", err)
		}
	}
	if v.MemoryMiB != 0 {
		if err := s.ValidateMemory(v.MemoryMiB); err != nil {
			return InField("memoryMiB", err)
		}
	}
	if v.GraceSeconds != 0 && (!s.Container() || v.GraceSeconds < 1 || v.GraceSeconds > maxGrace) {
		return InField("graceSeconds", ErrGrace)
	}
	return nil
}
