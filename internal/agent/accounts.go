// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// Account is one person, as an administrator sees them. It never has the password.
type Account struct {
	ID, Name, Email, TimeZone, Role string
	// AllSites is always on for an administrator. Sites are production sites, and
	// their copies belong to them.
	AllSites  bool
	Sites     []string
	Enabled   bool
	TwoFactor bool
}

const (
	maxName  = 80
	maxEmail = 254
)

var (
	errNotAllowed = errors.New("only an administrator can change accounts")
	errEmailTaken = errors.New("another account has this email")
	errUnnamed    = errors.New("give the first account an email before you add another one")
	// ErrLastAdministrator keeps the server from being left without one.
	ErrLastAdministrator = errors.New("the server needs one active administrator")
)

// CleanEmail returns the address as accounts keep it. Upper and lower case are the
// same person.
func CleanEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || parsed.Name != "" || len(email) > maxEmail || !plainText(email) || strings.ContainsAny(email, " \"") {
		return "", site.InField("email", errors.New("enter an email address such as name@example.com"))
	}
	return email, nil
}

func plainText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

// clean checks everything about an account except its password.
func (c Account) clean() (Account, error) {
	var err error
	if c.Email, err = CleanEmail(c.Email); err != nil {
		return c, err
	}
	if c.Name = strings.TrimSpace(c.Name); c.Name == "" || utf8.RuneCountInString(c.Name) > maxName || !plainText(c.Name) {
		return c, site.InField("name", errors.New("enter a name of at most 80 characters"))
	}
	if c.TimeZone != "" {
		if _, err = time.LoadLocation(c.TimeZone); err != nil || c.TimeZone == "Local" {
			return c, site.InField("timezone", errors.New("unknown time zone"))
		}
	}
	if ranks[c.Role] == 0 {
		return c, site.InField("role", errors.New("the role is administrator, manager, user or viewer"))
	}
	if c.Role == RoleAdministrator {
		c.AllSites = true
	}
	if c.AllSites {
		c.Sites = nil
	}
	c.Sites = slices.Clone(c.Sites)
	slices.Sort(c.Sites)
	c.Sites = slices.Compact(c.Sites)
	if slices.ContainsFunc(c.Sites, func(id string) bool { return !backup.ValidID(id) }) {
		return c, site.InField("sites", errors.New("unknown site"))
	}
	return c, nil
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func listAccounts(ctx context.Context, q querier) ([]Account, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,name,email,timezone,role,all_sites,enabled,
 EXISTS(SELECT 1 FROM second_factor f WHERE f.account=a.id),
 (SELECT json_group_array(site) FROM (SELECT site FROM account_sites s WHERE s.account=a.id ORDER BY site)) FROM accounts a ORDER BY email,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var c Account
		var sites string
		if err = rows.Scan(&c.ID, &c.Name, &c.Email, &c.TimeZone, &c.Role, &c.AllSites, &c.Enabled, &c.TwoFactor, &sites); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(sites), &c.Sites); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *store) accounts(ctx context.Context) ([]Account, error) { return listAccounts(ctx, s.db) }

func (s *store) accountSites(ctx context.Context, q querier, id string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT site FROM account_sites WHERE account=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var site string
		if err = rows.Scan(&site); err != nil {
			return nil, err
		}
		out[site] = true
	}
	return out, rows.Err()
}

// stillAllowed checks inside the transaction that accepts something that the
// session goes on and the account is as it was when the request began. It returns
// the generation that the accepted work is bound to, or sql.ErrNoRows.
func stillAllowed(ctx context.Context, tx *sql.Tx, d [32]byte, actor string, now int64) (generation int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT o.generation FROM sessions s JOIN active_accounts o ON o.id=s.account
 WHERE s.digest=? AND s.account=? AND `+goesOn, d[:], actor, now, now).Scan(&generation)
	if v, ok := visiting(ctx); err == nil && ok && (v.id != actor || v.generation != generation) {
		err = sql.ErrNoRows
	}
	return
}

func checkPassword(password []byte) error {
	if !utf8.Valid(password) || utf8.RuneCount(password) < 15 || len(password) > MaxPassword {
		return site.InField("newPassword", errors.New("password requires at least 15 characters and at most 1024 UTF-8 bytes"))
	}
	return nil
}

// passwordFor derives what is stored of a new password.
func passwordFor(ctx context.Context, password []byte, hash hasher) (salt, verifier []byte, err error) {
	if err = checkPassword(password); err != nil {
		return nil, nil, err
	}
	salt = make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return nil, nil, err
	}
	verifier, err = hash(ctx, salt, password)
	return salt, verifier, err
}

// accountChange runs fn in one transaction for the administrator by, who must
// still be one. Two administrators who change each other follow one another here,
// so the second is no longer allowed to. Whatever fn did, one active administrator
// remains, or nothing is changed.
func accountChange(ctx context.Context, db *sql.DB, by visitor, fn func(*sql.Tx) error) error {
	return tryChange(ctx, db, by, true, fn)
}

// tryChange does the same. Without save it only says whether the change would work,
// so that nobody spends a code on one that is refused.
func tryChange(ctx context.Context, db *sql.DB, by visitor, save bool, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The write comes first. It takes the lock before anything is read.
	if _, err = tx.ExecContext(ctx, "UPDATE access SET enabled=enabled"); err != nil {
		return err
	}
	if by.id != localActor {
		var allowed bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM active_accounts WHERE id=? AND generation=? AND role='administrator')", by.id, by.generation).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return errNotAllowed
		}
	}
	if err = fn(tx); err != nil {
		return err
	}
	var left bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE role='administrator' AND enabled=1)").Scan(&left); err != nil {
		return err
	}
	if !left {
		return ErrLastAdministrator
	}
	if !save {
		return nil
	}
	return tx.Commit()
}

func accountEvent(ctx context.Context, tx *sql.Tx, by, event, id, outcome string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,?)", by, event, id, outcome)
	return err
}

func freeEmail(ctx context.Context, tx *sql.Tx, id, email string) error {
	var taken bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE email=? AND id<>?)", email, id).Scan(&taken)
	if err == nil && taken {
		return site.InField("email", errEmailTaken)
	}
	return err
}

func saveSites(ctx context.Context, tx *sql.Tx, c Account) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM account_sites WHERE account=?", c.ID); err != nil {
		return err
	}
	for _, id := range c.Sites {
		if _, err := tx.ExecContext(ctx, "INSERT INTO account_sites VALUES(?,?)", c.ID, id); err != nil {
			return err
		}
	}
	return nil
}

// changedRights ends what an account may no longer do: its waiting jobs stop and
// every request in progress is refused when it wants to save something. What
// already runs is listed first and may finish.
func changedRights(ctx context.Context, tx *sql.Tx, id string) error {
	for _, step := range []string{
		"DELETE FROM finishing WHERE job NOT IN (SELECT id FROM requests WHERE state IN ('running','background')) AND ?1=?1",
		"INSERT OR IGNORE INTO finishing SELECT id FROM requests WHERE actor=? AND state IN ('running','background')",
		"UPDATE accounts SET generation=generation+1 WHERE id=?",
	} {
		if _, err := tx.ExecContext(ctx, step, id); err != nil {
			return err
		}
	}
	return nil
}

func getAccount(ctx context.Context, tx *sql.Tx, id string) (Account, error) {
	all, err := listAccounts(ctx, tx)
	if err != nil {
		return Account{}, err
	}
	i := slices.IndexFunc(all, func(c Account) bool { return c.ID == id })
	if i < 0 {
		return Account{}, errNoAccount
	}
	return all[i], nil
}

func insertAccount(ctx context.Context, tx *sql.Tx, in Account, salt, verifier []byte) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO accounts(id,name,email,timezone,role,all_sites,salt,verifier) VALUES(?,?,?,?,?,?,?,?)",
		in.ID, in.Name, in.Email, in.TimeZone, in.Role, in.AllSites, salt, verifier); err != nil {
		return err
	}
	return saveSites(ctx, tx, in)
}

func addAccount(ctx context.Context, db *sql.DB, by visitor, in Account, password []byte, hash hasher) (id string, err error) {
	if in, err = in.clean(); err != nil {
		return "", err
	}
	salt, verifier, err := passwordFor(ctx, password, hash)
	if err != nil {
		return "", err
	}
	defer clear(verifier)
	in.ID = uuid.NewString()
	return in.ID, accountChange(ctx, db, by, func(tx *sql.Tx) error { return addIn(ctx, tx, by, in, salt, verifier) })
}

func addIn(ctx context.Context, tx *sql.Tx, by visitor, in Account, salt, verifier []byte) error {
	// Without an email nobody could tell the two apart at the sign-in.
	var unnamed bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE email='')").Scan(&unnamed); err != nil {
		return err
	}
	if unnamed {
		return errUnnamed
	}
	if err := freeEmail(ctx, tx, in.ID, in.Email); err != nil {
		return err
	}
	if err := insertAccount(ctx, tx, in, salt, verifier); err != nil {
		return err
	}
	// The page for the first account is no longer needed.
	if _, err := tx.ExecContext(ctx, "DELETE FROM setup_code"); err != nil {
		return err
	}
	return accountEvent(ctx, tx, by.id, "account.add", in.ID, in.Role)
}

func (s *store) addAccount(ctx context.Context, by visitor, in Account, password []byte, hash hasher) (string, error) {
	return addAccount(ctx, s.db, by, in, password, hash)
}

// changeAccount saves everything about an account except its password. Only
// another role, other sites and Disabled end the waiting jobs of the person.
func (s *store) changeAccount(ctx context.Context, by visitor, in Account) error {
	return accountChange(ctx, s.db, by, func(tx *sql.Tx) error { return changeIn(ctx, tx, by, in) })
}

func changeIn(ctx context.Context, tx *sql.Tx, by visitor, in Account) error {
	in, err := in.clean()
	if err != nil {
		return err
	}
	old, err := getAccount(ctx, tx, in.ID)
	if err != nil {
		return err
	}
	if err = freeEmail(ctx, tx, in.ID, in.Email); err != nil {
		return err
	}
	role, sites, enabled := old.Role != in.Role, old.AllSites != in.AllSites || !slices.Equal(old.Sites, in.Sites), old.Enabled != in.Enabled
	if role || sites || enabled {
		if err = changedRights(ctx, tx, in.ID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE accounts SET name=?,email=?,timezone=?,role=?,all_sites=?,enabled=? WHERE id=?",
		in.Name, in.Email, in.TimeZone, in.Role, in.AllSites, in.Enabled, in.ID); err != nil {
		return err
	}
	if err = saveSites(ctx, tx, in); err != nil {
		return err
	}
	if !in.Enabled {
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE account=?", in.ID); err != nil {
			return err
		}
	}
	for _, v := range []struct {
		changed        bool
		event, outcome string
	}{
		{old.Name != in.Name || old.Email != in.Email || old.TimeZone != in.TimeZone, "account.edit", "success"},
		{role, "account.role", old.Role + "_to_" + in.Role},
		{sites, "account.sites", "success"},
		{enabled && in.Enabled, "account.enable", "success"},
		{enabled && !in.Enabled, "account.disable", "success"},
	} {
		if v.changed {
			if err = accountEvent(ctx, tx, by.id, v.event, in.ID, v.outcome); err != nil {
				return err
			}
		}
	}
	return nil
}

// setPassword gives somebody a new password. Their sessions end and waiting jobs
// stop, because the old password may have been in other hands.
func (s *store) setPassword(ctx context.Context, by visitor, id string, password []byte, hash hasher) error {
	salt, verifier, err := passwordFor(ctx, password, hash)
	if err != nil {
		return err
	}
	defer clear(verifier)
	return accountChange(ctx, s.db, by, func(tx *sql.Tx) error { return passwordIn(ctx, tx, by, id, salt, verifier) })
}

func passwordIn(ctx context.Context, tx *sql.Tx, by visitor, id string, salt, verifier []byte) error {
	if _, err := getAccount(ctx, tx, id); err != nil {
		return err
	}
	if err := changedRights(ctx, tx, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE accounts SET salt=?,verifier=?,failures=0,last_failure=0,retry=0 WHERE id=?", salt, verifier, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE account=?", id); err != nil {
		return err
	}
	return accountEvent(ctx, tx, by.id, "account.password", id, "success")
}

// removeAccount ends an account for good. Its name stays for the audit trail, its
// email is free again. The end dates it set for staging copies go to the
// administrator who removes it, so that no copy stays longer than somebody chose.
func (s *store) removeAccount(ctx context.Context, by visitor, id string) error {
	return accountChange(ctx, s.db, by, func(tx *sql.Tx) error { return s.removeIn(ctx, tx, by, id) })
}

func (s *store) removeIn(ctx context.Context, tx *sql.Tx, by visitor, id string) error {
	old, err := getAccount(ctx, tx, id)
	if err != nil {
		return err
	}
	var generation int64
	if err = tx.QueryRowContext(ctx, "SELECT generation FROM accounts WHERE id=?", id).Scan(&generation); err != nil {
		return err
	}
	heir, next := by.id, by.generation
	if heir == id {
		// Whoever leaves hands them to the administrator who has been here longest.
		err = tx.QueryRowContext(ctx, "SELECT id,generation FROM accounts WHERE role='administrator' AND enabled=1 AND id<>? ORDER BY rowid LIMIT 1", id).Scan(&heir, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLastAdministrator
		} else if err != nil {
			return err
		}
	}
	if err = s.movePolicies(ctx, tx, id, generation, heir, next); err != nil {
		return err
	}
	if err = changedRights(ctx, tx, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO former_accounts VALUES(?,?,unixepoch())", id, cmp.Or(old.Name, old.Email)); err != nil {
		return err
	}
	for _, step := range []string{
		"DELETE FROM sessions WHERE account=?", "DELETE FROM second_factor WHERE account=?",
		"DELETE FROM account_sites WHERE account=?", "DELETE FROM accounts WHERE id=?",
	} {
		if _, err = tx.ExecContext(ctx, step, id); err != nil {
			return err
		}
	}
	return accountEvent(ctx, tx, by.id, "account.remove", id, old.Role)
}
