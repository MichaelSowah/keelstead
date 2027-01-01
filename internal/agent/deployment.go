// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type deploymentHost interface {
	ManagementDeployment(context.Context, string, string, management.Selection) (management.DeploymentPlan, Binding, error)
}
type Refusal string

func (r Refusal) Error() string { return string(r) }
func planError(err error) string {
	if wrong := management.ProblemOf(err); wrong != nil {
		return wrong.Code
	}
	var refused *management.CheckRefusal
	if errors.As(err, &refused) {
		return refused.Code
	}
	var code Refusal
	if errors.As(err, &code) {
		return string(code)
	}
	if errors.Is(err, site.ErrMissing) {
		return "not_found"
	}
	return "unavailable"
}
func (a *authenticator) handleDeployment(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	if r.Action == "env-set_lookup" || r.Action == "env-set_cancel" {
		return a.draftRequest(ctx, d, actor, r)
	}
	op, preview := strings.CutSuffix(r.Action, "_preview")
	in, ok := management.ParseDeployment(r.Action, r.Body)
	// This program only holds a key in a draft or for a job. Everything else
	// ends with the request.
	draft := reviewDraft{entered: entered{in.Certificate, in.Secret}}
	defer func() { draft.clear() }()
	if in.Certificate != nil || in.Secret != nil {
		clear(r.Body)
	}
	setup := setupAction(op)
	untargeted := serverAction(op) || op == "setup"
	if !ok || untargeted && r.Target != "" || !untargeted && !backup.ValidID(r.Target) || !backup.ValidID(actor) || len(r.Password) != 0 || r.Cursor != "" || r.Revision != nil || preview && r.Key != "" || !preview && !backup.ValidID(r.Key) {
		return a.deny(ctx, "invalid"), nil
	}
	data, _ := json.Marshal(in)
	defer clear(data)
	stamp := actionRow{Actor: actor, Operation: op, KeyHash: a.s.mac("actions/key/"+actor, []byte(r.Key)), Inputs: a.s.mac("actions/input/"+op+"/"+r.Target, data)}
	if management.ExpiryAction(op) {
		stamp.Inputs = a.s.policyInputs(op, r.Target, in.Domain, in.Expected, in.Plan)
	}
	if !preview {
		if old, e := a.retryAction(ctx, a.s.db, stamp); old.Code != "" || e != nil {
			return old, e
		}
	}
	token := management.CarriesToken(op)
	held := management.Holds(op)
	protection := op == management.SaveProtection
	drafts := op == "env-set" || setup || token || held || protection
	if drafts {
		if preview {
			in.Draft = uuid.NewString()
			if in.Logins, err = hashPasswords(in.Passwords); err != nil {
				return empty, err
			}
			in.Passwords = nil
			if op == "setup" {
				if in.Setup.Access == "private" && !a.offered(d, in.Setup.Domain) {
					return a.deny(ctx, "address_expired"), nil
				}
				// Every stage of this request uses the site ID from here on.
				in.Setup.Environment = uuid.NewString()
				r.Target = in.Setup.Environment
			}
		} else {
			a.mu.Lock()
			review := a.reviews[d]
			// A copy, because the review can end at any moment.
			if review.draft != nil {
				draft.entered = review.draft.entered.copy()
			}
			a.mu.Unlock()
			if op == "setup" || token || management.EntersToken(op) {
				r.Target = review.Environment
			}
			if review.draft == nil || review.draft.id != in.Draft || review.draft.actor != actor || review.Operation != op || review.Environment != r.Target || review.Plan != in.Plan || !a.now().Before(review.until) {
				// A concurrent acceptance can consume the draft between
				// the first lookup and acquiring the review lock.
				if old, e := a.retryAction(ctx, a.s.db, stamp); old.Code != "" || e != nil {
					return old, e
				}
				return a.deny(ctx, "draft_expired"), nil
			}
			in.Value, in.Setup, in.Token = review.draft.value, review.draft.setup, review.draft.token
			if in.Count != len(review.draft.variables) {
				return a.deny(ctx, "invalid"), nil
			}
			in.Variables = review.draft.variables
			in.Logins = review.draft.logins
			in.Certificate, in.Secret = draft.certificate, draft.secret
		}
	}
	q := a.queue
	host, ok := q.host.(deploymentHost)
	if !ok {
		return empty, errors.New("deployment review unavailable")
	}
	in.Selection.ReviewedPlan = in.Plan
	in.Selection.WithToken = len(in.Secret) > 0
	p, b, err := host.ManagementDeployment(ctx, r.Target, op, in.Selection)
	if serverAction(op) && err == nil {
		if p.ServerID != b.Server || !b.validScope(op, serverLabel(b.Server), p.Revision) || p.Domain != "SERVER" {
			return a.deny(ctx, "unavailable"), nil
		}
		r.Target = b.Server
	}
	if setup {
		// The digest covers the revision. The form has no field for it.
		in.Expected = p.Revision
		p.Draft = in.Draft
	}
	if token || held || protection {
		p.Draft = in.Draft
	}
	p.Requires = management.Requires(p)
	if management.CodeWhileOn(op) {
		f, e := a.s.factor(ctx, a.s.db, actor)
		if e != nil {
			return empty, e
		}
		if f.on {
			p.Requires = append(p.Requires, "code")
		}
	}
	current, _, e := a.authenticated(ctx, d, false)
	if errors.Is(e, sql.ErrNoRows) || current != actor || a.authority() != r.Host {
		return a.deny(ctx, "session"), nil
	}
	if e != nil {
		return empty, e
	}
	refusal, field := "", site.RefusedField(err)
	switch {
	case err != nil:
		refusal = planError(err)
	case b.Environment != r.Target || p.Action != op || !management.PlanHash.MatchString(p.Plan):
		refusal = "unavailable"
	case !preview && (len(p.Missing) > 0 || p.MissingKey || p.MissingAdmin):
		refusal = "invalid"
	case !preview && p.DNS == "missing":
		refusal = "dns_missing"
	case !preview && management.Refused(p) != "":
		refusal = management.Refused(p)
	case preview:
		if days := expiryDays[op]; days > 0 {
			p.IfAcceptedNow = a.now().Unix() + days*86400
		}
		if drafts {
			if !a.saveDraft(d, r.Target, p, reviewDraft{p.Draft, actor, in.Value, in.Variables, in.Setup, in.Token, in.Logins, draft.entered}) {
				return a.deny(ctx, "unavailable"), nil
			}
			draft.entered = entered{} // It belongs to the review now.
		} else if slices.Contains(p.Requires, "password") {
			a.reviewed(d, r.Target, op, p.Plan)
		}
		return management.Response{Code: "deployment_preview", Deployment: &p}, nil
	case op == "stage-promote" && in.SchemaUnchanged != (p.Type != "proxy" && p.Type != "static"):
		refusal = "invalid"
	case !confirmed(p.Requires, in.Domain, p.Domain):
		refusal = "invalid"
	case in.Publish != p.Publish || in.Expected != p.Revision && !management.VariableAction(op) || in.Plan != p.Plan:
		refusal = "stale_plan"
	}
	if refusal == "upgrade_required" && management.ProblemOf(err) == nil {
		res := a.upgradeRequired(ctx)
		res.Field = field
		return res, nil
	}
	if preview {
		res := a.deny(ctx, refusal)
		res.Field, res.Problem = field, management.ProblemOf(err)
		if refusal == management.SiteLimit {
			errors.As(err, &res.Refusal) // It names the limit.
		}
		return res, nil
	}
	if management.ScheduleAction(op) {
		in.Selection.Timer = p.Timer
	} else if op == copyUploads {
		in.Selection.StageDomain = p.StageDomain
	}
	if management.MakesPassword(op) && refusal == "" {
		in.Selection.Password = NewDatabasePassword()
	}
	input := Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, Selection: &in.Selection, Publish: p.Publish, PlanDigest: p.Plan}
	if serverAction(op) {
		input.Domain = serverLabel(b.Server)
	}
	open := q.openReleases()
	if !q.lockForRead(ctx) {
		return empty, errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	res, err := a.acceptAction(ctx, r, d, stamp, input, b, open, p.Requires, refusal)
	if err == nil && res.Code == "accepted" {
		// This answer is the only one that ever has it.
		res.Submission.Password = in.Selection.Password
		// The dispatcher waits for q.mu, so it cannot start without the key.
		q.keys.keep(input.ID, draft.entered)
	}
	if err == nil && refusal != "" && res.Code == refusal {
		res.Field = field
	}
	return res, err
}

var databasePassword = regexp.MustCompile(`^[A-Za-z0-9]{32}$`)

// NewDatabasePassword needs no escaping in a command or a connection address.
func NewDatabasePassword() string {
	const from = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, 0, 32)
	for buf := make([]byte, 64); len(out) < 32; {
		rand.Read(buf)
		for _, b := range buf {
			// Leave out the few values that would favour some characters.
			if int(b) < 256/len(from)*len(from) && len(out) < 32 {
				out = append(out, from[int(b)%len(from)])
			}
		}
	}
	return string(out)
}

func setupAction(op string) bool { return op == "setup" || op == "setup-continue" }

// confirmed checks the typed site name. A name that was not asked for is
// optional, but a wrong one always means the wrong site.
func confirmed(requires []string, typed, name string) bool {
	return typed == name || typed == "" && !slices.Contains(requires, "domain")
}

// reviewDraft holds entered values between a review and its submission, in
// memory only and for two minutes.
type reviewDraft struct {
	id, actor string
	value     *string
	variables []management.NewVariable
	setup     *management.Setup
	token     *string
	logins    []management.VisitorLogin
	entered
}

// dropReviewLocked ends a review and clears an entered key.
func (a *authenticator) dropReviewLocked(d [32]byte) {
	if r := a.reviews[d]; r.draft != nil {
		r.draft.clear()
	}
	delete(a.reviews, d)
}

func (a *authenticator) saveDraft(d [32]byte, target string, p management.DeploymentPlan, draft reviewDraft) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.reviews == nil {
		a.reviews = make(map[[32]byte]reviewedAction)
	}
	count := 0
	for k, r := range a.reviews {
		if !now.Before(r.until) {
			a.dropReviewLocked(k)
		} else if k != d && r.draft != nil {
			count++
		}
	}
	if count >= 32 {
		return false
	}
	a.forgetGrantLocked(d, now)
	life := 120 * time.Second
	a.dropReviewLocked(d)
	a.reviews[d] = reviewedAction{draft: &draft, Verification: management.Verification{Environment: target, Operation: p.Action, Plan: p.Plan}, until: now.Add(life)}
	if !a.watchingDrafts {
		a.watchingDrafts = true
		time.AfterFunc(time.Second, a.sweepDrafts)
	}
	id := p.Draft
	time.AfterFunc(life, func() { a.endDraft(d, id) })
	return true
}

func (a *authenticator) endDraft(d [32]byte, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.reviews[d]; r.draft != nil && r.draft.id == id {
		a.dropReviewLocked(d)
	}
}

// The CLI revokes sessions in a separate process. While drafts exist,
// observe those commits without refreshing sessions or holding mu over SQL.
func (a *authenticator) sweepDrafts() {
	a.mu.Lock()
	ids := make(map[[32]byte]string)
	for d, r := range a.reviews {
		if r.draft != nil {
			ids[d] = r.draft.id
		}
	}
	if len(ids) == 0 {
		a.watchingDrafts = false
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var ok bool
	rows, err := a.s.db.QueryContext(ctx, "SELECT digest FROM sessions")
	if err == nil {
		for rows.Next() {
			var digest []byte
			if err = rows.Scan(&digest); err != nil || len(digest) != 32 {
				break
			}
			delete(ids, [32]byte(digest))
		}
		ok = err == nil && rows.Err() == nil
		rows.Close()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for d, r := range a.reviews {
		if r.draft != nil && (!ok || ids[d] == r.draft.id) {
			a.dropReviewLocked(d)
			delete(a.grants, d)
		}
	}
	time.AfterFunc(time.Second, a.sweepDrafts)
}

func (a *authenticator) draftRequest(ctx context.Context, d [32]byte, actor string, r management.Request) (management.Response, error) {
	id, ok := management.DraftBody(r.Action, r.Body)
	if !ok || !backup.ValidID(r.Target) || len(r.Password) != 0 || r.Cursor != "" || r.Revision != nil {
		return a.deny(ctx, "invalid"), nil
	}
	if r.Action == "env-set_cancel" && r.Key == "" {
		a.mu.Lock()
		defer a.mu.Unlock()
		if old := a.reviews[d]; old.Environment == r.Target && old.draft != nil && old.draft.id == id {
			a.forgetGrantLocked(d, a.now())
			a.dropReviewLocked(d)
		}
		return management.Response{Code: "verified"}, nil
	}
	if r.Action != "env-set_lookup" || !backup.ValidID(r.Key) {
		return a.deny(ctx, "invalid"), nil
	}
	var job, state string
	e := a.s.db.QueryRowContext(ctx, "SELECT job,state FROM api_actions WHERE actor=? AND operation='env-set' AND environment=? AND key_hash=?", actor, r.Target, a.s.mac("actions/key/"+actor, []byte(r.Key))).Scan(&job, &state)
	if errors.Is(e, sql.ErrNoRows) {
		return a.deny(ctx, "not_found"), nil
	}
	if e != nil {
		return management.Response{}, e
	}
	state, _ = resultCodes(state)
	return management.Response{Code: "replayed", Submission: &management.Submission{JobID: job, State: state}}, nil
}
