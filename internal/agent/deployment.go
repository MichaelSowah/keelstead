// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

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
	op, preview := strings.CutSuffix(r.Action, "_preview")
	in, ok := management.ParseDeployment(r.Action, r.Body)
	if !ok || !backup.ValidID(r.Target) || !backup.ValidID(actor) || len(r.Password) != 0 || r.Cursor != "" || r.Revision != nil || preview && r.Key != "" || !preview && !backup.ValidID(r.Key) {
		return a.deny(ctx, "invalid"), nil
	}
	data, _ := json.Marshal(in)
	stamp := actionRow{Actor: actor, Operation: op, KeyHash: a.s.mac("actions/key/"+actor, []byte(r.Key)), Inputs: a.s.mac("actions/input/"+op+"/"+r.Target, data)}
	if !preview {
		if old, e := a.retryAction(ctx, a.s.db, stamp); old.Code != "" || e != nil {
			return old, e
		}
	}
	q := a.queue
	host, ok := q.host.(deploymentHost)
	if !ok {
		return empty, errors.New("deployment review unavailable")
	}
	in.Selection.ReviewedPlan = in.Plan
	p, b, err := host.ManagementDeployment(ctx, r.Target, op, in.Selection)
	current, _, e := a.authenticated(ctx, d, false)
	if errors.Is(e, sql.ErrNoRows) || current != actor || a.authority() != r.Host {
		return a.deny(ctx, "session"), nil
	}
	if e != nil {
		return empty, e
	}
	refusal := ""
	switch {
	case err != nil:
		refusal = planError(err)
	case b.Environment != r.Target || p.Action != op || !management.PlanHash.MatchString(p.Plan):
		refusal = "unavailable"
	case preview:
		if p.Protected {
			a.reviewed(d, r.Target, op, p.Plan)
		}
		return management.Response{Code: "deployment_preview", Deployment: &p}, nil
	case op == "stage-promote" && (in.SchemaUnchanged != (p.Type != "proxy" && p.Type != "static") || !p.Protected):
		refusal = "invalid"
	case management.Typed(op) && in.Domain != p.Domain:
		refusal = "invalid"
	case in.Publish != p.Publish || in.Expected != p.Revision || in.Plan != p.Plan:
		refusal = "stale_plan"
	}
	if preview {
		return a.deny(ctx, refusal), nil
	}
	input := Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, Selection: &in.Selection, Publish: p.Publish, PlanDigest: p.Plan}
	if !q.lockForRead(ctx) {
		return empty, errors.New("dispatcher busy")
	}
	defer q.mu.Unlock()
	return a.acceptAction(ctx, r, d, stamp, input, b, refusal)
}
