// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import "context"

// Queue 7 added the second factor of the one operator. Releases from v0.4.3 to
// v0.7.1 left the queue at 6 or 7, depending on the inventory. Both are only read
// now: the start of the agent takes them to teamSchemaVersion.
const factorSchemaVersion = 7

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

// knownQueue says which queues the commands that only look can read. Before the
// first start of a new agent the queue is still an older one.
func knownQueue(version int) bool { return queueLayout(version) != "" }

// queueLayout is the fingerprint a queue of this version must have.
func queueLayout(version int) string {
	switch version {
	case queueSchemaVersion:
		return currentHash
	case factorSchemaVersion:
		return factorHash
	case teamSchemaVersion:
		return teamHash
	}
	return ""
}

func (s *store) version(ctx context.Context, q retryReader) (v int, err error) {
	err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return
}
