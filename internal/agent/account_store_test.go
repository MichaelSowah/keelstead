// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/testutil"
)

// The code of v0.7.1 wrote the queues in testdata, with this key. Number 7 has a
// password, two-factor login with a wrong code, a session, an end date for a
// staging copy, and jobs that wait, are done and need a review. Number 6 is empty
// and ready for an export.
var releasedKey = bytes.Repeat([]byte{7}, 32)

const releasedBaseline = "11111111-1111-4111-8111-111111111111"

func releasedQueue(t *testing.T, version int) string {
	t.Helper()
	data, err := os.ReadFile("testdata/queue-" + strconv.Itoa(version) + ".sql")
	must(t, err)
	path := filepath.Join(privateDir(t), "queue.db")
	db, err := queueDB(path, true)
	must(t, err)
	_, err = db.Exec("BEGIN;" + string(data) + "COMMIT;")
	must(t, err)
	must(t, checkedLayout(t.Context(), inspect.Queries(db), queueLayout(version)))
	must(t, db.Close())
	return path
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.Chmod(dir, 0700))
	return dir
}

// checkMoved opens the queue with the new agent and looks for everything that
// v0.7.1 left in it.
func checkMoved(t *testing.T, path string) *factorLab {
	t.Helper()
	old, err := queueDB(path, false)
	must(t, err)
	var id string
	var at int64
	moved := false
	must(t, old.QueryRow("SELECT user_version=8 FROM pragma_user_version").Scan(&moved))
	table := "operator"
	if moved {
		table = "accounts"
	}
	must(t, old.QueryRow("SELECT id FROM "+table).Scan(&id))
	must(t, old.QueryRow("SELECT max(issued) FROM sessions").Scan(&at))
	must(t, old.Close())

	q, err := Open(path, releasedKey, &schemaHost{&fake{}})
	must(t, err)
	t.Cleanup(func() { q.Close() })
	s := q.store
	must(t, checkedLayout(t.Context(), inspect.Queries(s.db), teamHash))
	assertCount(t, s.db, 1, "accounts")
	assertCount(t, s.db, 1, `active_accounts a JOIN accounts USING(id) WHERE id=? AND a.role='administrator' AND a.all_sites=1
 AND name='' AND email='' AND timezone='' AND a.generation=2 AND failures=1`, id)
	assertCount(t, s.db, 1, "second_factor WHERE account=? AND failures=1 AND wrong=1 AND step>0", id)
	assertCount(t, s.db, 5, "requests")
	assertCount(t, s.db, 4, "requests JOIN api_actions ON job=id WHERE requests.actor=?", id)
	assertCount(t, s.db, 1, "review_holds")
	// Work that waited is still there. After a change of the release it asks to be
	// sent again, as with every release.
	waits, events := "queued", 14
	if Version != "v0.7.1" {
		waits, events = "incompatible", 16
	}
	assertCount(t, s.db, events, "audit")
	for _, op := range []string{"restart", "backup"} {
		assertCount(t, s.db, 1, "requests WHERE operation=? AND state=?", op, waits)
	}
	assertCount(t, s.db, 1, "api_actions WHERE operation='restart' AND state=?", waits)

	l := &factorLab{authLab: &authLab{t: t, at: time.Unix(at, 0).Add(3 * time.Minute), admin: &Admin{s.db}}, host: &schemaHost{&fake{}}}
	l.authenticator = &authenticator{queue: q, s: s, hash: testHash, now: func() time.Time { return l.at }, authority: func() string { return authority }}
	// The end date keeps its job and its day.
	f := expiryFacts{baseline: releasedBaseline}
	var job string
	var accepted int64
	must(t, s.db.QueryRow("SELECT server,inventory,environment,job,accepted FROM api_actions WHERE operation='stage-expire-14'").Scan(&f.server, &f.inventory, &f.stage, &job, &accepted))
	must(t, s.db.QueryRow("SELECT environment FROM api_actions WHERE operation='rollback'").Scan(&f.parent))
	if got, due, err := readExpiry(t, s, f); err != nil || got != job || due != accepted+14*86400 {
		t.Fatal("end date", got, due, err)
	}
	// Whoever was signed in still is, and the password works with a code.
	l.check(l.inSession("session", "session from v0.7.1"), "authenticated")
	factor, err := s.factor(t.Context(), s.db, id)
	must(t, err)
	l.secret, err = s.openFactor(id, factor.sealed)
	must(t, err)
	l.signIn(nil, "code_required")
	l.signIn(l.code(0), "login_ok")
	return l
}

func TestUpgradeReleasedQueue(t *testing.T) {
	testutil.RequireInspector(t)
	path := releasedQueue(t, factorSchemaVersion)
	l := checkMoved(t, path)
	// The moved job still belongs to the person, and ends with their rights.
	must(t, l.admin.Revoke(t.Context(), ""))
	assertCount(t, l.s.db, 1, "requests WHERE operation='restart' AND state='cancelled'")
	assertCount(t, l.s.db, 1, "api_actions WHERE operation='restart' AND state='cancelled'")
	assertCount(t, l.s.db, 0, "requests WHERE operation='backup' AND state='cancelled'")
	assertCount(t, l.s.db, 0, "sessions")
	// An empty one has the switch of the dashboard as it was.
	q, err := Open(releasedQueue(t, queueSchemaVersion), releasedKey, &fake{})
	must(t, err)
	defer q.Close()
	assertCount(t, q.store.db, 1, "access WHERE enabled=0")
	assertCount(t, q.store.db, 1, "accounts WHERE enabled=1")
	assertCount(t, q.store.db, 0, "active_accounts")
}

// A server whose dashboard was never used has no operator yet.
func TestUpgradeWithoutOperator(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	must(t, oldQueue(t, path, queueSchemaVersion).Close())
	q, err := Open(path, releasedKey, &fake{})
	must(t, err)
	defer q.Close()
	assertCount(t, q.store.db, 1, "access WHERE enabled=0")
	assertCount(t, q.store.db, 0, "accounts")
	a := &Admin{q.store.db}
	if a.Ready(t.Context()) == nil || a.Enabled(t.Context()) {
		t.Fatal("ready without an account")
	}
	must(t, a.password(t.Context(), false, []byte(testPassword), testHash))
	must(t, a.Ready(t.Context()))
}

// upgradeStatements has every single statement of the upgrade from a version.
func upgradeStatements(version int) (out []string) {
	steps := teamSteps
	if version == queueSchemaVersion {
		steps = slices.Concat([]string{factorSchema}, teamSteps)
	}
	for _, step := range steps {
		if strings.Contains(step, "BEGIN") { // A trigger is one statement.
			out = append(out, step)
			continue
		}
		for _, one := range strings.Split(step, ";") {
			if strings.TrimSpace(one) != "" {
				out = append(out, one)
			}
		}
	}
	return out
}

// The power can go after any statement. What is on the disk then is the old queue
// with its journal, and the next start of the agent does the whole upgrade.
func TestUpgradeCutOff(t *testing.T) {
	for _, version := range []int{queueSchemaVersion, factorSchemaVersion} {
		statements, torn := upgradeStatements(version), 0
		for n := range len(statements) + 1 {
			path := releasedQueue(t, version)
			before, err := os.ReadFile(path)
			must(t, err)
			db, err := queueDB(path, false)
			must(t, err)
			// Without room in the memory, every change goes to the disk at once.
			_, err = db.Exec("PRAGMA cache_size=1")
			must(t, err)
			tx, err := db.Begin()
			must(t, err)
			for _, one := range statements[:n] {
				if _, err = tx.Exec(one); err != nil {
					t.Fatal(version, n, one, err)
				}
			}
			cut := filepath.Join(privateDir(t), "queue.db")
			for _, end := range []string{"", "-journal"} {
				data, err := os.ReadFile(path + end)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				must(t, err)
				must(t, os.WriteFile(cut+end, data, 0600))
				if end == "" && !bytes.Equal(data, before) {
					torn++
				}
			}
			must(t, tx.Rollback())
			must(t, db.Close())
			db, err = queueDB(cut, false)
			must(t, err)
			must(t, checkedLayout(t.Context(), inspect.Queries(db), queueLayout(version)))
			must(t, db.Close())
			if version == factorSchemaVersion {
				checkMoved(t, cut)
				continue
			}
			q, err := Open(cut, releasedKey, &fake{})
			must(t, err)
			assertCount(t, q.store.db, 1, "accounts")
			must(t, q.Close())
		}
		if torn < 5 {
			t.Fatalf("version %d: only %d of %d cuts found a half-written file", version, torn, len(statements)+1)
		}
	}
}

// The same with a process that really dies, before and after the commit.
func TestUpgradeKilled(t *testing.T) {
	if path := os.Getenv("KS_TEAM_KILL"); path != "" {
		db, err := queueDB(path, false)
		must(t, err)
		_, err = db.Exec("PRAGMA cache_size=1")
		must(t, err)
		tx, err := db.Begin()
		must(t, err)
		must(t, moveToTeam(t.Context(), tx, factorSchemaVersion, true))
		if os.Getenv("KS_TEAM_COMMIT") == "yes" {
			must(t, tx.Commit())
		}
		must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
		// The signal can arrive a moment later.
		time.Sleep(time.Minute)
		return
	}
	for _, commit := range []string{"no", "yes"} {
		path := releasedQueue(t, factorSchemaVersion)
		c := exec.Command(os.Args[0], "-test.run=^TestUpgradeKilled$")
		c.Env = append(os.Environ(), "KS_TEAM_KILL="+path, "KS_TEAM_COMMIT="+commit)
		if out, err := c.CombinedOutput(); err == nil || c.ProcessState.ExitCode() != -1 {
			t.Fatal(err, string(out))
		}
		db, err := queueDB(path, false)
		must(t, err)
		want := factorHash
		if commit == "yes" {
			want = teamHash
		}
		must(t, checkedLayout(t.Context(), inspect.Queries(db), want))
		must(t, db.Close())
		checkMoved(t, path)
	}
}

// A queue that no release left behind is not changed. The agent says so and does
// not start, because it could not read it either.
func TestUpgradeUnknownLayout(t *testing.T) {
	for _, version := range []int{queueSchemaVersion, factorSchemaVersion} {
		path := releasedQueue(t, version)
		db, err := queueDB(path, false)
		must(t, err)
		_, err = db.Exec("CREATE TABLE unexpected(x)")
		must(t, err)
		must(t, db.Close())
		before, err := os.ReadFile(path)
		must(t, err)
		if q, err := Open(path, releasedKey, &fake{}); err == nil || !strings.Contains(err.Error(), "stays at schema "+strconv.Itoa(version)) {
			if err == nil {
				q.Close()
			}
			t.Fatal(version, err)
		}
		after, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("changed an unknown queue")
		}
	}
}

// The commands that only look take the queues of both releases and the new one, and
// nothing newer.
func TestQueueVersionsAccepted(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	for _, version := range []int{6, 7, 8, 9} {
		path := releasedQueue(t, queueSchemaVersion)
		exec := func(sql string) {
			t.Helper()
			db, err := queueDB(path, false)
			must(t, err)
			defer db.Close()
			_, err = db.Exec(sql)
			must(t, err)
		}
		if version == 7 {
			exec(factorSchema)
		}
		if version > 7 {
			s, err := open(path, releasedKey)
			must(t, err)
			must(t, s.db.Close())
		}
		if version == 9 {
			exec("PRAGMA user_version=9")
		}
		known := version < 9
		out := filepath.Join(filepath.Dir(path), "out")
		must(t, os.Mkdir(out, 0700))
		exported := ExportFive(ctx, path, out, "server", "inventory", releasedKey)
		if (exported == nil) != (version == 6) || version == 8 && !strings.Contains(exported.Error(), "accounts of a team") {
			t.Errorf("queue %d exported: %v", version, exported)
		}
		_, _, inspected := InspectRetirement(ctx, path, uuid.NewString())
		for name, err := range map[string]error{
			"recovery": CheckRecoveryLayout(version, queueLayout(version)), "unused": CheckUnused(ctx, path), "inspect": inspected,
			"idle": WithIdleQueue(ctx, path, func() error { return nil }), "disable": DisableAccess(ctx, path),
		} {
			if (err == nil) != known {
				t.Errorf("queue %d, %s: %v", version, name, err)
			}
		}
		// Accounts are managed only after the agent moved the queue.
		admin, err := OpenAdmin(path)
		if err == nil {
			must(t, admin.Close())
		}
		if (err == nil) != (version == 8) {
			t.Errorf("queue %d, accounts: %v", version, err)
		}
		q, err := Open(path, releasedKey, &fake{})
		if err == nil {
			must(t, q.Close())
		}
		if (err == nil) != known || !known && !strings.Contains(err.Error(), "supports up to 8") {
			t.Error(version, err)
		}
	}
	if CheckRecoveryLayout(8, factorHash) == nil || CheckRecoveryLayout(7, teamHash) == nil || CheckRecoveryLayout(9, "") == nil {
		t.Error("accepted a layout under another version")
	}
}
