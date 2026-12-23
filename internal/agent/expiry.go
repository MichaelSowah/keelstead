// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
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
	var actor string
	var enabled bool
	var generation int64
	if e := tx.QueryRowContext(ctx, "SELECT id,enabled,generation FROM operator").Scan(&actor, &enabled, &generation); e != nil {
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
		if _, known := expiryDays[a.Operation]; !known || a.Accepted <= winner.Accepted || a.Server != f.server || a.Inventory != f.inventory || a.Actor != actor || a.Generation > generation ||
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
	if !enabled || winner.Generation != generation {
		return "renew", 0, nil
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
	var actor string
	var ready bool
	e = tx.QueryRowContext(ctx, `SELECT id,enabled AND NOT (SELECT paused FROM control) AND NOT EXISTS(SELECT 1 FROM dispatch_block) FROM operator`).Scan(&actor, &ready)
	if e != nil {
		return "", nil, e
	}
	if !ready {
		return "", nil, errAction
	}
	return policy, s.mac("expiry/claim/v1", []byte(actor+"/"+policy)), nil
}
