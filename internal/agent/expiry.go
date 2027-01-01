// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/keelstead/keelstead/internal/inspect"
)

var expiryDays = map[string]int64{"stage-expire-7": 7, "stage-expire-14": 14, "stage-expire-30": 30, "stage-expire-off": 0}

const policyRecorded = "policy recorded"
const proofSeparator = " expiry-v1:"

// Success is an authorization, unlike an accepted request. Cover the
// exact signed job, its final state and the public part of its result.
func (s *store) expiryResult(a actionRow, state, info string) string {
	data, _ := json.Marshal([]any{a.signature(s), state, info})
	return info + proofSeparator + base64.RawURLEncoding.EncodeToString(s.mac("expiry/completion/v1", data))
}
func (s *store) provenExpiry(a actionRow) bool {
	info, _, ok := strings.Cut(a.Outcome, proofSeparator)
	return ok && a.State == Success && info == policyRecorded && hmac.Equal([]byte(a.Outcome), []byte(s.expiryResult(a, a.State, info)))
}

// Only store.finish can create the proof. One transaction authenticates
// the running request and commits both the state and the mirrored result.
func (s *store) finishExpiry(id string, res Result) error {
	if res.State != Success || res.Info != policyRecorded {
		return errAction
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(actionJobs+" AND id=? AND state='running' AND started<>'' AND finished='' AND payload IS NOT NULL", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return errAction
	}
	a, err := verifiedRow(rows, s)
	if err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	if _, ok := expiryDays[a.Operation]; !ok {
		return errAction
	}
	r, err := tx.Exec(`UPDATE requests SET state=?,result=?,finished=?,step='done',payload=NULL
 WHERE id=? AND state='running' AND finished='' AND EXISTS (
 SELECT 1 FROM api_actions WHERE job=? AND actor=? AND operation=? AND state='running' AND inputs=? AND generation=? AND accepted=?)`,
		res.State, s.expiryResult(a, res.State, res.Info), now(), id, id, a.Actor, a.Operation, a.Inputs, a.Generation, a.Accepted)
	if err != nil {
		return err
	}
	if n, e := r.RowsAffected(); e != nil || n != 1 {
		return errAction
	}
	return tx.Commit()
}

type expiryFacts struct {
	server, inventory, parent, stage, baseline string
	revision                                   int64
}

func (f expiryFacts) inputs(s *store, a actionRow) []byte {
	return s.policyInputs(a.Operation, f.stage, a.Domain, a.Revision, policyDigest(f, a))
}
func policyDigest(f expiryFacts, a actionRow) string {
	data, _ := json.Marshal([]any{a.Operation, a.Server, a.Inventory, f.parent, f.stage, f.baseline, a.Revision})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (s *store) policyInputs(op, stage, domain string, rev int64, plan string) []byte {
	data, _ := json.Marshal([]any{op, stage, domain, rev, plan})
	return s.mac("expiry/inputs/v1", data)
}

// Read the latest accepted decision, including failed and waiting changes.
// Scope, signature and the linked action must match in the same snapshot.
func (s *store) expiry(ctx context.Context, tx *sql.Tx, f expiryFacts) (string, int64, error) {
	people, e := generations(ctx, tx)
	if e != nil {
		return "", 0, e
	}
	const filter = "operation GLOB 'stage-expire-*' AND json_extract(binding,'$.Environment')=?"
	var pending bool
	if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM requests WHERE "+filter+" AND state IN "+unfinishedStates+")", f.stage).Scan(&pending); e != nil {
		return "", 0, e
	}
	if pending {
		return "pending", 0, nil
	}
	if e := actionPairs(ctx, inspect.Queries(tx)); e != nil {
		return "", 0, e
	}
	rows, e := tx.QueryContext(ctx, actionJobs+" AND "+filter+" ORDER BY rowid", f.stage)
	if e != nil {
		return "", 0, e
	}
	defer rows.Close()
	var winner actionRow
	for rows.Next() {
		a, e := verifiedRow(rows, s)
		if e != nil {
			return "", 0, e
		}
		if _, known := expiryDays[a.Operation]; !known || a.Accepted <= winner.Accepted || a.Server != f.server || a.Inventory != f.inventory || people[a.Actor] != 0 && a.Generation > people[a.Actor] ||
			!hmac.Equal(a.Inputs, f.inputs(s, a)) {
			return "", 0, errAction
		}
		winner = a
	}
	if e = rows.Err(); e != nil {
		return "", 0, e
	}
	if winner.Job == "" {
		return "manual", 0, nil
	}
	if !s.provenExpiry(winner) {
		return "renew", 0, nil
	}
	days := expiryDays[winner.Operation]
	if days == 0 {
		return "manual", 0, nil
	}
	if e = rows.Close(); e != nil {
		return "", 0, e
	}
	if _, answers, e := s.policyOwner(ctx, tx, winner); e != nil || !answers {
		return "renew", 0, e
	}
	return winner.Job, winner.Accepted + 86400*days, nil
}

// Called in the admission transaction, after replay. A wall-clock tie
// must never order a cancellation behind an enrollment by random job ID.
func expiryAdmission(ctx context.Context, tx *sql.Tx, stage string, accepted int64) error {
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(accepted),0) FROM api_actions
 WHERE environment=? AND operation GLOB 'stage-expire-*'`, stage).Scan(&last); err != nil {
		return err
	}
	if accepted <= last {
		return errAction
	}
	return nil
}

// The caller obtains the pair under the host writer. Only the current
// revisions can be used in a claim. The enrollment revision is historical.
func (s *store) duePolicy(ctx context.Context, tx *sql.Tx, f expiryFacts, p Pair, now int64) (string, []byte, error) {
	if p.Stage != f.stage || p.Production != f.parent || p.StageRevision != f.revision || p.ProductionRevision < 1 || p.Baseline != f.baseline || p.Version != 1 {
		return "", nil, errAction
	}
	policy, deadline, e := s.expiry(ctx, tx, f)
	if e != nil {
		return "", nil, e
	}
	if deadline <= 0 || deadline > now || now-deadline > expiryWindowSeconds {
		return "", nil, errAction
	}
	owner := actionRow{Job: policy}
	var ready bool
	e = tx.QueryRowContext(ctx, `SELECT actor,generation,NOT (SELECT paused FROM control) AND NOT EXISTS(SELECT 1 FROM dispatch_block)
 FROM api_actions WHERE job=?`, policy).Scan(&owner.Actor, &owner.Generation, &ready)
	if e != nil {
		return "", nil, e
	}
	who, answers, e := s.policyOwner(ctx, tx, owner)
	if e != nil {
		return "", nil, e
	}
	if !ready || !answers {
		return "", nil, errAction
	}
	return policy, s.claimKey(who.Actor, policy), nil
}

// generations has every account, also one that may not sign in now.
func generations(ctx context.Context, tx *sql.Tx) (map[string]int64, error) {
	rows, e := tx.QueryContext(ctx, "SELECT id,generation FROM accounts")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var generation int64
		if e = rows.Scan(&id, &generation); e != nil {
			return nil, e
		}
		out[id] = generation
	}
	return out, rows.Err()
}

// policySeal binds the new owner of a policy to it, as the signature of a job does
// for the first one.
func (s *store) policySeal(policy, account string, generation int64) []byte {
	data, _ := json.Marshal([]any{policy, account, generation})
	return s.mac("expiry/owner/v1", data)
}

// policyOwner says in whose name the end date of a copy counts: the person who
// set it, or the administrator who removed that person. answers is false when the
// account changed since then.
func (s *store) policyOwner(ctx context.Context, tx *sql.Tx, a actionRow) (owner actionRow, answers bool, err error) {
	owner = actionRow{Job: a.Job, Actor: a.Actor, Generation: a.Generation}
	var seal []byte
	var account string
	var generation int64
	err = tx.QueryRowContext(ctx, "SELECT account,generation,seal FROM expiry_owners WHERE policy=?", a.Job).Scan(&account, &generation, &seal)
	switch {
	case err == nil:
		if !hmac.Equal(seal, s.policySeal(a.Job, account, generation)) {
			return owner, false, errAction
		}
		owner.Actor, owner.Generation = account, generation
	case !errors.Is(err, sql.ErrNoRows):
		return owner, false, err
	}
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM active_accounts WHERE id=? AND generation=?)", owner.Actor, owner.Generation).Scan(&answers)
	return owner, answers, err
}

// movePolicies hands the end dates that one person set to another account, in the
// transaction that removes the first. A date that no longer counted stays so.
func (s *store) movePolicies(ctx context.Context, tx *sql.Tx, from string, generation int64, to string, next int64) error {
	rows, e := tx.QueryContext(ctx, `SELECT a.job FROM api_actions a LEFT JOIN expiry_owners o ON o.policy=a.job
 WHERE a.operation GLOB 'stage-expire-*' AND a.state='succeeded' AND coalesce(o.account,a.actor)=? AND coalesce(o.generation,a.generation)=?`, from, generation)
	if e != nil {
		return e
	}
	defer rows.Close()
	var policies []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return e
		}
		policies = append(policies, id)
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	for _, id := range policies {
		if _, e = tx.ExecContext(ctx, `INSERT INTO expiry_owners VALUES(?,?,?,?)
 ON CONFLICT(policy) DO UPDATE SET account=excluded.account,generation=excluded.generation,seal=excluded.seal`, id, to, next, s.policySeal(id, to, next)); e != nil {
			return e
		}
	}
	return nil
}
