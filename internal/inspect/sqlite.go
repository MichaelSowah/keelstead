// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inspect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

type querySource interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Reader hides the transaction itself. These checks limit maintenance
// queries to one statement. SQLite mode=ro and query_only remain enforced.
type Reader struct{ source querySource }

func Queries(source querySource) Reader { return Reader{source} }

type row interface{ Scan(...any) error }
type refusal struct{}

func (refusal) Error() string       { return "expected a single read-only inspection query" }
func (r refusal) Scan(...any) error { return r }

var writes = regexp.MustCompile(`(?i)\b(INSERT|UPDATE|DELETE|REPLACE)\b`)

func permitted(query string) bool {
	if strings.ContainsAny(query, ";\x00") {
		return false
	}
	words := strings.Fields(query)
	if len(words) < 2 {
		return false
	}
	switch strings.ToUpper(words[0]) {
	case "SELECT":
		return true
	case "WITH":
		return !writes.MatchString(query)
	case "PRAGMA":
		switch strings.ToLower(strings.Join(words[1:], " ")) {
		case "query_only", "user_version", "foreign_keys", "journal_mode", "integrity_check", "foreign_key_check":
			return true
		}
	}
	return false
}
func (r Reader) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if !permitted(q) {
		return nil, refusal{}
	}
	return r.source.QueryContext(ctx, q, args...)
}
func (r Reader) QueryRowContext(ctx context.Context, q string, args ...any) row {
	if !permitted(q) {
		return refusal{}
	}
	return r.source.QueryRowContext(ctx, q, args...)
}

var errSidecar = errors.New("database sidecar present; retry after work settles")

// Longer than the agent waits for a lock on its queue.
const settleTime = 5 * time.Second

type atOnceKey struct{}

// AtOnce is for those who look for a journal on purpose: the status, the check and
// the confirmation of a permanent removal, and the recovery of the inventory. For
// them Snapshot refuses one at its beginning without a wait. Everybody else waits
// up to settleTime, also the first look at a retired site, the list of these sites
// and the export of the audit log. They change nothing.
func AtOnce(ctx context.Context) context.Context { return context.WithValue(ctx, atOnceKey{}, true) }

// Both production files use rollback journals. A read-only SQLite handle
// alone can still create WAL sidecars. Reject WAL headers and recovery files
// before SQLite opens the database in its private, root-owned directory.
func checkFile(path string, identity *unix.Stat_t) error {
	dir, err := Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	var st unix.Stat_t
	if unix.Fstat(int(dir.Fd()), &st) != nil || int(st.Uid) != os.Geteuid() || st.Mode&07777 != 0700 {
		return errors.New("unsafe database directory")
	}
	name := filepath.Base(path)
	for _, ext := range []string{"-journal", "-wal", "-shm"} {
		if err := unix.Fstatat(int(dir.Fd()), name+ext, &st, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
			return errSidecar
		}
	}
	file, err := Child(dir, name)
	if err != nil {
		return err
	}
	defer file.Close()
	if unix.Fstat(int(file.Fd()), &st) != nil || int(st.Uid) != os.Geteuid() || st.Mode&07777 != 0600 {
		return errors.New("unsafe database file")
	}
	*identity = st
	var header [20]byte
	if _, err = io.ReadFull(file, header[:]); err != nil || string(header[:16]) != "SQLite format 3\x00" || header[18] != 1 || header[19] != 1 {
		return errors.New("expected existing rollback-journal SQLite database")
	}
	return nil
}

// settledFile gives a journal a short time to go away. Every other refusal comes
// at once.
func settledFile(ctx context.Context, path string, identity *unix.Stat_t) error {
	settled, stop := context.WithTimeout(ctx, settleTime)
	defer stop()
	for {
		err := checkFile(path, identity)
		if !errors.Is(err, errSidecar) || settled.Err() != nil {
			return err
		}
		select {
		case <-settled.Done():
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func Snapshot(ctx context.Context, path string, read func(Reader, int) error) error {
	var before, after unix.Stat_t
	first := settledFile
	if ctx.Value(atOnceKey{}) != nil {
		first = func(_ context.Context, path string, identity *unix.Stat_t) error { return checkFile(path, identity) }
	}
	// A program may be ending a write right now.
	if err := first(ctx, path, &before); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(ON)&_pragma=temp_store(MEMORY)&_pragma=trusted_schema(OFF)&_pragma=busy_timeout(1500)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ro, version int
	if err = tx.QueryRowContext(ctx, "PRAGMA query_only").Scan(&ro); err != nil || ro != 1 {
		return errors.New("SQLite read-only guard unavailable")
	}
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err = read(Queries(tx), version); err != nil {
		return err
	}
	if err = tx.Rollback(); err != nil {
		return err
	}
	// Another program may have begun to write while read held this
	// transaction. It could not finish before now, and read may have made a
	// one-way change in another file. Only a journal that stays is a problem.
	if err = settledFile(ctx, path, &after); err != nil {
		return err
	}
	// A replacement with the same schema is still a different inventory.
	if before.Dev != after.Dev || before.Ino != after.Ino {
		return errors.New("database replaced during inspection")
	}
	return nil
}

// Relationships includes every declared edge, even a new child of an
// indirect dependency. Unreviewed tables without FKs also fail closed.
func Relationships(ctx context.Context, r Reader, policies map[string]Rule) ([]string, error) {
	rows, err := r.QueryContext(ctx, `SELECT s.name,f.id,f.seq,f."from",f."table",f."to",f.on_delete
 FROM sqlite_schema s LEFT JOIN pragma_foreign_key_list(s.name) f ON true
 WHERE s.type='table' AND s.name NOT GLOB 'sqlite_*' ORDER BY s.name,f.id,f.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string][]string{}
	var names []string
	var last string
	var key int64
	var sources, destinations []string
	for rows.Next() {
		var name string
		var id, seq sql.NullInt64
		var from, to, parent, action sql.NullString
		if err = rows.Scan(&name, &id, &seq, &from, &parent, &to, &action); err != nil {
			return nil, err
		}
		if _, ok := found[name]; !ok {
			found[name] = nil
			names = append(names, name)
		}
		if id.Valid {
			if seq.Int64 == 0 {
				last, key = name, id.Int64
				sources, destinations = nil, nil
			} else if last != name || key != id.Int64 || int(seq.Int64) != len(sources) {
				return nil, fmt.Errorf("inconsistent composite key on %s", name)
			} else {
				found[name] = found[name][:len(found[name])-1]
			}
			sources = append(sources, from.String)
			destinations = append(destinations, to.String)
			edge := strings.Join(sources, "+") + "=" + parent.String + "." + strings.Join(destinations, "+")
			if action.String != "NO ACTION" {
				edge += ":" + action.String
			}
			found[name] = append(found[name], edge)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, name := range names {
		rule, ok := policies[name]
		if !ok || (rule.Disposition != "delete" && rule.Disposition != "keep" && rule.Disposition != "block") {
			return nil, fmt.Errorf("unclassified dependency table %s", name)
		}
		want := map[string]bool{}
		for edge := range strings.FieldsSeq(rule.Edges) {
			want[edge] = true
		}
		for _, edge := range found[name] {
			if !want[edge] {
				return nil, fmt.Errorf("unclassified dependency %s.%s", name, edge)
			}
			delete(want, edge)
		}
		if len(want) > 0 {
			return nil, fmt.Errorf("missing dependency on %s", name)
		}
	}
	return names, nil
}

type Rule struct{ Disposition, Edges string }

// LayoutHash includes DDL, indexes, views and triggers in canonical order.
func LayoutHash(ctx context.Context, q Reader) (string, error) {
	rows, err := q.QueryContext(ctx, `SELECT type,name,tbl_name,coalesce(sql,'') FROM sqlite_schema
 WHERE name NOT GLOB 'sqlite_stat*' ORDER BY type,name`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var typ, name, table, ddl string
		if err = rows.Scan(&typ, &name, &table, &ddl); err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", typ, name, table, ddl)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
