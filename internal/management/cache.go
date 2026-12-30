// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

const (
	// SaveCache changes how long browsers keep files, and the clear command.
	SaveCache = "cache-save"
	// CacheRead reads the screen Cache policy.
	CacheRead = "cache"
	// CachePurge runs the clear command at once, like a cron job. It is not in
	// the queue, and has nothing to do with deleting a site for good.
	CachePurge = "cache_purge"
)

// The engines of the screen. Application means that the site has a cache of its
// own, which the clear command empties.
const (
	NoCacheEngine  = "Disabled"
	AppCacheEngine = "Application"
)

// PurgeJob is the ID under which the runs of the clear command of a site are
// kept, beside those of its cron jobs.
func PurgeJob(siteID string) string {
	id, err := uuid.Parse(siteID)
	if err != nil {
		return ""
	}
	return uuid.NewSHA1(id, []byte("cache")).String()
}

// CacheChange is what the screen Cache policy saves, whole. State is what it
// read. Command is only there with the engine Application.
type CacheChange struct {
	State    string        `json:"state"`
	Engine   string        `json:"engine"`
	Lifetime string        `json:"lifetime"`
	Excluded []string      `json:"excluded"`
	Command  *site.Command `json:"command,omitempty"`
}

// parseCache names the field that is wrong, if only its value is. The review
// checks the paths and the words of the command.
func parseCache(preview bool, raw []byte) (in Confirmation, field string, ok bool) {
	f := exactFields(raw, MaxSetup, &in)
	take := func(name string) bool { found := f[name]; delete(f, name); return found }
	if f == nil || !take("cache") {
		return in, "", false
	}
	if !preview && (!take("expectedRevision") || in.Expected < 0 || !take("planDigest") || !PlanHash.MatchString(in.Plan)) || len(f) != 0 {
		return in, "", false
	}
	var body struct{ Cache json.RawMessage }
	var wire struct{ Command json.RawMessage }
	var c CacheChange
	if json.Unmarshal(raw, &body) != nil {
		return in, "", false
	}
	got := exactFields(body.Cache, MaxSetup, &c)
	want := []string{"state", "engine", "lifetime", "excluded"}
	if got["command"] {
		want = append(want, "command")
		var command site.Command
		if json.Unmarshal(body.Cache, &wire) != nil || !hasExactly(exactFields(wire.Command, MaxSetup, &command), "text", "limit") {
			return in, "", false
		}
	}
	if !hasExactly(got, want...) || !PlanHash.MatchString(c.State) {
		return in, "", false
	}
	in.Cache = &c
	_, known := savedAs(lifetimes, c.Lifetime)
	switch {
	case c.Engine != NoCacheEngine && c.Engine != AppCacheEngine:
		return in, "engine", false
	case !known && c.Lifetime != noAssetCache:
		return in, "lifetime", false
	case (c.Engine == AppCacheEngine) != (c.Command != nil):
		return in, "command", false
	}
	return in, "", true
}

// Change puts the lifetime and the paths into a document.
func (c CacheChange) Change(d *RoutingDocument) {
	d.AssetCache, d.AssetExcept = c.Lifetime, slices.Clone(c.Excluded)
	d.fill()
}

// CacheState is everything the screen Cache policy reads.
type CacheState struct {
	State string       `json:"state"`
	Saved CacheSetting `json:"saved"`
	// Suggested is a clear command for this kind of application, or empty.
	Suggested string `json:"suggested,omitempty"`
	Container bool   `json:"container"`
	Staging   bool   `json:"staging"`
	// Approved is false after a restore, until somebody saves the command.
	Approved bool `json:"approved"`
	// JobID is for POST cron/stop while a purge runs. Run is the last purge.
	JobID   string   `json:"jobId"`
	Run     *CronRun `json:"run"`
	Upgrade string   `json:"upgrade,omitempty"`
}

type CacheSetting struct {
	Engine   string       `json:"engine"`
	Lifetime string       `json:"lifetime"`
	Excluded []string     `json:"excluded"`
	Command  *CommandLine `json:"command"`
}
