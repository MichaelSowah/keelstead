// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
)

var errPromotionCancelled = errors.New("cancelled, no production changes")

func withPromotionOwner(ctx context.Context) context.Context {
	if ctx.Value(captureKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, captureKey{}, &captureOwner{})
}

// Keep the writer throughout. Only the copy inherits the interruptible
// context. Never acquire the standalone slot for a promotion.
func (m SiteManager) safetyBackup(ctx context.Context, db *inventory.Store, h inventory.Server, p PromotionPlan, version string, out io.Writer) (Receipt, error) {
	a := ctx.Value(captureKey{}).(*captureOwner).guard
	dir := filepath.Dir(a.path)
	gate, err := gateLock(ctx, dir)
	if err != nil {
		return Receipt{}, err
	}
	a.scope.Safety = true
	err = a.saveScope()
	gate.Close()
	if err != nil {
		return Receipt{}, err
	}

	if err := agent.Waiting(ctx, "promotion safety backup"); err != nil {
		return Receipt{}, err
	}
	capture, stop := watchCapture(ctx)
	receipt, backupErr := m.backupLocked(capture, db, h, p.Production.Domain, version)
	stop()
	if backupErr == nil {
		fmt.Fprintln(out, "Production backup:", receipt.ID)
		PrintKept(out, receipt.Kept, receipt.KeptMore)
		if err := agent.Waiting(ctx, "promotion backup verified"); err != nil {
			return receipt, err
		}
	} else if receipt.ID != "" || errors.Is(backupErr, database.ErrDumpCleanup) ||
		errors.Is(backupErr, errAttemptHistory) ||
		!(errors.Is(backupErr, context.Canceled) || errors.Is(backupErr, errYield)) {
		return receipt, fmt.Errorf("production backup: %w", backupErr)
	}

	step := "candidate"
	if len(p.Migrations.Pending) > 0 {
		step = "migration"
	} else if p.Production.Type == "static" {
		step = "static"
	}
	gate, err = gateLock(ctx, dir)
	if err != nil {
		return receipt, err
	}
	defer gate.Close()
	// The gate excludes direct and other-process rollbacks. The agent
	// serializes local submissions against the very same decision.
	err = agent.DecidePromotion(ctx, func(requested bool) error {
		var flag [1]byte
		if _, err := a.owner.ReadAt(flag[:], 0); err != nil {
			return err
		}
		a.scope.Safety = false
		if err := a.saveScope(); err != nil {
			return err
		}
		if requested || flag[0] == 1 {
			if db.RequestID() != "" {
				if err := db.FinishRequest(agent.Cancelled, errPromotionCancelled.Error()); err != nil {
					return err
				}
			}
			return errPromotionCancelled
		}
		if backupErr != nil {
			return backupErr
		}
		return db.PromotionIntent(p.Production.ID, receipt.ID, step)
	})
	return receipt, err
}
