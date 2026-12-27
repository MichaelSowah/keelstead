// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestErrorsNameTheNextStep(t *testing.T) {
	for schema, want := range map[int]string{30: "run keelstead inventory upgrade --to=31 first", 31: "run keelstead inventory upgrade --to=32 first"} {
		s, _, old := setupFixture(t, schema)
		item := approvedSite(t, s, old.ServerID, "shop.test")
		_, commands := s.SaveCommands(item, testSet(), 0)
		_, cron := s.SaveCron(item, cronJob("report", true))
		names := s.ImportNames(item, item, []byte(`{"site_names":[{"Name":"www.shop.test"}]}`), nil, nil)
		for err, reason := range map[error]error{commands: site.CommandsUpgrade, cron: site.CommandsUpgrade, names: ErrNamesSchema} {
			if !errors.Is(err, reason) || !strings.Contains(err.Error(), want) {
				t.Errorf("schema %d: %v", schema, err)
			}
		}
	}
}
