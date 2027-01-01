// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const setupSecret = "keep-<this>-private"

func setupReview(r management.Request, domain string) management.Request {
	r.Action, r.Target, r.Key, r.Revision = "setup_preview", "", "", nil
	r.Body = []byte(fmt.Sprintf(`{"type":"php","preset":"laravel","access":"public","domain":"%s",
 "image":"ghcr.io/team/shop:1.0","digest":"%s","port":8080,"healthPath":"/up","folder":"public","memoryMiB":512,
 "database":true,"migrate":true,"encryptionKey":{"mode":"generate"},
 "variables":[{"name":"MAIL_PASSWORD","value":"%s","secret":true}],"workers":1,"scheduler":true,"dailyBackup":"02:00"}`, domain, updateImage, setupSecret))
	return r
}

func setupSubmit(r management.Request, p *management.DeploymentPlan) management.Request {
	r.Action, r.Target, r.Key, r.Revision = p.Action, "", uuid.NewString(), nil
	if p.Action == "setup-continue" {
		r.Target = p.Environment
	}
	r.Body = []byte(fmt.Sprintf(`{"draftId":"%s","planDigest":"%s"}`, p.Draft, p.Plan))
	return r
}

// The form is sent once. The submission only names the reviewed one, and
// the site keeps the ID reserved in the review.
func TestSetupAdmission(t *testing.T) {
	l, h, r := actionLab(t)
	wrong := setupReview(r, "shop.test")
	wrong.Proof = ""
	l.check(wrong, "csrf")
	res := l.check(setupReview(r, "shop.test"), "deployment_preview")
	p := res.Deployment
	if len(p.Requires) != 0 || p.Draft == "" || p.Environment == "" || p.Environment != h.setups[0].Environment {
		t.Fatalf("%+v", p)
	}
	if raw, _ := json.Marshal(res); bytes.Contains(raw, []byte("private")) {
		t.Fatal("review repeats a value")
	}
	submit := setupSubmit(r, p)
	got := l.check(submit, "accepted").Submission
	if got.Environment != p.Environment {
		t.Fatal("changed site", got)
	}
	if len(l.reviews) != 0 {
		t.Fatal("kept the form")
	}
	again := l.check(submit, "replayed").Submission
	if again.JobID != got.JobID || again.Environment != p.Environment {
		t.Fatal(again)
	}
	submit.Key = uuid.NewString()
	l.check(submit, "draft_expired")
	var path string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	raw, e := os.ReadFile(path)
	must(t, e)
	if bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte("MAIL_PASSWORD")) {
		t.Fatal("stored a value in the clear")
	}
	h.execute = func(_ context.Context, j Job, req Request, start func() bool) Result {
		s := req.Selection.Setup
		if j.Environment != p.Environment || j.Domain != "shop.test" || s.Environment != p.Environment || s.Variables[0].Value != setupSecret || s.Key.Mode != "generate" || !start() {
			t.Fatal("setup changed")
		}
		return Result{Success, "complete"}
	}
	if did, e := l.queue.runLane(t.Context(), "update"); e != nil || !did {
		t.Fatal("not dispatched", e)
	}
	state(t, l.queue, got.JobID, Success)
	assertCount(t, l.s.db, 0, "requests WHERE payload IS NOT NULL")
	assertCount(t, l.s.db, 1, "audit WHERE event='setup.accepted'")
}

// Nothing but the reviewing session, within two minutes and in the same
// agent, can submit the form.
func TestSetupDraftEnds(t *testing.T) {
	for name, end := range map[string]func(*authLab, management.Request){
		"two minutes":     func(l *authLab, _ management.Request) { l.at = l.at.Add(120 * time.Second) },
		"another review":  func(l *authLab, r management.Request) { l.check(setupReview(r, "two.test"), "deployment_preview") },
		"restarted agent": func(l *authLab, _ management.Request) { l.reviews, l.grants = nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			l, _, r := actionLab(t)
			p := l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment
			end(l, r)
			l.check(setupSubmit(r, p), "draft_expired")
			assertCount(t, l.s.db, 0, "requests")
		})
	}
	l, _, r := actionLab(t)
	p := l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment
	out := r
	out.Action, out.Target, out.Key, out.Revision, out.Body = "logout", "", "", nil, nil
	l.check(out, "logout_ok")
	if len(l.reviews) != 0 {
		t.Fatal("kept the form after sign-out")
	}
	l.check(setupSubmit(r, p), "session")
	l, _, r = actionLab(t)
	p = l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment
	other := l.check(l.credentials(), "login_ok")
	r.Session, r.Proof = other.Token, other.Proof
	l.check(setupSubmit(r, p), "draft_expired")
}

// Two requests with the same key make one site.
func TestSetupAcceptedOnce(t *testing.T) {
	l, _, r := actionLab(t)
	p := l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment
	submit := setupSubmit(r, p)
	replies := make(chan management.Response, 2)
	for range 2 {
		go func() { replies <- l.handle(t.Context(), submit) }()
	}
	a, b := <-replies, <-replies
	if a.Code == "replayed" {
		a, b = b, a
	}
	if a.Code != "accepted" || b.Code != "replayed" || a.Submission.JobID != b.Submission.JobID {
		t.Fatal(a.Code, b.Code)
	}
	assertCount(t, l.s.db, 1, "requests")
}

// A name belongs to the first request that asks for it, whichever screen
// it came from.
func TestSetupClaimsDomain(t *testing.T) {
	for _, first := range []string{"setup", "register"} {
		l, _, r := actionLab(t)
		setup := func() management.Request {
			return setupSubmit(r, l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment)
		}
		one, two := setup(), registration(r, "shop")
		if first == "register" {
			one, two = two, one
		}
		if first == "register" {
			l.check(one, "accepted")
			l.check(setup(), "action_limit")
		} else {
			l.check(one, "accepted")
			l.check(two, "action_limit")
			l.check(setup(), "action_limit")
		}
		assertCount(t, l.s.db, 1, "requests")
	}
}

// The setup runs beside other work, like an update, and is recovered by
// the host instead of being held for review.
func TestSetupLane(t *testing.T) {
	for _, op := range []string{"setup", "setup-continue"} {
		if claimPhase(op) != "update" {
			t.Error(op, claimPhase(op))
		}
	}
	for _, want := range []Result{{Failed, "interrupted"}, {Review, "interrupted"}, {Success, "complete"}} {
		l, h, r := actionLab(t)
		p := l.check(setupReview(r, "shop.test"), "deployment_preview").Deployment
		id := l.check(setupSubmit(r, p), "accepted").Submission.JobID
		if ok, e := l.s.claimData(t.Context(), id, "setup"); e != nil || !ok {
			t.Fatal(ok, e)
		}
		must(t, checkActions(l.s))
		h.recovered = want
		must(t, l.queue.recover())
		state(t, l.queue, id, want.State)
	}
}

// Continue asks for the password only when the tables may hold data.
func TestSetupContinueAdmission(t *testing.T) {
	for _, migrate := range []bool{false, true} {
		l, h, r := actionLab(t)
		h.migrate = migrate
		review := r
		review.Action, review.Key, review.Revision, review.Body = "setup-continue_preview", "", nil, []byte("{}")
		p := l.check(review, "deployment_preview").Deployment
		submit := setupSubmit(r, p)
		if migrate {
			l.check(submit, "reauth_required")
			v := submit
			v.Action, v.Target, v.Body = "reauth", "", nil
			v.Verification = &management.Verification{Environment: r.Target, Operation: "setup-continue", Plan: testDigest}
			v.Password = []byte(testPassword)
			l.check(v, "verified")
		}
		if got := l.check(submit, "accepted").Submission; got.Environment != "" {
			t.Fatal("not a new site", got)
		}
		if len(l.reviews)+len(l.grants) != 0 {
			t.Fatal("kept draft or grant")
		}
	}
}

func TestImageLookupAccess(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action, r.Target, r.Key, r.Revision, r.Body = "image_lookup", "", "", nil, []byte(`{"image":"ghcr.io/team/shop:1.0"}`)
	want := management.ImageLookup{Repository: "ghcr.io/team/shop", Digest: updateImage, Platform: "linux/arm64"}
	var fail error
	h.image = func(_ context.Context, image string) (management.ImageLookup, error) {
		if image != "ghcr.io/team/shop:1.0" {
			t.Error(image)
		}
		return want, fail
	}
	if got := l.check(r, "image_lookup"); !reflect.DeepEqual(*got.Image, want) {
		t.Fatal(got.Image)
	}
	for _, code := range []string{"image_not_found", "image_private", "wrong_platform", "registry_unreachable"} {
		fail = Refusal(code)
		l.check(r, code)
		if denialReason(code) != code {
			t.Error("not counted", code)
		}
	}
	// v0.5.1: the record names these too.
	for _, code := range []string{"no_node_image", "packages_missing", "node_upgrade", "node_setting", "start_missing", "start_invalid"} {
		if denialReason(code) != code {
			t.Error("not counted", code)
		}
	}
	// So do those of a finished image with kept folders.
	for _, code := range []string{"stops_first", "volume_missing", "volume_inside"} {
		if denialReason(code) != code {
			t.Error("not counted", code)
		}
	}
	fail = errors.New("registry text")
	l.check(r, "unavailable")
	fail = nil
	for code, change := range map[string]func(*management.Request){
		"session": func(r *management.Request) { r.Session = "" },
		"csrf":    func(r *management.Request) { r.Proof = "" },
		"origin":  func(r *management.Request) { r.Origin = "" },
		"invalid": func(r *management.Request) { r.Target = uuid.NewString() },
	} {
		wrong := r
		change(&wrong)
		l.check(wrong, code)
	}
	wrong := r
	wrong.Body = []byte(`{"image":"` + strings.Repeat("a", 5) + `"}`)
	l.check(wrong, "invalid")
	// One slow registry must not use up every connection to the agent.
	entered, release := make(chan struct{}, 2), make(chan struct{})
	h.image = func(context.Context, string) (management.ImageLookup, error) {
		entered <- struct{}{}
		<-release
		return want, nil
	}
	done := make(chan string, 2)
	for range 2 {
		go func() { done <- l.handle(t.Context(), r).Code }()
	}
	<-entered
	<-entered
	l.check(r, "busy")
	close(release)
	if a, b := <-done, <-done; a != "image_lookup" || b != a {
		t.Fatal(a, b)
	}
}

type setupHost struct {
	*readHost
	asked  []any
	form   *management.Setup
	stages []management.Stage
	files  string
}

func (h *setupHost) ManagementSetup(_ context.Context, id, environment string, form *management.Setup, state, code string) ([]management.Stage, string, string, error) {
	h.asked, h.form = []any{id, environment, state, code}, form
	return h.stages, "continue", h.files, nil
}

const setupSafety = "6b0f3c0e-51f5-4f0e-9a44-0d3f0f4c7a21"

func (h *setupHost) ManagementSafety(context.Context, string) (string, error) {
	return setupSafety, nil
}

// The progress page follows a setup from before its site exists to its end.
func TestSetupJobRead(t *testing.T) {
	for _, op := range []string{"setup", "setup-continue"} {
		l, _, r := actionLab(t)
		review := setupReview(r, "shop.test")
		if op == "setup-continue" {
			review = r
			review.Action, review.Key, review.Revision, review.Body = "setup-continue_preview", "", nil, []byte("{}")
		}
		p := l.check(review, "deployment_preview").Deployment
		id := l.check(setupSubmit(r, p), "accepted").Submission.JobID
		queued, e := l.s.lookup(id)
		must(t, e)
		online := management.Stage{ID: "online", State: "done"}
		h := &setupHost{readHost: &readHost{binding: queued.Binding, failure: site.ErrMissing}, stages: []management.Stage{online}}
		read := func() *management.JobStatus {
			t.Helper()
			j, e := l.queue.managementJob(t.Context(), h, person(t, l.s), id)
			must(t, e)
			if raw, _ := json.Marshal(j); bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte("MAIL")) {
				t.Fatal("shows a value or its name")
			}
			return j
		}
		j := read()
		if j.Operation != op || j.State != "queued" || !j.CanCancel || !j.BlocksLaterChanges || len(j.Stages) != 1 || h.asked[1] != queued.Binding.Environment {
			t.Fatal(op, j, h.asked)
		}
		for _, files := range []string{"github", "zip", ""} {
			h.files = files
			raw, err := json.Marshal(read())
			must(t, err)
			if bytes.Contains(raw, []byte(`"filesFrom":"`+files+`"`)) != (files != "") || bytes.Contains(raw, []byte("filesFrom")) != (files != "") {
				t.Fatal("does not say where the site comes from", string(raw))
			}
		}
		if (h.form != nil) != (op == "setup") || h.form != nil && (h.form.Variables[0].Value != "" || h.form.Key.Value != "") {
			t.Fatal(op, h.form)
		}
		ok, e := l.s.claimData(t.Context(), id, op)
		if must(t, e); !ok {
			t.Fatal("claim")
		}
		if j = read(); j.State != "running" || !j.BlocksLaterChanges {
			t.Fatal(j)
		}
		for _, code := range []string{"migration_failed", "database_not_empty", "switch_failed", "schedule_failed", "setup_interrupted", "setup_upgrade", "site_stopped", "pdo_pgsql_missing", "php_unsupported", "database_incomplete", "image_pull_failed", "candidate_pending", "backup_failed", "some registry text"} {
			for _, done := range []bool{true, false} {
				h.stages = nil
				if done {
					h.stages = []management.Stage{online}
				}
				_, e = l.s.db.Exec("UPDATE requests SET state='failed',result=?,finished=?,payload=NULL WHERE id=?", code, now(), id)
				must(t, e)
				_, e = l.s.db.Exec("UPDATE api_actions SET state='failed',outcome=? WHERE job=?", code, id)
				must(t, e)
				want, revision := code, int64(0)
				if strings.Contains(code, " ") {
					want = "failed"
				}
				if done && op == "setup" {
					revision = 1
				}
				if j = read(); (j.SafetyBackup == setupSafety) != (op == "setup-continue") {
					t.Fatal(op, "backup", j.SafetyBackup)
				}
				if j.ResultCode != want || j.CommittedRevision != revision || j.Next != "continue" {
					t.Fatal(op, code, done, j)
				}
			}
		}
	}
}

// Values that were never saved have to be entered before Continue runs.
func TestSetupContinueMissing(t *testing.T) {
	l, h, r := actionLab(t)
	h.missing = []string{"MAIL_PASSWORD"}
	review := r
	review.Action, review.Key, review.Revision, review.Body = "setup-continue_preview", "", nil, []byte("{}")
	p := l.check(review, "deployment_preview").Deployment
	if len(p.Missing) != 1 {
		t.Fatal(p)
	}
	l.check(setupSubmit(r, p), "invalid")
	assertCount(t, l.s.db, 0, "requests")
}
