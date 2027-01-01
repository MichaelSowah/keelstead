// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/inspect"
)

// CheckRecoveryLayout pins the queue schema without opening or migrating the agent.
func CheckRecoveryLayout(version int, hash string) error {
	if want := queueLayout(version); want == "" || hash != want {
		return errors.New("unrecognized queue layout")
	}
	return nil
}

// InspectRetirement never calls open/prepareQueue or asks the agent to
// dispatch anything. Pending host-wide work blocks an exclusive operation.
func InspectRetirement(ctx context.Context, path, id string) (int, []string, error) {
	return InspectRetirementWithKey(ctx, path, id, "")
}

func InspectRetirementWithKey(ctx context.Context, path, id, keyPath string) (history int, blockers []string, err error) {
	err = inspect.Snapshot(ctx, path, func(q inspect.Reader, v int) error {
		if e := retirementQueue(ctx, q, v, id, &history, &blockers); e != nil {
			return e
		}
		if e := verifyCopyHistory(ctx, q, keyPath); e != nil {
			history = 0
			return e
		}
		return nil
	})
	return
}

// WithIdleQueue holds the read transaction through the short inventory
// transaction. A concurrent submit or resume cannot commit in the gap.
func WithIdleQueue(ctx context.Context, path string, fn func() error) error {
	return withQueue(ctx, path, true, fn)
}

func WithSettledQueue(ctx context.Context, path string, fn func() error) error {
	return withQueue(ctx, path, false, fn)
}

func withQueue(ctx context.Context, path string, requirePause bool, fn func() error) error {
	return inspect.Snapshot(ctx, path, func(q inspect.Reader, v int) error {
		var count int
		var pending []string
		if err := retirementQueue(ctx, q, v, "", &count, &pending); err != nil {
			return err
		}
		if len(pending) > 0 {
			return errors.New("unsettled queue: " + pending[0])
		}
		// The next agent start moves this queue. Find an unknown layout before
		// the inventory takes its one-way step, not after.
		if requirePause {
			if err := checkedLayout(ctx, q, queueLayout(v)); err != nil {
				return err
			}
		}
		var paused bool
		if err := q.QueryRowContext(ctx, "SELECT paused FROM control WHERE singleton=1").Scan(&paused); err != nil {
			return err
		}
		if requirePause && !paused {
			return errors.New("pause agent dispatch before the inventory upgrade")
		}
		return fn()
	})
}

// CheckUnused accepts a queue that never held a job. Its operator account and
// sign-ins may already exist.
func CheckUnused(ctx context.Context, path string) error {
	return inspect.Snapshot(ctx, path, func(q inspect.Reader, v int) error {
		if !knownQueue(v) {
			return errors.New("restore requires the current queue schema")
		}
		var used bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests) OR EXISTS(SELECT 1 FROM api_actions)
 OR EXISTS(SELECT 1 FROM api_backups) OR EXISTS(SELECT 1 FROM acknowledgements) OR EXISTS(SELECT 1 FROM dispatch_block)`).Scan(&used); err != nil {
			return err
		}
		if used {
			return errors.New("restore requires an empty target; this server has a job in its history")
		}
		return nil
	})
}

func retirementQueue(ctx context.Context, q inspect.Reader, v int, id string, history *int, blockers *[]string) error {
	if !knownQueue(v) {
		return errors.New("preview requires current queue schema")
	}
	rules := map[string]inspect.Rule{}
	names := []string{"control", "requests", "acknowledgements", "sessions", "audit", "denials", "api_backups", "api_actions", "dispatch_block"}
	switch v {
	case queueSchemaVersion:
		names = append(names, "operator")
	case factorSchemaVersion:
		names = append(names, "operator", "second_factor")
	case teamSchemaVersion:
		names = append(names, "access", "accounts", "account_sites", "former_accounts", "unknown_logins", "finishing", "expiry_owners", "second_factor", "setup_code", "sign_in_waits")
		names = append(names, alertTableNames...)
	}
	for _, table := range names {
		rules[table] = inspect.Rule{Disposition: "keep"}
	}
	tables, e := inspect.Relationships(ctx, q, rules)
	if e != nil {
		return e
	}
	if len(tables) != len(rules) {
		return errors.New("incomplete queue schema")
	}
	if err := actionPairs(ctx, q); err != nil {
		return err
	}
	// Preserve terminal results and idempotency, even after a domain is reused.
	if e = q.QueryRowContext(ctx, `SELECT count(*) FROM (
 SELECT id FROM requests WHERE json_extract(binding,'$.Environment')=?1 OR `+peerSQL+`=?1
 UNION SELECT job FROM api_backups WHERE environment=?1 UNION SELECT job FROM api_actions WHERE environment=?1)`, id).Scan(history); e != nil {
		return e
	}
	rows, e := q.QueryContext(ctx, `SELECT id FROM requests WHERE state IN `+unfinishedStates+`
 UNION SELECT id FROM review_holds UNION SELECT request_id FROM dispatch_block
 UNION SELECT job FROM api_actions WHERE state IN `+unfinishedStates+`
 UNION SELECT job FROM api_backups WHERE state IN `+unfinishedStates+` ORDER BY 1`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var job string
		if e = rows.Scan(&job); e != nil {
			return e
		}
		*blockers = append(*blockers, "unsettled queue request "+job)
	}
	return rows.Err()
}
