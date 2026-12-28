// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// Lose the executor after BeginRequest but before its first linked job.
// Recover can return a result even when the journal rejected it.
func TestDashboardRecoveryBeforeFirstJob(t *testing.T) {
	m, prod, stage := stagedStatic(t)
	for _, op := range strings.Fields(`
   database-create worker-enable worker-scale worker-disable scheduler-enable scheduler-disable env-set env-unset uploads-enable
   start stop restart memory approve-origin approve-repository launch discard activate retire
   stage-prepare stage-create stage-seed stage-approve-repository stage-approve-origin
   stage-memory stage-launch stage-root stage-discard stage-activate stage-retire stage-promote`) {
		t.Run(op, func(t *testing.T) {
			if !management.DeploymentAction(op) {
				t.Fatal("unknown action")
			}
			target := prod.ID
			if management.StageVerb(op) != op || op == "stage-retire" {
				target = stage.ID
			}
			j := agent.Job{ID: uuid.NewString(), Operation: op, Binding: agent.Binding{Environment: target}}
			must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
				j.Server = h.ID
				inv, err := db.InventoryID()
				if err != nil {
					return err
				}
				j.Inventory = inv
				return db.BeginRequest(j.ID, op, target, j.Fingerprint)
			}))
			got := m.Recover(j)
			if op == "stage-promote" && got != (agent.Result{State: agent.Failed, Info: "refused before changes"}) {
				t.Errorf("a promotion that did nothing: %+v", got)
			}
			check := func() {
				t.Helper()
				ev, e := m.JobJournal(j.ID)
				must(t, e)
				if ev.State == "" || ev.State == "started" || ev.State != got.State || ev.Result != got.Info || len(ev.Jobs) != 0 {
					t.Errorf("recovered %+v, journal %+v", got, ev)
				}
			}
			check()
			must(t, m.Reconcile(t.Context()))
			check()
			if again := m.Recover(j); again != got {
				t.Fatal("recovery changed outcome", again)
			}
		})
	}
}
