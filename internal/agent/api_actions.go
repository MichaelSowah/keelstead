// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type actionHost interface {
	ManagementRegistration(context.Context, management.Application) (management.RegistrationPlan, Binding, error)
	ManagementRollback(context.Context, string) (management.RollbackPlan, Binding, error)
}

var ErrActionSchema = errors.New("registration requires inventory 27")

// Local queue submission never accepts either the registration operation
// or browser-only fields. Only the admission transaction creates these.
func validSealed(r Request, actor string) bool {
	if actor == localActor || r.Operation == "backup" {
		return r.Validate() == nil
	}
	if !backup.ValidID(actor) || !management.PlanHash.MatchString(r.PlanDigest) {
		return false
	}
	r.PlanDigest = ""
	if r.Publish && r.Operation != "stage-promote" && r.Operation != "activate" && r.Operation != "rollback" {
		return false
	}
	r.Publish = false
	if management.DeploymentAction(r.Operation) {
		if r.Selection == nil || r.Domain == "" {
			return false
		}
		sel := *r.Selection
		if r.Operation == "stage-retire" && sel.Policy != "" {
			if !backup.ValidID(sel.Policy) {
				return false
			}
			sel.Policy = ""
		}
		if r.Operation == copyUploads {
			if sel.StageDomain == "" {
				return false
			}
			sel.StageDomain = ""
		}
		if management.ScheduleAction(r.Operation) {
			if sel.Timer == nil {
				return false
			}
			sel.Timer = nil
		}
		if management.MakesPassword(r.Operation) {
			if !databasePassword.MatchString(sel.Password) {
				return false
			}
			sel.Password = ""
		}
		if management.CarriesToken(r.Operation) {
			if !backup.ValidID(sel.Draft) || !management.ValidToken(sel.Token) {
				return false
			}
			token := "x"
			sel.Draft, sel.Token = "", &token
		}
		if management.EntersToken(r.Operation) {
			// The token is never in here.
			if !backup.ValidID(sel.Draft) || sel.Token != nil {
				return false
			}
			sel.Draft, sel.WithToken = "", false
			if sel.Kind == "github" && !r.Selection.WithToken {
				return false
			}
			if sel.Kind == "github" {
				token := "xxxxxxxx" // As long as a secret must be.
				sel.Token = &token
			}
		}
		if r.Operation == "env-set" {
			if !backup.ValidID(sel.Draft) || !management.ValidSettingValue(sel.Value) {
				return false
			}
			sel.Draft = ""
			// The original wire body already met the HTTP limit. Validate
			// metadata separately so that a large value can't exceed the
			// smaller limit of a submission during replay.
			sel.Value = new(string)
		}
		if r.Operation == "setup" || r.Operation == "setup-continue" {
			if !backup.ValidID(sel.Draft) || !sel.Setup.Sealed(r.Operation == "setup", r.Domain) || r.Operation == "setup" && r.ExpectedRevision != 0 {
				return false
			}
			sel.Draft, sel.Setup = "", nil
			if data, _ := json.Marshal(sel); string(data) != "{}" {
				return false
			}
			r.Operation, r.Selection = "backup", nil
			return r.Validate() == nil
		}
		if r.Operation == management.InstallCertificate {
			// The certificate and its key are never in here.
			if !backup.ValidID(sel.Draft) || !management.ValidNames(r.Operation, sel) {
				return false
			}
			sel.Draft, sel.Names, sel.All = "", nil, false
			if data, _ := json.Marshal(sel); string(data) != "{}" {
				return false
			}
			r.Operation, r.Selection = "backup", nil
			return r.Validate() == nil
		}
		if _, ok := management.ParseDeployment(r.Operation+"_preview", sel.Body()); !ok {
			return false
		}
		r.Operation = "backup"
		r.Selection = nil
		return r.Validate() == nil
	}
	switch r.Operation {
	case "rollback":
		return r.Validate() == nil
	case "register":
		if r.Application == nil || r.Application.Validate() != nil || r.Application.Domain != r.Domain || site.CheckCustomerDomain(r.Domain) != nil || r.ExpectedRevision != 0 {
			return false
		}
		r.Operation = "backup"
		r.Application = nil
		return r.Validate() == nil
	}
	return false
}

func (a *authenticator) handleAction(ctx context.Context, r management.Request) (management.Response, error) {
	var res management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	if !backup.ValidID(actor) {
		return a.deny(ctx, "session"), nil
	}
	if r.Action != "rollback_preview" && !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	rollback := r.Action == "rollback" || r.Action == "rollback_preview"
	submit := r.Action == "rollback" || r.Action == "register"
	if len(r.Password) != 0 || r.Cursor != "" || r.Revision != nil || rollback && !backup.ValidID(r.Target) || !rollback && r.Target != "" || submit && !backup.ValidID(r.Key) || !submit && r.Key != "" {
		return a.deny(ctx, "invalid"), nil
	}
	in, valid := management.ParseAction(r.Action, r.Body)
	if r.Action == "rollback_preview" {
		valid = len(r.Body) == 0
	}
	if !valid {
		return a.deny(ctx, "invalid"), nil
	}
	q := a.queue
	h, ok := q.host.(actionHost)
	if !ok {
		return res, errors.New("action host unavailable")
	}
	data, _ := json.Marshal(in)
	stamp := actionRow{Actor: actor, Operation: r.Action, KeyHash: a.s.mac("actions/key/"+actor, []byte(r.Key)), Inputs: a.s.mac("actions/input/"+r.Action+"/"+r.Target, data)}
	check := func(res management.Response, e error) (management.Response, error) {
		if e != nil {
			return management.Response{}, e
		}
		current, _, err := a.authenticated(ctx, d, false)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (current != actor || a.authority() != r.Host) {
			return a.deny(ctx, "session"), nil
		}
		if err != nil {
			return management.Response{}, err
		}
		return res, nil
	}
	if submit {
		if old, e := a.retryAction(ctx, a.s.db, stamp); old.Code != "" || e != nil {
			return check(old, e)
		}
	}
	for {
		if !q.lockForRead(ctx) {
			return res, errors.New("dispatcher busy")
		}
		active := q.promotion
		q.mu.Unlock()
		var b Binding
		var refusal string
		var requires []string
		input := Request{ID: uuid.NewString(), Operation: r.Action, PlanDigest: in.Digest}
		if rollback {
			var p management.RollbackPlan
			p, b, err = h.ManagementRollback(ctx, r.Target)
			p.Requires = management.Requires(management.DeploymentPlan{Action: "rollback", Publish: p.Publish})
			res.Rollback, requires = &p, p.Requires
			input.Domain, input.ExpectedRevision = p.Domain, in.Revision
			input.Publish, input.EmptyFolders = p.Publish, in.EmptyFolders
			if !confirmed(p.Requires, in.TypedDomain, p.Domain) {
				refusal = "invalid"
			} else if p.Publish != in.Publish || in.EmptyFolders && !p.EmptyFolders || !p.Eligible || p.CurrentRevision != in.Revision || p.Digest != in.Digest || b.Environment != r.Target {
				refusal = "stale_plan"
			}
		} else {
			var p management.RegistrationPlan
			p, b, err = h.ManagementRegistration(ctx, in.Application)
			res.Registration = &p
			spec := in.Spec()
			input.Application, input.Domain = &spec, spec.Domain
			if !p.Available {
				refusal = "domain_taken"
			} else if p.Digest != in.Digest {
				refusal = "stale_plan"
			}
		}
		if err != nil {
			var code Refusal
			switch {
			case errors.As(err, &code):
				refusal = string(code)
			case errors.Is(err, site.ErrMissing):
				refusal = "not_found"
			case errors.Is(err, ErrActionSchema):
				refusal = "stale_plan"
			default:
				refusal = "unavailable"
			}
		}
		if !submit {
			if err != nil {
				return check(a.deny(ctx, refusal), nil)
			}
			if rollback && res.Rollback.Eligible && slices.Contains(requires, "password") {
				a.reviewed(d, r.Target, "rollback", res.Rollback.Digest)
			}
			res.Code = r.Action
			return check(res, nil)
		}
		if !q.lockForRead(ctx) {
			return management.Response{}, errors.New("dispatcher busy")
		}
		if rollback && q.promotion != nil && q.promotion != active {
			q.mu.Unlock()
			continue
		}
		defer q.mu.Unlock()
		return a.acceptAction(ctx, r, d, stamp, input, b, nil, requires, refusal, false)
	}
}

type retryReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (a *authenticator) retryAction(ctx context.Context, q retryReader, v actionRow) (management.Response, error) {
	var id, state, made string
	var inputs []byte
	err := q.QueryRowContext(ctx, "SELECT job,state,inputs,CASE operation WHEN 'setup' THEN environment ELSE '' END FROM api_actions WHERE actor=? AND key_hash=?", v.Actor, v.KeyHash).Scan(&id, &state, &inputs, &made)
	if errors.Is(err, sql.ErrNoRows) {
		if _, locked := q.(*sql.Tx); !locked {
			return management.Response{}, nil
		}
		// A missing attribution row must not silently release an old key.
		var orphan bool
		err = q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests r WHERE actor=? AND operation<>'backup'
 AND json_extract(json_extract(binding,'$.Action'),'$.KeyHash')=?)`, v.Actor, base64.StdEncoding.EncodeToString(v.KeyHash)).Scan(&orphan)
		if err != nil || orphan {
			return management.Response{}, errAction
		}
		return management.Response{}, nil
	}
	if err != nil {
		return management.Response{}, err
	}
	if !hmac.Equal(v.Inputs, inputs) {
		return a.deny(ctx, "conflict"), nil
	}
	state, _ = resultCodes(state)
	return management.Response{Code: "replayed", Submission: &management.Submission{JobID: id, State: state, Environment: made}}, nil
}

func actionDelay(ctx context.Context, tx *sql.Tx, v actionRow, b Binding, open map[string]bool) (int, error) {
	const busy = "state IN " + unfinishedStates
	if v.Operation == "rollback" {
		var held bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM api_actions WHERE operation='rollback' AND environment=? AND "+busy+")", v.Environment).Scan(&held); err != nil {
			return 0, err
		}
		if held {
			return 5, nil
		}
		return 0, nil
	}
	if management.DeploymentAction(v.Operation) || dataPhase(v.Operation) != "" {
		var full bool
		// Two independent budgets. A server action uses one host slot, with
		// no customer environment. Only actual mutations conflict across
		// budgets. Captures protect sites through their live reservations.
		admission := `WITH active AS (
 SELECT operation, operation IN (` + longOps + `) AS data, ` + serverSQL + ` AS whole,
 json_extract(binding,'$.Environment') IN (?1,?2) OR ` + peerSQL + ` IN (?1,?2) AS overlaps
 FROM requests WHERE actor<>'local-root' AND operation NOT IN ('register','rollback','backup') AND ` + busy + ` AND NOT ` + heldSQL("?6,'$.open'") + `
)
SELECT count(*) FILTER(WHERE data=?3)>=2 OR count(*) FILTER(WHERE
 (data=?3 AND NOT whole AND overlaps AND NOT (?4 IN (` + variableOps + `) AND operation IN (` + deploymentOps + `)))
 OR (data<>?3 AND (
   ((operation IN (` + retireOps + `) OR ?4 IN (` + retireOps + `)) AND (whole OR ?5 OR overlaps))
   OR ((operation IN (` + mutationOps + `) OR ?4 IN (` + mutationOps + `)) AND overlaps)
 )))>0 FROM active`
		err := tx.QueryRowContext(ctx, admission, v.Environment, b.peer(), dataPhase(v.Operation) != "", v.Operation, wholeAction(v.Operation), blockers{Open: open}.json()).Scan(&full)
		if full {
			return 5, nil
		}
		return 0, err
	}
	var active, same, count int
	var first int64
	err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE `+busy+`),count(*) FILTER(WHERE domain=? AND `+busy+`),
 count(*) FILTER(WHERE actor=? AND accepted>?),coalesce(min(accepted) FILTER(WHERE actor=? AND accepted>?),0)
 FROM api_actions WHERE operation='register'`, v.Domain, v.Actor, v.Accepted-900, v.Actor, v.Accepted-900).Scan(&active, &same, &count, &first)
	if err != nil {
		return 0, err
	}
	if count >= 5 {
		return int(max(1, min(900, 900-(v.Accepted-first)))), nil
	}
	if active >= 2 || same > 0 {
		return 5, nil
	}
	return 0, nil
}

// Called under the same admission mutex as terminal rollback. Only signal
// preemption after durable acceptance, never for a replay or a refusal. A
// request with "private" set saves or uses the login of a private image.
func (a *authenticator) acceptAction(ctx context.Context, r management.Request, d [32]byte, v actionRow, input Request, b Binding, open map[string]bool, requires []string, refusal string, private bool) (management.Response, error) {
	var empty management.Response
	q := a.queue
	if q.stopping {
		return empty, errors.New("agent stopping")
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	v.Accepted = a.now().Unix()
	err = tx.QueryRowContext(ctx, `SELECT generation FROM operator CROSS JOIN sessions
 WHERE id=? AND enabled=1 AND digest=? AND issued>? AND seen>?`, v.Actor, d[:], v.Accepted-int64(maxLife.Seconds()), v.Accepted-int64(idleLife.Seconds())).Scan(&v.Generation)
	if errors.Is(err, sql.ErrNoRows) || a.authority() != r.Host {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if old, e := a.retryAction(ctx, tx, v); old.Code != "" || e != nil {
		return old, e
	}
	var reused bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM api_backups WHERE actor=? AND key_hash=?)", v.Actor, a.s.mac("api/idempotency/"+v.Actor, []byte(r.Key))).Scan(&reused); err != nil {
		return empty, err
	}
	if reused {
		return a.deny(ctx, "conflict"), nil
	}
	if refusal != "" {
		if refusal == "stale_plan" || refusal == "not_found" {
			a.mu.Lock()
			if a.reviews[d].Environment == r.Target {
				a.forgetGrantLocked(d, a.now())
				a.dropReviewLocked(d)
			}
			a.mu.Unlock()
		}
		return a.deny(ctx, refusal), nil
	}
	if private {
		if res, e := a.credentialRefusal(ctx, tx); e != nil || res.Code != "" {
			return res, e
		}
	}
	if q.paused {
		return a.deny(ctx, "dispatch_paused"), nil
	}
	if q.reason != "" {
		return a.deny(ctx, "dispatch_blocked"), nil
	}
	rollback := input.Operation == "rollback"
	if input.Operation != "register" {
		v.Environment = &r.Target
	}
	if management.DeploymentAction(input.Operation) {
		var held bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+holdsSQL+`) WHERE ?4 OR whole OR (operation<>'register' AND (environment IN ('',?1,?2) OR stage IN (?1,?2))) OR domain=?3 OR claim=?3)`, r.Target, b.peer(), input.Domain, wholeAction(input.Operation)).Scan(&held); err != nil {
			return empty, err
		}
		if held {
			return a.deny(ctx, "review_hold"), nil
		}
		// Both changes were reviewed against the same state, so the second
		// could only fail later. Work that changes no release may still wait. A
		// changed variable waits for a deployment, and nothing waits for it then.
		variable := management.VariableAction(input.Operation)
		if claimPhase(input.Operation) == "update" || dataPhase(input.Operation) == "" && !management.ExpiryAction(input.Operation) {
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE state IN `+unfinishedStates+`
 AND operation NOT IN ('rollback','backup',`+longOps+`) AND actor<>'local-root' AND json_extract(binding,'$.Environment')=?1
 AND operation NOT LIKE 'stage-expire-%' AND NOT (?2 AND operation IN (`+deploymentOps+`)) AND (?2 OR NOT `+heldSQL("?3,'$.open'")+`))`, r.Target, variable, blockers{Open: open}.json()).Scan(&held); err != nil {
				return empty, err
			}
			if held {
				return a.deny(ctx, "change_pending"), nil
			}
		}
	}
	v.Server, v.Inventory, v.Job, v.State, v.Domain, v.Revision = b.Server, b.Inventory, input.ID, "queued", input.Domain, input.ExpectedRevision
	claim := ""
	made := ""
	if input.Operation == "setup" {
		made = r.Target
	}
	if input.Operation == "register" || made != "" {
		claim = input.Domain
	} else if b.Pair != nil {
		claim = b.Pair.Claim
	}
	if claim != "" {
		var busy bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE
 state IN `+unfinishedStates+`
 AND (operation IN (`+newSiteOps+`) AND domain=?1 OR json_extract(binding,'$.Pair.Claim')=?1))`, claim).Scan(&busy)
		if err != nil {
			return empty, err
		}
		if busy {
			res := a.deny(ctx, "action_limit")
			res.Retry = 5
			return res, nil
		}
	}
	if dataPhase(input.Operation) == "capture" {
		if res, e := a.captureLimit(ctx, tx, r.Target, v.Accepted); e != nil || res.Code != "" {
			return res, e
		}
	}
	var withdrawID string
	if management.ExpiryAction(v.Operation) {
		if expiryAdmission(ctx, tx, b.Environment, v.Accepted) != nil {
			return a.deny(ctx, "stale_plan"), nil
		}
		if v.Operation == "stage-expire-off" {
			withdrawID, err = q.fenceClaim(ctx, tx, v)
			if err != nil {
				return a.deny(ctx, "conflict"), nil
			}
		}
	}
	if delay, e := actionDelay(ctx, tx, v, b, open); e != nil {
		return empty, e
	} else if delay > 0 && v.Operation != "stage-expire-off" {
		res := a.deny(ctx, "action_limit")
		res.Retry = delay
		return res, nil
	}
	if !validSealed(input, v.Actor) || !backup.ValidID(b.Server) || !backup.ValidID(b.Inventory) || b.StageID != "" || b.Action != "" || input.Operation == "register" && b.Environment != "" {
		return empty, errAction
	}
	coded := slices.Contains(requires, "code")
	if !coded && management.CodeWhileOn(input.Operation) {
		// The caller asked already. Ask again inside the transaction, so that
		// turning two-factor login on cannot slip in between.
		f, e := a.s.factor(ctx, tx)
		if e != nil {
			return empty, e
		}
		coded = f.on
	}
	protected := coded || slices.Contains(requires, "password")
	drafted := input.Selection != nil && input.Selection.Draft != ""
	if protected || drafted {
		// Keep the review stable until the job is durable. As in authorize,
		// acquire the queue transaction before the in-memory grant lock.
		a.mu.Lock()
		defer a.mu.Unlock()
		if drafted {
			review := a.reviews[d]
			if review.draft == nil || review.draft.id != input.Selection.Draft || !a.now().Before(review.until) {
				return a.deny(ctx, "draft_expired"), nil
			}
		}
		if protected && !a.validGrantLocked(d, v.Generation, coded, r.Key, input.Operation, r.Target, input.PlanDigest) {
			return a.deny(ctx, "reauth_required"), nil
		}
	}
	data, err := json.Marshal(input)
	if err != nil {
		return empty, err
	}
	defer clear(data)
	v.Fingerprint = a.s.requestFingerprint(v.Actor, b.Environment, input, data)
	b.Action = v.stamp(a.s)
	if b.Source != nil {
		b.Source.Signature = b.Source.seal(a.s, v)
	}
	encoded, _ := json.Marshal(b)
	if !b.validSource(v, a.s, string(encoded)) {
		return empty, errAction
	}
	if b.Pair != nil {
		b.Pair.Signature = b.Pair.seal(a.s, v)
	}
	if !b.validPair(v, a.s) {
		return empty, errAction
	}
	if err = v.insert(ctx, tx); err != nil {
		return empty, err
	}
	if err = a.s.insert(ctx, tx, v.Actor, input, b, data); err != nil {
		return empty, err
	}
	if input.Operation == management.AllowCI {
		if _, err = tx.ExecContext(ctx, "UPDATE audit SET request=? WHERE job=? AND event='ci-allow.accepted'", input.Selection.CIKey, v.Job); err != nil {
			return empty, err
		}
	}
	if input.Publish {
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit(actor,event,target,revision,request,job,outcome) VALUES(?,'loopback.publish',?,?,?,?, 'accepted')`, v.Actor, r.Target, v.Revision, v.Job, v.Job); err != nil {
			return empty, err
		}
	}
	reserved := rollback && q.priority == nil
	if reserved {
		q.priority, err = q.host.ReserveRollback()
		if err != nil {
			return empty, err
		}
	}
	if err = tx.Commit(); err != nil {
		if reserved {
			q.releasePriority()
		}
		return empty, err
	}
	if withdrawID != "" {
		if _, e := q.withdraw(Job{ID: withdrawID, Operation: "stage-retire"}, func() error { return nil }); e != nil {
			return empty, e
		}
	}
	if protected || drafted {
		delete(a.grants, d)
		a.dropReviewLocked(d)
	}
	if rollback {
		q.signalRollback()
	}
	q.notify()
	return management.Response{Code: "accepted", Submission: &management.Submission{JobID: input.ID, State: "queued", Environment: made}}, nil
}
