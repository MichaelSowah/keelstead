// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

var (
	errCompleted = errors.New("this account has an email already")
	errNoFactor  = errors.New("two-factor login is off for this account")
)

// accountRefusal is the answer to a form about an account that cannot be saved.
func (a *authenticator) accountRefusal(ctx context.Context, err error) (management.Response, error) {
	code := ""
	switch {
	case errors.Is(err, errEmailTaken):
		code = "email_taken"
	case errors.Is(err, ErrLastAdministrator):
		code = "last_administrator"
	case errors.Is(err, errUnnamed):
		code = "account_incomplete"
	case errors.Is(err, errNoFactor):
		code = "two_factor_off"
	case errors.Is(err, errCompleted):
		code = "conflict"
	case errors.Is(err, errNoAccount):
		code = "not_found"
	case errors.Is(err, errNotAllowed):
		code = "forbidden"
	case errors.Is(err, sql.ErrNoRows):
		code = "session"
	case site.RefusedField(err) != "":
		code = "invalid"
	default:
		return management.Response{}, err
	}
	res := a.deny(ctx, code)
	res.Field = site.RefusedField(err)
	return res, nil
}

// confirmed ends the transaction of a password and a code that were both right. The
// change itself follows in one of its own, which checks the person again.
func (a *authenticator) confirmed(ctx context.Context, tx *sql.Tx, r management.Request, now time.Time) (management.Response, error) {
	if _, err := liveSession(ctx, tx, digest(r.Session), now); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	} else if err != nil {
		return management.Response{}, err
	}
	return management.Response{Code: "confirmed"}, tx.Commit()
}

// derive waits for its turn: only one password is worked on at a time.
func (a *authenticator) derive(ctx context.Context, password []byte) (salt, verifier []byte, err error) {
	a.hashing.Lock()
	defer a.hashing.Unlock()
	return passwordFor(ctx, password, a.hash)
}

// teamChange does what an administrator asks for. Everything that would be refused
// is found before the password and the code are looked at, so a code is not used up
// by an email that somebody else has.
func (a *authenticator) teamChange(ctx context.Context, r management.Request, id string) (management.Response, error) {
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	by, known := visiting(ctx)
	in, ok := management.ParseAccount(r.Body)
	defer clear(in.NewPassword)
	if !known || !ok || r.Action != management.TeamAdd && !backup.ValidID(in.ID) {
		return a.deny(ctx, "invalid"), nil
	}
	if err := a.checkMember(ctx, r.Action, in); err != nil {
		return a.accountRefusal(ctx, err)
	}
	if r.Action == management.TeamAdd {
		in.ID = uuid.NewString()
	}
	// These stand for the password until it is worth the work to derive it.
	salt, verifier := make([]byte, 16), make([]byte, 32)
	d := digest(r.Session)
	step := func(tx *sql.Tx) error {
		if _, err := stillAllowed(ctx, tx, d, by.id, a.now().Unix()); err != nil {
			return err
		}
		return a.s.teamStep(ctx, tx, by, r.Action, in, salt, verifier)
	}
	if err := tryChange(ctx, a.s.db, by, false, step); err != nil {
		return a.accountRefusal(ctx, err)
	}
	if res, err := a.login(ctx, r, id); err != nil || res.Code != "confirmed" {
		return res, err
	}
	if in.NewPassword != nil {
		var err error
		if salt, verifier, err = a.derive(ctx, in.NewPassword); err != nil {
			return management.Response{}, err
		}
		defer clear(verifier)
	}
	if err := accountChange(ctx, a.s.db, by, step); err != nil {
		return a.accountRefusal(ctx, err)
	}
	return management.Response{Code: "account_saved"}, nil
}

// checkMember checks a form as far as it can be without the accounts. Nobody gets
// all sites or none by accident, so an empty choice is refused.
func (a *authenticator) checkMember(ctx context.Context, action string, in management.AccountInput) error {
	if action == management.TeamAdd || action == management.TeamPassword {
		if err := checkPassword(in.NewPassword); err != nil {
			return err
		}
	}
	if action != management.TeamAdd && action != management.TeamChange {
		return nil
	}
	c, err := member(in).clean()
	if err != nil || c.AllSites {
		return err
	}
	if len(c.Sites) == 0 {
		return site.InField("sites", errors.New("choose at least one site"))
	}
	host, ok := a.queue.host.(ownersHost)
	if !ok {
		return errors.New("the owners of the sites are unknown")
	}
	owners, err := host.ManagementOwners(ctx)
	if err != nil {
		return err
	}
	for _, id := range c.Sites {
		if owners[id] != id { // A copy comes with its site.
			return site.InField("sites", errors.New("unknown site"))
		}
	}
	return nil
}

func member(in management.AccountInput) Account {
	return Account{ID: in.ID, Name: in.Name, Email: in.Email, TimeZone: in.TimeZone, Role: in.Role, AllSites: in.AllSites, Sites: in.Sites, Enabled: true}
}

func (s *store) teamStep(ctx context.Context, tx *sql.Tx, by visitor, action string, in management.AccountInput, salt, verifier []byte) error {
	switch action {
	case management.TeamAdd:
		c, err := member(in).clean()
		if err != nil {
			return err
		}
		return addIn(ctx, tx, by, c, salt, verifier)
	case management.TeamPassword:
		return passwordIn(ctx, tx, by, in.ID, salt, verifier)
	case management.TeamRemove:
		return s.removeIn(ctx, tx, by, in.ID)
	case management.TeamFactorOff:
		return factorOffIn(ctx, tx, by, in.ID)
	}
	c, err := getAccount(ctx, tx, in.ID)
	if err != nil {
		return err
	}
	switch action {
	case management.TeamChange:
		next := member(in)
		if next.Enabled = c.Enabled; next.TimeZone == "" {
			next.TimeZone = c.TimeZone
		}
		c = next
	case management.TeamEnable, management.TeamDisable:
		c.Enabled = action == management.TeamEnable
	default:
		return errors.New("unknown action")
	}
	return changeIn(ctx, tx, by, c)
}

// factorOffIn turns two-factor login off for somebody who lost the phone. Nothing
// else of the account changes.
func factorOffIn(ctx context.Context, tx *sql.Tx, by visitor, id string) error {
	if _, err := getAccount(ctx, tx, id); err != nil {
		return err
	}
	if was, err := changed(tx.ExecContext(ctx, "DELETE FROM second_factor WHERE account=?", id)); err != nil {
		return err
	} else if !was {
		return errNoFactor
	}
	return accountEvent(ctx, tx, by.id, "two_factor.remove", id, "success")
}

// ownAccount changes the account of the person who asks. Only another email and
// another password need the present one.
func (a *authenticator) ownAccount(ctx context.Context, r management.Request, id string) (management.Response, error) {
	var empty management.Response
	if res, err := a.signedIn(ctx, r); err != nil || res.Code != "" {
		return res, err
	}
	v, known := visiting(ctx)
	in, ok := management.ParseAccount(r.Body)
	defer clear(in.NewPassword)
	if !known || !ok {
		return a.deny(ctx, "invalid"), nil
	}
	var email string
	if err := a.s.db.QueryRowContext(ctx, "SELECT email FROM accounts WHERE id=?", v.id).Scan(&email); err != nil {
		return empty, err
	}
	d := digest(r.Session)
	step := ownStep{session: d, email: email}
	confirm := false
	switch r.Action {
	case management.AccountComplete, management.AccountProfile:
		c, err := Account{ID: v.id, Name: in.Name, Email: in.Email, TimeZone: in.TimeZone, Role: RoleAdministrator}.clean()
		if err != nil {
			return a.accountRefusal(ctx, err)
		}
		in.Name, in.Email = c.Name, c.Email
		confirm = r.Action == management.AccountProfile && c.Email != email
	case management.AccountPassword:
		if err := checkPassword(in.NewPassword); err != nil {
			return a.accountRefusal(ctx, err)
		}
		confirm = true
		step.salt, step.verifier = make([]byte, 16), make([]byte, 32)
	}
	change := func(save bool) error { return a.ownChange(ctx, v, r.Action, in, &step, save) }
	if confirm {
		if len(r.Password) == 0 {
			return a.deny(ctx, "reauth_required"), nil
		}
		// No code is asked for here, so the password can come first. Somebody who
		// only has the open session does not hear which emails have an account.
		if res, err := a.login(ctx, r, id); err != nil || res.Code != "confirmed" {
			return res, err
		}
	}
	if r.Action == management.AccountPassword {
		var err error
		if step.salt, step.verifier, err = a.derive(ctx, in.NewPassword); err != nil {
			return empty, err
		}
		defer clear(step.verifier)
	}
	if err := change(true); err != nil {
		return a.accountRefusal(ctx, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, other := range step.ended {
		a.endSessionLocked(other, a.now())
		if other == d {
			return management.Response{Code: "logout_ok"}, nil
		}
	}
	return management.Response{Code: "account_saved"}, nil
}

// ownStep is what one change of the own account needs besides the form. email is
// the one that was there when the request began, and ended are the sessions that the
// change has ended.
type ownStep struct {
	session        [32]byte
	email          string
	salt, verifier []byte
	ended          [][32]byte
}

func (a *authenticator) ownChange(ctx context.Context, v visitor, action string, in management.AccountInput, step *ownStep, save bool) error {
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The write comes first. It takes the lock before anything is read.
	if _, err = tx.ExecContext(ctx, "UPDATE access SET enabled=enabled"); err != nil {
		return err
	}
	if _, err = stillAllowed(ctx, tx, step.session, v.id, a.now().Unix()); err != nil {
		return err
	}
	if err = a.ownIn(ctx, tx, v.id, action, in, step); err != nil || !save {
		return err
	}
	return tx.Commit()
}

func (a *authenticator) ownIn(ctx context.Context, tx *sql.Tx, id, action string, in management.AccountInput, step *ownStep) (err error) {
	event, outcome := "account.edit", "success"
	switch action {
	case management.AccountComplete, management.AccountProfile:
		old, err := getAccount(ctx, tx, id)
		if err != nil {
			return err
		}
		if old.Email != step.email || action == management.AccountComplete && old.Email != "" {
			return errCompleted
		}
		if err = freeEmail(ctx, tx, id, in.Email); err != nil {
			return err
		}
		if action == management.AccountComplete {
			in.TimeZone = old.TimeZone
		}
		if _, err = tx.ExecContext(ctx, "UPDATE accounts SET name=?,email=?,timezone=? WHERE id=?", in.Name, in.Email, in.TimeZone, id); err != nil {
			return err
		}
	case management.AccountPassword:
		event = "account.password"
		if _, err = tx.ExecContext(ctx, "UPDATE accounts SET salt=?,verifier=?,failures=0,last_failure=0,retry=0 WHERE id=?", step.salt, step.verifier, id); err != nil {
			return err
		}
		step.ended, err = endSessions(ctx, tx, id, step.session)
	case management.AccountNotify:
		if event, outcome = "account.notify", "off"; in.Notify {
			outcome = "on"
		}
		_, err = tx.ExecContext(ctx, "UPDATE accounts SET notify=? WHERE id=?", in.Notify, id)
	case management.SessionsEnd:
		event = "sessions.end"
		step.ended, err = endSessions(ctx, tx, id, step.session)
	case management.SessionEnd:
		event = "sessions.end"
		step.ended, err = a.endOne(ctx, tx, id, in.ID)
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		return err
	}
	return accountEvent(ctx, tx, id, event, id, outcome)
}

// sessionName names a session in the list without telling anything that opens it.
func (a *authenticator) sessionName(d []byte) string {
	return base64.RawURLEncoding.EncodeToString(a.s.mac("session/name", d))[:22]
}

func (a *authenticator) endOne(ctx context.Context, tx *sql.Tx, account, name string) ([][32]byte, error) {
	all, err := a.ownSessions(ctx, tx, account, a.now())
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.ID == name {
			_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", s.digest)
			return [][32]byte{[32]byte(s.digest)}, err
		}
	}
	return nil, errNoAccount
}

type ownSession struct {
	management.OwnSession
	digest []byte
}

func (a *authenticator) ownSessions(ctx context.Context, q querier, account string, now time.Time) ([]ownSession, error) {
	rows, err := q.QueryContext(ctx, "SELECT digest,browser,address,seen FROM sessions WHERE account=? AND "+goesOn+" ORDER BY seen DESC,issued DESC,digest", account, now.Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ownSession
	for rows.Next() {
		var s ownSession
		var seen int64
		if err = rows.Scan(&s.digest, &s.Browser, &s.Address, &seen); err != nil {
			return nil, err
		}
		s.ID, s.LastUsed = a.sessionName(s.digest), time.Unix(seen, 0).UTC().Format(time.RFC3339)
		out = append(out, s)
	}
	return out, rows.Err()
}

// shownBrowser keeps the short name of a browser that the HTTP side made.
func shownBrowser(name string) string {
	if len(name) > 64 || !plainText(name) {
		return ""
	}
	return name
}

func shownAddress(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return ""
	}
	return ip.Unmap().WithZone("").String()
}

// keptHost knows what stays when somebody leaves, and whether an email can be sent.
type keptHost interface {
	ManagementKeptAccess(context.Context) ([]management.KeptAccess, error)
	ManagementEmailReady(context.Context) (bool, error)
}

// accountsRead answers the pages Account settings and Users & roles.
func (a *authenticator) accountsRead(ctx context.Context, r management.Request, v visitor) (res management.Response, err error) {
	host, ok := a.queue.host.(keptHost)
	if !ok {
		return res, errors.New("the accounts of the sites are unavailable")
	}
	switch r.Action {
	case management.TeamResources:
		list := management.KeptAccessList{Items: []management.KeptAccess{}}
		if list.Items, err = host.ManagementKeptAccess(ctx); err != nil {
			return res, err
		}
		owners, ok := a.queue.host.(ownersHost)
		if !ok {
			return res, errors.New("the owners of the sites are unknown")
		}
		of, err := owners.ManagementOwners(ctx)
		if err != nil {
			return res, err
		}
		for i, k := range list.Items {
			list.Items[i].SiteID = of[k.EnvironmentID]
		}
		res.KeptAccess = &list
	case management.TeamRead:
		all, err := a.s.accounts(ctx)
		if err != nil {
			return res, err
		}
		res.Team = &management.Team{Items: []management.Member{}}
		for _, c := range all {
			res.Team.Items = append(res.Team.Items, management.Member{ID: c.ID, Name: c.Name, Email: c.Email, TimeZone: c.TimeZone, Role: c.Role,
				AllSites: c.AllSites, Sites: c.Sites, Enabled: c.Enabled, TwoFactor: c.TwoFactor})
		}
	case management.AccountRead:
		own := management.OwnAccount{Sites: []string{}, Sessions: []management.OwnSession{}}
		if err = a.s.db.QueryRowContext(ctx, "SELECT notify FROM accounts WHERE id=?", v.id).Scan(&own.Notify); err != nil {
			return res, err
		}
		if own.EmailReady, err = host.ManagementEmailReady(ctx); err != nil {
			return res, err
		}
		for id, production := range v.own {
			if id == production {
				own.Sites = append(own.Sites, id)
			}
		}
		current := digest(r.Session)
		sessions, err := a.ownSessions(ctx, a.s.db, v.id, a.now())
		if err != nil {
			return res, err
		}
		for _, s := range sessions {
			s.Current = [32]byte(s.digest) == current
			own.Sessions = append(own.Sessions, s.OwnSession)
		}
		res.Account = &own
	}
	return res, err
}
