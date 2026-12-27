// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// An upgrade takes one step at a time. Whoever is two steps away must not get
// a command that the server refuses.
func TestEveryPlaceNamesTheNextStep(t *testing.T) {
	for schema, want := range map[int]string{30: "keelstead inventory upgrade --to=31", 31: "keelstead inventory upgrade --to=32"} {
		h := setupHostLab(t, schema)
		s := h.laravel(t)
		set, ctx := projectSet(), t.Context()

		commands, err := h.ManagementCommands(ctx, s.ID)
		must(t, err)
		cron, err := h.ManagementCron(ctx, s.ID)
		must(t, err)
		processes, err := h.ManagementProcesses(ctx, s.ID, 1, 25, "")
		must(t, err)
		routing, err := h.ManagementRouting(ctx, s.ID)
		must(t, err)
		for name, got := range map[string]string{"commands": commands.Upgrade, "cron": cron.Upgrade, "processes": processes.Upgrade, "routing": routing.Upgrade} {
			if got != want {
				t.Errorf("schema %d: %s names %q", schema, name, got)
			}
		}

		texts := map[string]error{}
		_, texts["site commands"] = h.CommandSet(s.Domain)
		_, texts["site commands preview"] = h.PreviewCommandSet(s.Domain, set)
		_, texts["site cron"] = h.CronJobs(ctx, s.Domain)
		_, texts["site routing revert"] = h.PreviewRoutingRevert(s.Domain, 1)
		_, texts["site domain"] = h.ReviewNames(ctx, s.Domain, management.AddNames, named("serve", "www.shop.test"))
		for name, err := range texts {
			if err == nil || !strings.Contains(err.Error(), "run "+want+" first") {
				t.Errorf("schema %d: %s says %v", schema, name, err)
			}
		}
		if !errors.Is(texts["site commands"], site.CommandsUpgrade) || !errors.Is(texts["site domain"], errNeeds32) {
			t.Error("the reason got lost", texts)
		}

		// The dashboard gets the code and nothing else.
		for op, in := range map[string]management.Selection{
			management.SaveCommands: {CommandSet: &set}, management.SaveCron: cronForm("", "New", "* * * * *", reportLine),
			management.SaveWorker: ownWorker("mail", ownLine, 1), management.RoutingApply: {RoutingDraft: 1},
		} {
			if _, _, err := h.ManagementDeployment(ctx, s.ID, op, in); !errors.Is(err, errNeeds32) || !strings.Contains(err.Error(), want) {
				t.Errorf("schema %d: %s says %v", schema, op, err)
			}
		}
		if _, err := h.ManagementCronRun(ctx, s.ID, uuid.NewString(), uuid.NewString()); !errors.Is(err, errNeeds32) || !strings.Contains(err.Error(), want) {
			t.Errorf("schema %d: run now says %v", schema, err)
		}
	}
}
