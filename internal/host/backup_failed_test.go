// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

func TestTheNewestBackupOfASiteFailed(t *testing.T) {
	var s site.Site
	s.ID, s.Domain = "11111111-1111-4111-8111-111111111111", "one.test"
	now := time.Now()
	run := func(ago time.Duration, kind, scope, state string) Attempt {
		return Attempt{Kind: kind, Scope: scope, State: state, Started: now.Add(-ago), Finished: now.Add(-ago)}
	}
	for name, c := range map[string]struct {
		history []Attempt
		saved   time.Time
		want    bool
	}{
		"nothing ran":               {nil, time.Time{}, false},
		"by hand":                   {[]Attempt{run(1, "manual", s.Domain, "failed")}, time.Time{}, true},
		"by the schedule":           {[]Attempt{run(1, "scheduled", s.ID, "failed")}, now.Add(-time.Hour), true},
		"the one before succeeded":  {[]Attempt{run(1, "manual", s.Domain, "failed"), run(2, "scheduled", s.ID, "complete")}, now.Add(-2), true},
		"a later one succeeded":     {[]Attempt{run(1, "manual", s.Domain, "complete"), run(2, "scheduled", s.ID, "failed")}, now.Add(-1), false},
		"a server backup came next": {[]Attempt{run(2, "scheduled", s.ID, "failed")}, now.Add(-1), false},
		"skipped is not failed":     {[]Attempt{run(1, "scheduled", s.ID, "skipped"), run(2, "scheduled", s.ID, "failed")}, time.Time{}, true},
		"somebody stopped it":       {[]Attempt{run(1, "manual", s.Domain, "cancelled")}, time.Time{}, false},
		"other work and sites": {[]Attempt{run(1, "retention", s.ID, "failed"), run(1, "manual", "two.test", "failed"),
			run(1, "scheduled", "host", "failed"), run(1, "verify", s.ID, "failed")}, time.Time{}, false},
	} {
		if got := backupFailed(c.history, s, c.saved); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
