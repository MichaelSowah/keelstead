// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

type expiryHost interface {
	RetirementSnapshot(context.Context, string) (management.DeploymentPlan, Binding, error)
}

const expiryWindowSeconds = 300

var expiryAnchor = time.Now()

func stableExpiryClock(at time.Time) bool {
	delta := at.UnixNano() - expiryAnchor.UnixNano() - int64(at.Sub(expiryAnchor))
	return delta < int64(2*time.Second) && delta > -int64(2*time.Second)
}

const expiryOff = "stage-expire-off"
const timedRetire = "stage-retire"

func (s *store) claimKey(actor, policy string) []byte {
	return s.mac("expiry/claim/v1", []byte(actor+"/"+policy))
}

func (s *store) describeExpiry(ctx context.Context, p *management.Staging, now int64) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	f := expiryFacts{server: p.Server, inventory: p.Inventory, parent: p.ParentID, stage: p.CopyID, baseline: p.Clone}
	policy, due, e := s.expiry(ctx, tx, f)
	if e != nil {
		p.Expiry = "renew"
		return ctx.Err()
	}
	p.Expiry, p.Deadline = policy, due
	if due == 0 {
		return nil
	}
	p.Expiry = "scheduled"
	claim, status, e := s.claimOf(ctx, tx, f.stage, policy)
	switch {
	case e != nil:
		return e
	case claim != "":
		p.Expiry = "blocked"
		if !terminal(status) {
			p.Expiry = "retiring"
		}
	case due <= now:
		p.Expiry = "overdue"
		var held bool
		if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit WHERE event='stage-expiry.blocked' AND request=?)", policy).Scan(&held); e != nil {
			return e
		}
		if held {
			p.Expiry = "blocked"
		}
	}
	return nil
}

// claimOf finds the automatic retirement that a policy started, whoever answered
// for the policy then.
func (s *store) claimOf(ctx context.Context, tx *sql.Tx, stage, policy string) (job, state string, err error) {
	rows, err := tx.QueryContext(ctx, "SELECT job,state,actor,key_hash FROM api_actions WHERE operation='stage-retire' AND environment=?", stage)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, now, actor string
		var key []byte
		if err = rows.Scan(&id, &now, &actor, &key); err != nil {
			return "", "", err
		}
		if hmac.Equal(key, s.claimKey(actor, policy)) {
			return id, now, rows.Err()
		}
	}
	return "", "", rows.Err()
}

// Withdraw a queued automatic retirement in the same transaction as
// acceptance of Manual. A running claim must pass the intent gate below.
// No manually confirmed retirement can be withdrawn by a policy change.
func (q *Queue) fenceClaim(ctx context.Context, tx *sql.Tx, v actionRow) (string, error) {
	var policy string
	e := tx.QueryRowContext(ctx, `SELECT job FROM api_actions WHERE environment=? AND operation GLOB 'stage-expire-*' ORDER BY accepted DESC LIMIT 1`, v.Environment).Scan(&policy)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	id, state, e := q.store.claimOf(ctx, tx, *v.Environment, policy)
	if e != nil || id == "" || terminal(state) {
		return "", e
	}
	if state == "running" {
		if q.intentID == id || q.active == nil || q.active.ID != id {
			return "", errClaimed
		}
		return "", nil
	}
	ok, e := changed(tx.ExecContext(ctx, `UPDATE requests SET state='cancelled',step='done',result='cancelled before execution',finished=?,payload=NULL WHERE id=? AND `+withdrawable, now(), id))
	if e != nil || !ok {
		return "", errClaimed
	}
	return id, nil
}

func expiryScope(b Binding) expiryFacts {
	p := b.Pair
	return expiryFacts{b.Server, b.Inventory, p.Production, p.Stage, p.Baseline, p.StageRevision}
}

func (s *store) retireInputs(policy string, p Pair, r Request) []byte {
	p.Signature = nil
	data, _ := json.Marshal([]any{policy, p, r})
	return s.mac("expiry/retire/v1", data)
}

func (q *Queue) claimExpiry(ctx context.Context, policy string, p management.DeploymentPlan, b Binding, at int64) error {
	if b.Pair == nil || b.Pair.Stage != b.Environment || p.Continuing || p.Action != timedRetire || p.Revision != b.Pair.StageRevision || !backup.ValidID(policy) {
		return errAction
	}
	if !q.lockForRead(ctx) {
		return errAction
	}
	defer q.mu.Unlock()
	if q.stopping || q.paused || q.reason != "" {
		return errAction
	}
	s := q.store
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	current, key, e := s.duePolicy(ctx, tx, expiryScope(b), *b.Pair, at)
	if e != nil || current != policy {
		return errAction
	}
	a := actionRow{Job: policy}
	if e = tx.QueryRowContext(ctx, "SELECT actor,generation FROM api_actions WHERE job=?", policy).Scan(&a.Actor, &a.Generation); e != nil {
		return e
	}
	if a, _, e = s.policyOwner(ctx, tx, a); e != nil {
		return e
	}
	a.Job = ""
	if claimed, _, e := s.claimOf(ctx, tx, b.Environment, policy); e != nil || claimed != "" {
		return e
	}
	var busy bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE state IN `+unfinishedStates+` AND
 (`+wholeSQL+` OR json_extract(binding,'$.Environment') IN (?1,?2) OR `+peerSQL+` IN (?1,?2)))
 OR EXISTS(SELECT 1 FROM (`+holdsSQL+`) WHERE whole OR environment IN ('',?1,?2) OR stage IN (?1,?2))
 OR EXISTS(SELECT 1 FROM audit WHERE request=?3 AND event='stage-expiry.blocked')`, b.Environment, b.Pair.Production, policy).Scan(&busy); e != nil || busy {
		return errAction
	}
	r := Request{ID: uuid.NewString(), Operation: timedRetire, Domain: p.Domain, ExpectedRevision: p.Revision, Selection: &management.Selection{Policy: policy}, PlanDigest: p.Plan}
	if !validSealed(r, a.Actor) {
		return errAction
	}
	raw, _ := json.Marshal(r)
	a.Server, a.Inventory, a.Environment, a.Domain, a.Revision = b.Server, b.Inventory, &b.Environment, r.Domain, p.Revision
	a.KeyHash, a.Job, a.Operation, a.Accepted, a.State = key, r.ID, r.Operation, at, "queued"
	a.Fingerprint = s.requestFingerprint(a.Actor, b.Environment, r, raw)
	a.Inputs = s.retireInputs(policy, *b.Pair, r)
	if delay, e := actionDelay(ctx, tx, a, b, nil); e != nil || delay != 0 {
		return errAction
	}
	pair := *b.Pair
	pair.Signature = pair.seal(s, a)
	b.Action, b.Pair = a.stamp(s), &pair
	if !b.validPair(a, s) {
		return errAction
	}
	if e = a.insert(ctx, tx); e != nil {
		return e
	}
	if e = s.insert(ctx, tx, a.Actor, r, b, raw); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO audit(actor,event,target,revision,request,job,outcome) VALUES(?,'stage-expiry.claimed',?,?,?,?,'queued')`, a.Actor, b.Environment, p.Revision, policy, r.ID); e != nil {
		return e
	}
	if e = tx.Commit(); e == nil {
		q.notify()
	}
	return e
}

type intentGateKey struct{}
type intentGate func(func() error) error

// CommitRetirement wraps only BeginRetirement, never the slow drain or cleanup.
func CommitRetirement(ctx context.Context, timed bool, commit func() error) error {
	if !timed {
		return commit()
	}
	gate, ok := ctx.Value(intentGateKey{}).(intentGate)
	if !ok {
		return errAction
	}
	return gate(commit)
}

func (q *Queue) expiryIntent(j Job, r Request, at int64, commit func() error) error {
	if j.Pair == nil || r.Selection == nil || r.Selection.Policy == "" {
		return errAction
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !q.lockForRead(ctx) {
		return errAction
	}
	defer q.mu.Unlock()
	if q.stopping || q.paused || q.reason != "" || q.active == nil || q.active.ID != j.ID || q.intentID == j.ID {
		return errAction
	}
	s := q.store
	// Keep the generation fence until BeginRetirement returns, even if
	// the read budget expires while the inventory commit is syncing.
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Serialize password resets and revocation from a separate root CLI
	// connection with the short inventory intent transaction.
	if _, e = tx.ExecContext(ctx, "UPDATE control SET paused=paused WHERE singleton=1"); e != nil {
		return e
	}
	policy, key, e := s.duePolicy(ctx, tx, expiryScope(j.Binding), *j.Pair, at)
	if e != nil || policy != r.Selection.Policy {
		return errAction
	}
	rows, e := tx.QueryContext(ctx, actionJobs+" AND id=? AND state='running'", j.ID)
	if e != nil {
		return e
	}
	defer rows.Close()
	if !rows.Next() {
		return errAction
	}
	a, e := verifiedRow(rows, s)
	if e != nil || !hmac.Equal(a.KeyHash, key) || !hmac.Equal(a.Inputs, s.retireInputs(policy, *j.Pair, r)) {
		return errAction
	}
	if e = rows.Close(); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	q.intentID = j.ID
	return commit()
}

type deadlineCandidate struct {
	stage, policy string
	due           int64
}

// Use the queue as an index only. The claim re-reads the authenticated
// winner and both current revisions. Skip terminal and claimed policies so
// a stopped copy cannot monopolise a poll. Ignore superseded enrollments.
func (q *Queue) deadlines(ctx context.Context, at int64) (items []deadlineCandidate, err error) {
	rows, e := q.store.db.QueryContext(ctx, `WITH ranked AS (
 SELECT environment,job,state,operation,accepted+86400*(CASE operation
 WHEN 'stage-expire-7' THEN 7 WHEN 'stage-expire-14' THEN 14 WHEN 'stage-expire-30' THEN 30 END) AS due,
 row_number() OVER(PARTITION BY environment ORDER BY accepted DESC) AS n
 FROM api_actions WHERE operation GLOB 'stage-expire-*' AND EXISTS(SELECT 1 FROM active_accounts o
 LEFT JOIN expiry_owners t ON t.policy=api_actions.job WHERE o.id=coalesce(t.account,api_actions.actor) AND o.generation=coalesce(t.generation,api_actions.generation)))
 SELECT environment,job,due FROM ranked WHERE n=1 AND state='succeeded' AND due<=?
 AND NOT EXISTS(SELECT 1 FROM audit a WHERE a.request=ranked.job AND a.event IN ('stage-expiry.claimed','stage-expiry.blocked'))
 ORDER BY due,job LIMIT 16`, at)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var v deadlineCandidate
		if e = rows.Scan(&v.stage, &v.policy, &v.due); e != nil {
			return nil, e
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
func (q *Queue) blockDeadline(ctx context.Context, c deadlineCandidate, reason string) {
	_, _ = q.store.db.ExecContext(ctx, `INSERT INTO audit(actor,event,target,revision,request,job,outcome)
 SELECT actor,'stage-expiry.blocked',environment,revision,job,job,? FROM api_actions
 WHERE job=? AND environment=? AND NOT EXISTS(SELECT 1 FROM audit WHERE request=? AND event IN ('stage-expiry.claimed','stage-expiry.blocked'))`, reason, c.policy, c.stage, c.policy)
}
func (q *Queue) checkDeadline(ctx context.Context, h expiryHost, c deadlineCandidate, now time.Time, synced bool) {
	// Do not resurrect an overdue authorization after losing audit continuity.
	// A long outage requires explicit renewal. No catch-up batch after downtime.
	if !synced || now.Unix() < c.due || now.Unix()-c.due > expiryWindowSeconds {
		q.blockDeadline(ctx, c, "clock")
		return
	}
	var continuity bool
	if e := q.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM audit WHERE at<?)", c.due).Scan(&continuity); e != nil || !continuity {
		q.blockDeadline(ctx, c, "history")
		return
	}
	claim, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, b, e := h.RetirementSnapshot(claim, c.stage)
	if e == nil {
		e = q.claimExpiry(claim, c.policy, p, b, now.Unix())
	}
	if e != nil {
		q.blockDeadline(ctx, c, "unavailable")
	}
}
func (q *Queue) expiryLoop(ctx context.Context) error {
	h, ok := q.host.(expiryHost)
	if !ok {
		<-ctx.Done()
		return nil
	}
	for ctx.Err() == nil {
		at := time.Now()
		synced := clockSynced() && stableExpiryClock(at)
		items, e := q.deadlines(ctx, at.Unix())
		if e == nil {
			for _, c := range items {
				q.checkDeadline(ctx, h, c, at, synced)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(15 * time.Second):
		}
	}
	return nil
}

// Annotate only the visible sites. Keep the claim path independent from
// this bounded advisory projection. Neither proof nor actor leaves the agent.
func (s *store) policyAlerts(ctx context.Context, items []management.SiteItem, now int64) error {
	positions := map[string]int{}
	ids := []string{}
	for i, v := range items {
		if v.Environment == "staging" {
			positions[v.ID] = i
			ids = append(ids, v.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	raw, _ := json.Marshal(ids)
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	rows, e := tx.QueryContext(ctx, actionJobs+` AND id IN (
 SELECT job FROM (SELECT job,row_number() OVER(PARTITION BY environment ORDER BY accepted DESC) AS n
 FROM api_actions WHERE operation GLOB 'stage-expire-*' AND environment IN (SELECT value FROM json_each(?))) WHERE n=1)`, string(raw))
	if e != nil {
		return e
	}
	defer rows.Close()
	var policies []actionRow
	for rows.Next() {
		a, e := verifiedRow(rows, s)
		if e != nil || a.Environment == nil {
			return errAction
		}
		policies = append(policies, a)
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	for _, a := range policies {
		i, ok := positions[*a.Environment]
		if !ok {
			return errAction
		}
		days, known := expiryDays[a.Operation]
		if !terminal(a.State) {
			continue
		}
		_, answers, e := s.policyOwner(ctx, tx, a)
		if e != nil {
			return errAction
		}
		if !known || !s.provenExpiry(a) || days > 0 && !answers {
			items[i].ExpiryAlert = "renew"
		} else if days > 0 && a.Accepted+days*86400 <= now {
			items[i].ExpiryAlert = "overdue"
		}
	}
	return nil
}
