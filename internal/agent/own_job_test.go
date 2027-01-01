// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

// A new password for an administrator goes the way of a key: from the review to the
// host, and into no file.
func TestAdministratorPassword(t *testing.T) {
	const secret = "a long, new password"
	l := newKeyLab(t)
	l.key = "\n" + secret
	r := l.preview
	r.Action = management.WordPressPassword + "_preview"
	r.Body, _ = json.Marshal(map[string]string{"adminPassword": secret})
	p := l.check(r, "deployment_preview").Deployment
	if p.Draft == "" || !slices.Equal(p.Requires, []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	r.Action, r.Key = management.WordPressPassword, uuid.NewString()
	r.Body = fmt.Appendf(nil, `{"draftId":"%s","planDigest":"%s","expectedRevision":3}`, p.Draft, testDigest)
	v := r
	v.Action, v.Target, v.Body = "reauth", "", nil
	v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	id := l.check(r, "accepted").Submission.JobID
	l.nowhere(t)
	l.host.execute = func(_ context.Context, _ Job, got Request, start func() bool) Result {
		if string(got.Selection.Secret) != secret || !got.Selection.WithToken || !start() {
			t.Errorf("the host got %+v", got.Selection)
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
	if _, err := l.queue.runOne(); err != nil || l.waiting() != 0 {
		t.Fatal("kept the password", err)
	}
	l.nowhere(t)
}

func ownRequest(b Binding) (Request, Binding) {
	b.Action = ""
	return Request{ID: uuid.NewString(), Operation: "update", Domain: "one.test", ExpectedRevision: 3, PlanDigest: testDigest, Selection: &management.Selection{Prepared: uuid.NewString(), Backup: true}}, b
}

// Keelstead may queue an update of files that are ready, with a backup. The site
// has no other change then.
func TestOwnJob(t *testing.T) {
	l, h, r := actionLab(t)
	b := h.binding
	b.Environment = r.Target
	for name, change := range map[string]func(*Request, *Binding){
		"another action": func(r *Request, _ *Binding) { r.Operation = "restart" },
		"no backup":      func(r *Request, _ *Binding) { r.Selection.Backup = false },
		"no files":       func(r *Request, _ *Binding) { r.Selection.Prepared = "" },
		"no choice":      func(r *Request, _ *Binding) { r.Selection = nil },
		"no plan":        func(r *Request, _ *Binding) { r.PlanDigest = "" },
		"publishes":      func(r *Request, _ *Binding) { r.Publish = true },
		"no site":        func(_ *Request, b *Binding) { b.Environment = "" },
		"no ID":          func(r *Request, _ *Binding) { r.ID = "x" },
	} {
		in, at := ownRequest(b)
		change(&in, &at)
		if _, err := l.queue.SubmitOwn(in, at); err == nil {
			t.Error("accepted: " + name)
		}
	}
	assertCount(t, l.s.db, 0, "requests")
	must(t, l.queue.pause(true))
	in, at := ownRequest(b)
	if _, err := l.queue.SubmitOwn(in, at); l.queue.Accepts() || err == nil || err.Error() != "dispatch_paused" {
		t.Fatal(err)
	}
	must(t, l.queue.pause(false))
	if !l.queue.Accepts() {
		t.Fatal("still paused")
	}
	j, err := l.queue.SubmitOwn(in, at)
	must(t, err)
	must(t, checkActions(l.s))
	if _, err = l.queue.SubmitOwn(ownRequest(b)); err == nil || err.Error() != "change_pending" {
		t.Fatal(err)
	}
	l.check(updateBody(r), "change_pending")
	shown, err := l.queue.managementJob(t.Context(), h, everything, j.ID)
	if err != nil || shown.Source != "keelstead" || shown.CanCancel {
		t.Fatalf("%+v %v", shown, err)
	}
	var out strings.Builder
	must(t, l.admin.Export(t.Context(), &out))
	if !strings.Contains(out.String(), `"actor":"keelstead","event":"update.accepted"`) || strings.Contains(out.String(), OwnActor) {
		t.Fatal(out.String())
	}
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 100)
	must(t, err)
	if at := slices.IndexFunc(events, func(e management.AuditEvent) bool { return e.Event == "update.accepted" }); at < 0 || events[at].Actor != "keelstead" && events[at].Actor != "server" {
		t.Fatalf("%+v", events)
	}
	// It runs also while nobody can use the dashboard.
	must(t, l.admin.Control(t.Context(), "api.disable"))
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if j.Actor != OwnActor || r.Selection == nil || r.Selection.Prepared != in.Selection.Prepared || !start() {
			t.Errorf("%+v %+v", j, r)
		}
		return Result{Success, "complete"}
	}
	if did, err := l.queue.runLane(t.Context(), "update"); err != nil || !did {
		t.Fatal(did, err)
	}
	state(t, l.queue, j.ID, Success)
}
