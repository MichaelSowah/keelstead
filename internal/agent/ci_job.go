// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// CIActor stands for CI in the queue. The key itself is in the request and in
// the audit log. It has the form of an ID, so an agent of an earlier version
// reads such a job as one of an operator that it does not know, and does not
// run it.
const CIActor = "c1000000-0000-4000-8000-000000000001"

// CIDeployment is all that CI can ask of the agent: one version of one site,
// from files that passed their check or as an image. The host decides the rest
// when the job starts.
type CIDeployment struct {
	Site, Key    string
	Files, Image string `json:",omitempty"`
}

func (d CIDeployment) valid() bool {
	return backup.ValidID(d.Site) && site.Fingerprint(d.Key) && (d.Files == "") != (d.Image == "") &&
		(d.Files == "" || backup.ValidID(d.Files)) && (d.Image == "" || site.Image(d.Image) == nil)
}

// sealedCI is the counterpart of validSealed for this actor.
func sealedCI(r Request) bool {
	if r.CI == nil || !r.CI.valid() || r.Operation != "update" || r.Domain == "" {
		return false
	}
	r.CI, r.Operation = nil, "backup"
	return r.Validate() == nil
}

type ciJobHost interface {
	// BindPush makes the request of the agent. It only looks the site up: the job
	// asks the key and everything else itself when it starts.
	BindPush(ctx context.Context, id string, in CIDeployment) (Request, Binding, error)
}

// SubmitCI queues one version. Asked again with the same ID, it returns the same
// job. Every other refusal is a Refusal, and nothing was changed.
func (q *Queue) SubmitCI(id string, in CIDeployment) (Job, error) {
	if !backup.ValidID(id) || !in.valid() {
		return Job{}, errors.New("invalid queue operation or parameters")
	}
	h, ok := q.host.(ciJobHost)
	if !ok {
		return Job{}, errors.New("CI deployments unavailable")
	}
	s := q.store
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if j, found, err := s.pushed(id, in); found || err != nil {
		return j, err
	}
	r, b, err := h.BindPush(ctx, id, in)
	if err != nil {
		return Job{}, err
	}
	if r.ID != id || r.CI == nil || *r.CI != in || b.Environment != in.Site || b.Action != "" || !validSealed(r, CIActor) || !backup.ValidID(b.Server) || !backup.ValidID(b.Inventory) {
		return Job{}, errAction
	}
	open := q.openReleases()
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.stopping:
		return Job{}, Refusal("agent_stopping")
	case q.paused:
		return Job{}, Refusal("dispatch_paused")
	case q.reason != "":
		return Job{}, Refusal("dispatch_blocked")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	if err = siteFree(ctx, tx, r.Operation, in.Site, r.Domain, b, open); err != nil {
		return Job{}, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return Job{}, err
	}
	v := actionRow{Actor: CIActor, KeyHash: s.mac("ci/request", []byte(id)), Job: id, Generation: 1, Operation: r.Operation, Server: b.Server, Inventory: b.Inventory,
		Environment: &in.Site, Domain: r.Domain, Revision: r.ExpectedRevision, Inputs: s.pushedInputs(in), Accepted: time.Now().Unix(), State: "queued"}
	if delay, e := actionDelay(ctx, tx, v, b, open); e != nil {
		return Job{}, e
	} else if delay > 0 {
		return Job{}, Refusal("change_pending")
	}
	v.Fingerprint = s.requestFingerprint(v.Actor, b.Environment, r, data)
	b.Action = v.stamp(s)
	if err = v.insert(ctx, tx); err != nil {
		return Job{}, err
	}
	if err = s.insert(ctx, tx, v.Actor, r, b, data); err != nil {
		return Job{}, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE audit SET request=? WHERE job=? AND event='update.accepted'", in.Key, id); err != nil {
		return Job{}, err
	}
	if err = tx.Commit(); err != nil {
		return Job{}, err
	}
	q.notify()
	return s.lookup(id)
}

// pushed finds the job of an earlier try.
func (s *store) pushed(id string, in CIDeployment) (Job, bool, error) {
	j, err := s.lookup(id)
	if errors.Is(err, sql.ErrNoRows) {
		return j, false, nil
	}
	if err != nil {
		return j, false, err
	}
	var inputs []byte
	if err = s.db.QueryRow("SELECT inputs FROM api_actions WHERE job=? AND actor='"+CIActor+"'", id).Scan(&inputs); err != nil || !hmac.Equal(inputs, s.pushedInputs(in)) {
		return Job{}, false, errors.New("request ID already used for other inputs")
	}
	return j, true, nil
}

func (s *store) pushedInputs(in CIDeployment) []byte {
	data, _ := json.Marshal(in)
	return s.mac("ci/input", data)
}

// siteFree refuses a change of a site with another one before it, or with one
// that somebody has to look at first.
func siteFree(ctx context.Context, tx retryReader, op, environment, domain string, b Binding, open map[string]bool) error {
	var held bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+holdsSQL+`) WHERE ?4 OR whole OR (operation<>'register' AND (environment IN ('',?1,?2) OR stage IN (?1,?2))) OR domain=?3 OR claim=?3)`, environment, b.peer(), domain, wholeAction(op)).Scan(&held); err != nil {
		return err
	}
	if held {
		return Refusal("review_hold")
	}
	// Both changes were reviewed against the same state, so the second
	// could only fail later. Work that changes no release may still wait. A
	// changed variable waits for a deployment, and nothing waits for it then.
	variable := management.VariableAction(op)
	if claimPhase(op) != "update" && (dataPhase(op) != "" || management.ExpiryAction(op)) {
		return nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE state IN `+unfinishedStates+`
 AND operation NOT IN ('rollback','backup',`+longOps+`) AND actor<>'local-root' AND json_extract(binding,'$.Environment')=?1
 AND operation NOT LIKE 'stage-expire-%' AND NOT (?2 AND operation IN (`+deploymentOps+`)) AND (?2 OR NOT `+heldSQL("?3,'$.open'")+`))`, environment, variable, blockers{Open: open}.json()).Scan(&held); err != nil {
		return err
	}
	if held {
		return Refusal("change_pending")
	}
	return nil
}

// endPushes ends what waited for an agent of another version. CI runs again, so
// nobody has to cancel it by hand.
const endPushes = `UPDATE requests SET state='cancelled',step='done',result='interrupted',finished=?,payload=NULL WHERE state='queued' AND actor IN ('` + CIActor + `','` + OwnActor + `') AND version<>?`
