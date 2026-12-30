// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// backupFailed reports that the newest backup of this site alone did not
// succeed, and nothing saved the site since. The history starts with the newest.
// Runs by hand carry the name of the site, scheduled ones its ID. Runs that were
// skipped, stopped or still go on say nothing about it.
func backupFailed(history []Attempt, s site.Site, saved time.Time) bool {
	for _, a := range history {
		if a.Scope != s.ID && a.Scope != s.Domain {
			continue
		}
		switch a.Kind {
		case "manual", "scheduled", "promotion", "fallback":
		default:
			continue
		}
		switch a.State {
		case "failed", "partial":
			return a.Started.After(saved)
		case "complete":
			return false
		}
	}
	return false
}
