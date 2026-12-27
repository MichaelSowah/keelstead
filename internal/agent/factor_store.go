// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/inspect"
)

// factorSchemaVersion adds the second factor. The queue goes there only after
// the inventory reached 31, which an older release cannot open either. Until
// then it stays at queueSchemaVersion, so that v0.4.2 can be installed again.
const (
	factorSchemaVersion = 7
	factorInventory     = 31
)

// A row exists only while two-factor login is on. A key that nobody confirmed
// is never written, so a kill leaves two-factor login either off or complete.
//
// step is the last time step a code was accepted for. failures and retry
// belong to the separate wait for wrong codes. wrong and wrong_at count them
// since the last sign-in, which moves them to shown and shown_at.
const factorSchema = `
CREATE TABLE second_factor(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 secret BLOB NOT NULL, step INTEGER NOT NULL CHECK(step>0),
 failures INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0,
 wrong INTEGER NOT NULL DEFAULT 0, wrong_at INTEGER NOT NULL DEFAULT 0,
 shown INTEGER NOT NULL DEFAULT 0, shown_at INTEGER NOT NULL DEFAULT 0
) STRICT;
PRAGMA user_version=7;`

const factorHash = "74c49c7e45fe950e7bb0947207b4cbe7fe64687fe180c3157b529f48567ff2b0"

func knownQueue(version int) bool {
	return version == queueSchemaVersion || version == factorSchemaVersion
}

// queueLayout is the fingerprint a queue of this version must have.
func queueLayout(version int) string {
	switch version {
	case queueSchemaVersion:
		return currentHash
	case factorSchemaVersion:
		return factorHash
	}
	return ""
}

// addFactor accepts exactly the layout before it. The caller commits.
func addFactor(ctx context.Context, tx *sql.Tx) error {
	q := inspect.Queries(tx)
	if err := checkedLayout(ctx, q, currentHash); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, factorSchema); err != nil {
		return err
	}
	return checkedLayout(ctx, q, factorHash)
}

func (s *store) version(ctx context.Context, q retryReader) (v int, err error) {
	err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return
}

type inventoryHost interface {
	InventorySchema(context.Context) (int, error)
}

// errFactorUpgrade says that the inventory is older than schema 31.
var errFactorUpgrade = errors.New("two-factor login requires inventory 31")

// inventoryReady reads the version outside the queue's own database.
func (q *Queue) inventoryReady(ctx context.Context) error {
	h, ok := q.host.(inventoryHost)
	if !ok {
		return errFactorUpgrade
	}
	v, err := h.InventorySchema(ctx)
	if err != nil {
		return err
	}
	if v < factorInventory {
		return errFactorUpgrade
	}
	return nil
}

// moveQueue brings the queue to schema 7 as soon as the inventory allows it.
// The inventory can also be upgraded while the agent runs, so the first use
// of two-factor login calls this again.
func (q *Queue) moveQueue(ctx context.Context) error {
	v, err := q.store.version(ctx, q.store.db)
	if err != nil || v == factorSchemaVersion {
		return err
	}
	if err = q.inventoryReady(ctx); err != nil {
		return err
	}
	tx, err := q.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Two requests can both get here. The second one finds the work done.
	if v, err = q.store.version(ctx, tx); err != nil || v == factorSchemaVersion {
		return err
	}
	if err = addFactor(ctx, tx); err != nil {
		return fmt.Errorf("queue stays at schema %d: %w", queueSchemaVersion, err)
	}
	return tx.Commit()
}
