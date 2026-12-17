// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// A new release carries desired slots, never the previous bridge's
// surplus drains, container IDs or unrelated endpoints.
func checkReleaseSize(db *inventory.Store, s site.Site) error {
	ps, err := db.Processes(s)
	if err != nil {
		return err
	}
	count := 0
	for _, p := range ps {
		if p.Enabled {
			count++
		}
	}
	return engine.CheckReleaseSize(count)
}

func checkNewRelease(ctx context.Context, db *inventory.Store, d candidateEngine, s site.Site) error {
	if err := checkReleaseSize(db, s); err != nil {
		return err
	}
	return d.CheckNewBridges(ctx, 1)
}

// A ready candidate may predate the upgrade or a process-count change.
// Inspect its actual bridge before the first traffic or drain intent.
func checkCandidateBridge(ctx context.Context, db *inventory.Store, d candidateEngine, s site.Site) error {
	ps, err := db.Processes(s)
	if err != nil {
		return err
	}
	return d.CheckBridge(ctx, s, ps, 0)
}

func (m SiteManager) checkBridgePool(ctx context.Context, count int) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return d.CheckNewBridges(probe, count)
}
