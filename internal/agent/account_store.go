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

// Queue 8 knows more than one person. There is no way back: an earlier agent
// refuses this queue.
const teamSchemaVersion = 8

// access is the switch of the whole dashboard, as root sets it with "keelstead api".
// Whether one person may sign in is a column of their own account. Only
// active_accounts joins the two, so no query can forget one of them. It also
// says after how many minutes without a request everybody has to sign in again.
//
// notify is the own choice to get emails about problems.
//
// former_accounts keeps the name for the audit trail after an account is
// removed. finishing holds what was already running when an account changed: it
// may still send what it made. expiry_owners says who answers for the end date of a
// staging copy after the person who set it was removed.
const teamTables = `
CREATE TABLE access(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
 idle_minutes INTEGER NOT NULL DEFAULT 30 CHECK(idle_minutes IN (15,30,60))
) STRICT;
CREATE TABLE accounts(
 id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', email TEXT NOT NULL DEFAULT '', timezone TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL CHECK(role IN ('administrator','manager','user','viewer')),
 all_sites INTEGER NOT NULL DEFAULT 0 CHECK(all_sites IN (0,1)),
 salt BLOB NOT NULL CHECK(length(salt)=16), verifier BLOB NOT NULL CHECK(length(verifier)=32),
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), generation INTEGER NOT NULL DEFAULT 1,
 failures INTEGER NOT NULL DEFAULT 0, last_failure INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0,
 notify INTEGER NOT NULL DEFAULT 1 CHECK(notify IN (0,1)),
 CHECK(role<>'administrator' OR all_sites=1)
) STRICT;
CREATE UNIQUE INDEX account_email ON accounts(email) WHERE email<>'';
CREATE TABLE account_sites(
 account TEXT NOT NULL, site TEXT NOT NULL, PRIMARY KEY(account,site)
) STRICT;
CREATE TABLE former_accounts(
 id TEXT PRIMARY KEY, name TEXT NOT NULL, removed INTEGER NOT NULL
) STRICT;
CREATE TABLE unknown_logins(
 email BLOB PRIMARY KEY CHECK(length(email)=32), failures INTEGER NOT NULL,
 last_failure INTEGER NOT NULL, retry INTEGER NOT NULL
) STRICT;
CREATE TABLE finishing(
 job TEXT PRIMARY KEY
) STRICT;
CREATE TABLE expiry_owners(
 policy TEXT PRIMARY KEY, account TEXT NOT NULL, generation INTEGER NOT NULL,
 seal BLOB NOT NULL CHECK(length(seal)=32)
) STRICT;
CREATE VIEW active_accounts AS
 SELECT id,generation,role,all_sites FROM accounts WHERE enabled=1 AND EXISTS(SELECT 1 FROM access WHERE enabled=1)`

// browser and address are only for the list that a person sees of the own sessions.
// Either can be empty. panel is the public address where the session began. It is
// empty for the tunnel, and a session counts only where it began.
const teamSessions = `CREATE TABLE sessions(
 digest BLOB PRIMARY KEY CHECK(length(digest)=32), account TEXT NOT NULL,
 issued INTEGER NOT NULL, seen INTEGER NOT NULL,
 browser TEXT NOT NULL DEFAULT '' CHECK(length(browser)<=64), address TEXT NOT NULL DEFAULT '' CHECK(length(address)<=45),
 panel TEXT NOT NULL DEFAULT '' CHECK(length(panel)<=253)
) STRICT`

const teamFactor = `CREATE TABLE second_factor(
 account TEXT PRIMARY KEY,
 secret BLOB NOT NULL, step INTEGER NOT NULL CHECK(step>0),
 failures INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0,
 wrong INTEGER NOT NULL DEFAULT 0, wrong_at INTEGER NOT NULL DEFAULT 0,
 shown INTEGER NOT NULL DEFAULT 0, shown_at INTEGER NOT NULL DEFAULT 0
) STRICT`

// Waiting work ends in the statement that changes the account, whoever makes the
// change: the agent, or root in the terminal.
const teamWithdraw = `CREATE TRIGGER account_withdraw AFTER UPDATE OF generation ON accounts
 WHEN NEW.generation<>OLD.generation BEGIN
 UPDATE requests SET state='cancelled',result='operator access revoked',step='done',
 finished=strftime('%Y-%m-%dT%H:%M:%fZ','now'),payload=NULL
 WHERE actor=OLD.id AND state IN ('queued','waiting','incompatible');
 DELETE FROM dispatch_block WHERE request_id IN (
  SELECT job FROM api_actions WHERE actor=OLD.id AND state='cancelled'
  UNION ALL SELECT job FROM api_backups WHERE actor=OLD.id AND state='cancelled');
END`

// teamSteps turn queue 7 into queue 8, all in one transaction. The one operator
// becomes the first administrator and keeps ID, password, sessions and two-factor
// login. The ID also keeps the history, the waiting jobs and the sealed key of
// two-factor login readable. Name and email stay empty until the next sign-in.
var teamSteps = []string{
	`DROP TRIGGER action_withdraw`,
	`DROP TRIGGER api_withdraw`,
	teamTables,
	setupTable,
	`INSERT INTO access(singleton,enabled) VALUES(1,coalesce((SELECT enabled FROM operator),0))`,
	`INSERT INTO accounts(id,role,all_sites,salt,verifier,generation,failures,last_failure,retry)
 SELECT id,'administrator',1,salt,verifier,generation,failures,last_failure,retry FROM operator`,
	`ALTER TABLE sessions RENAME TO old_sessions`,
	teamSessions,
	`INSERT INTO sessions(digest,account,issued,seen) SELECT s.digest,o.id,s.issued,s.seen FROM old_sessions s CROSS JOIN operator o`,
	`DROP TABLE old_sessions`,
	`ALTER TABLE second_factor RENAME TO old_factor`,
	teamFactor,
	`INSERT INTO second_factor SELECT o.id,f.secret,f.step,f.failures,f.retry,f.wrong,f.wrong_at,f.shown,f.shown_at
 FROM old_factor f CROSS JOIN operator o`,
	`DROP TABLE old_factor`,
	`DROP TABLE operator`,
	teamWithdraw,
	alertTables,
	waitTable,
	`PRAGMA user_version=8`,
}

const teamHash = "4c3d30190c7c88a6fb88b93c017f2b4c7e24650fc5bbc646951d835757cc5253"

// moveToTeam takes queue 6 or 7 to 8. It checks the layout before and after, so a
// queue that is not exactly what an earlier release left is not changed. Only
// the queues of the first releases were never pinned.
func moveToTeam(ctx context.Context, tx *sql.Tx, version int, pinned bool) error {
	q := inspect.Queries(tx)
	check := func(want string) error {
		if !pinned {
			return nil
		}
		return checkedLayout(ctx, q, want)
	}
	if err := check(queueLayout(version)); err != nil {
		return fmt.Errorf("queue.db stays at schema %d: %w", version, err)
	}
	if version == queueSchemaVersion {
		if _, err := tx.ExecContext(ctx, factorSchema); err != nil {
			return err
		}
	}
	for _, step := range teamSteps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return err
		}
	}
	return check(teamHash)
}

var errNoAccount = errors.New("no such account")
