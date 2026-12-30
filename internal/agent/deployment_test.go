// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func (f *actionFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	b := f.binding
	b.Environment = id
	if op == "setup" {
		b.Environment = in.Setup.Environment
		f.setups = append(f.setups, *in.Setup)
		p := management.DeploymentPlan{Domain: in.Setup.Domain, Action: op, Environment: b.Environment, Stages: []string{"register"}, Plan: testDigest}
		if in.Setup.Commands != nil {
			p.Commands = make([]management.PlannedCommand, 1)
		}
		return p, b, f.failure
	}
	if op == "setup-continue" {
		return management.DeploymentPlan{Domain: "one.test", Action: op, Environment: id, Revision: 3, Migrate: f.migrate, Missing: f.missing, Plan: testDigest}, b, f.failure
	}
	shorter := in.Schedule != nil && in.Schedule.DeletesSooner(management.ScheduleSettings{Frequency: management.Weekly, Retention: 14})
	return management.DeploymentPlan{DeletesSooner: shorter, Domain: "one.test", Action: op, NewDomain: in.Address, DNS: f.dns, Draft: in.Draft, Publish: in.Visibility == "public", EndsOffsite: in.Mode == "local" && management.ScheduleAction(op), Revision: 3, Migrate: in.Migrate, Definition: in.Definition, Loosens: f.loosens, Plan: testDigest}, b, f.failure
}
func TestDeploymentAdmission(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action = "activate_preview"
	r.Key = ""
	candidate := uuid.NewString()
	r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"local"}`, candidate))
	l.check(r, "deployment_preview")
	r.Action = "activate"
	r.Key = uuid.NewString()
	fill := func(domain string) {
		r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"local","typedDomain":"%s","expectedRevision":3,"planDigest":"%s"}`, candidate, domain, testDigest))
	}
	fill("bad.test")
	l.check(r, "invalid")
	fill("one.test")
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("duplicate")
	}
	r.Key = uuid.NewString()
	l.check(r, "change_pending")
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if r.Selection.Candidate != candidate || !start() {
			t.Fatal("candidate")
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
	assertCount(t, l.s.db, 1, "audit WHERE event='activate.accepted'")
}

func TestFolderCodes(t *testing.T) {
	const digest = `{"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","folder":null`
	for _, code := range []string{"folder_missing", "folder_link", "folder_unreadable", "folder_unsupported", "folder_setting", "folder_index", "folder_health", "folder_upgrade", "folder_files", "folder_same", "folder_staging", "writable_invalid", "files_upgrade", "files_only", "files_missing"} {
		l, h, r := actionLab(t)
		r.Action, r.Key, r.Body = "launch_preview", "", []byte(digest+"}")
		h.failure = fmt.Errorf("reason: %w", Refusal(code))
		l.check(r, code)
		if got := denialReason(code); got != code {
			t.Error("denial", got)
		}
		h.failure = nil
		r.Action, r.Key = "launch", uuid.NewString()
		r.Body = []byte(digest + `,"expectedRevision":3,"planDigest":"` + testDigest + `"}`)
		id := l.check(r, "accepted").Submission.JobID
		h.execute = func(_ context.Context, _ Job, r Request, start func() bool) Result {
			if r.Selection.Folder == nil || *r.Selection.Folder != "" {
				t.Error("lost the default folder")
			}
			start()
			return Result{Failed, code}
		}
		run(t, l.queue)
		view := req("job")
		view.Session, view.Target = r.Session, id
		if got := l.check(view, "job").Job.ResultCode; got != code {
			t.Error("result", got)
		}
	}
}

func TestFolderResult(t *testing.T) {
	for _, tc := range [][4]string{
		{copyUploads, "writable_link: app/a: b", "writable_link", "app/a: b"},
		{copyUploads, "writable_changed", "writable_changed", ""},
		{copyUploads, "unavailable: x", "", ""},
		{"launch", "writable_link: x", "", ""},
		{"launch", "folder_health", "folder_health", ""},
	} {
		if code, path := folderResult(tc[0], tc[1]); code != tc[2] || path != tc[3] {
			t.Error(tc, code, path)
		}
	}
}

func TestDeploymentVerification(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		l, h, r := actionLab(t)
		r.Action = "approve-origin"
		set := func(domain string) {
			r.Body = []byte(fmt.Sprintf(`{"origin":"https://service.test","typedDomain":"%s","planDigest":"%s","expectedRevision":3}`, domain, testDigest))
		}
		set("other.test")
		l.check(r, "invalid")
		set("one.test")
		l.check(r, "reauth_required")
		v := r
		v.Action = "reauth"
		v.Body = nil
		v.Target = ""
		v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
		v.Password = []byte("wrong")
		l.check(v, "stale_plan")
		preview := r
		preview.Action += "_preview"
		preview.Key = ""
		preview.Body = []byte(`{"origin":"https://service.test"}`)
		l.check(preview, "deployment_preview")
		l.check(v, "reauth_denied")
		l.check(l.credentials(), "throttled")
		l.at = l.at.Add(time.Second)
		v.Password = []byte(testPassword)
		l.check(v, "verified")
		l.at = l.at.Add(120 * time.Second)
		l.check(r, "reauth_required")
		l.check(v, "verified")
		other := r
		other.Key = uuid.NewString()
		l.check(other, "reauth_required")
		// A failed insert must leave both the queue and grant untouched.
		_, e := l.s.db.Exec("CREATE TEMP TRIGGER fail_insert BEFORE INSERT ON requests BEGIN SELECT RAISE(ABORT,'test'); END")
		must(t, e)
		l.check(r, "unavailable")
		assertCount(t, l.s.db, 0, "api_actions")
		_, e = l.s.db.Exec("DROP TRIGGER fail_insert")
		must(t, e)
		id := l.check(r, "accepted").Submission.JobID
		if len(l.grants) != 0 {
			t.Fatal("grant survived acceptance")
		}
		l.at = l.at.Add(5 * time.Minute)
		if l.check(r, "replayed").Submission.JobID != id {
			t.Fatal("retry")
		}
		logout := req("logout")
		logout.Session = r.Session
		logout.Proof = r.Proof
		l.check(logout, "logout_ok")
		if revoke {
			must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
			state(t, l.queue, id, Cancelled)
			continue
		}
		h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
			if r.Selection.Origin != "https://service.test" || !start() {
				t.Fatal("grant expired after admission")
			}
			return Result{Success, "complete"}
		}
		run(t, l.queue)
		state(t, l.queue, id, Success)
		assertCount(t, l.s.db, 1, "audit WHERE event='approve-origin.accepted'")
	}
}

func TestDeploymentPublication(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action = "activate"
	candidate := uuid.NewString()
	preview := r
	preview.Action += "_preview"
	preview.Key = ""
	preview.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"public"}`, candidate))
	l.check(preview, "deployment_preview")
	confirm := func(extra string) {
		r.Body = []byte(fmt.Sprintf(`{"candidateId":"%s","visibility":"public","expectedRevision":3,"typedDomain":"one.test","planDigest":"%s"%s}`, candidate, testDigest, extra))
	}
	confirm("")
	l.check(r, "stale_plan")
	l.check(preview, "deployment_preview")
	confirm(`,"publish":true`)
	l.check(r, "reauth_required")
	v := r
	v.Action = "reauth"
	v.Body = nil
	v.Target = ""
	v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
	v.Password = []byte(testPassword)
	second := l.check(l.credentials(), "login_ok")
	wrong := v
	wrong.Proof, wrong.Session = second.Proof, second.Token
	l.check(wrong, "stale_plan")
	l.check(v, "verified")
	// Sessions persist across a service restart. Pending verification does not.
	l.authenticator = &authenticator{s: l.s, queue: l.queue, authority: l.authority, now: l.now, hash: l.hash}
	l.check(r, "reauth_required")
	l.check(v, "stale_plan")
	l.check(preview, "deployment_preview")
	l.check(v, "verified")
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("repeated publication")
	}
	assertCount(t, l.s.db, 1, "audit WHERE event='loopback.publish' AND job='"+id+"'")
	h.execute = func(_ context.Context, _ Job, r Request, begin func() bool) Result {
		if !r.Publish || !begin() {
			t.Fatal("lost publication")
		}
		return Result{Failed, "port_reserved"}
	}
	run(t, l.queue)
	assertCount(t, l.s.db, 1, "audit WHERE event='activate.transition' AND job=? AND outcome='failed'", id)
	assertCount(t, l.s.db, 2, "audit WHERE event='reauth.verified' AND target='"+r.Target+"' AND outcome='activate'")
}

func TestDeploymentRollbackWithdrawnBeforeYield(t *testing.T) {
	l, h, r := actionLab(t)
	id := l.check(r, "accepted").Submission.JobID
	h.execute = func(ctx context.Context, j Job, r Request, start func() bool) Result {
		if !CanYieldToRollback(ctx) {
			t.Fatal("authorized rollback not recognized")
		}
		must(t, l.admin.Control(ctx, "operator.revoke"))
		if CanYieldToRollback(ctx) || start() {
			t.Fatal("withdrawn rollback")
		}
		return Result{State: Failed}
	}
	run(t, l.queue)
	state(t, l.queue, id, Cancelled)
}

func publishRollback(t *testing.T) (*authLab, *actionFixture, management.Request, management.Request) {
	t.Helper()
	l, h, r := actionLab(t)
	h.publish = true
	p := r
	p.Action = "rollback_preview"
	p.Body = nil
	p.Key = ""
	l.check(p, "rollback_preview")
	v := r
	v.Action = "reauth"
	v.Target = ""
	v.Body = nil
	v.Password = []byte(testPassword)
	v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
	l.check(r, "stale_plan")
	l.check(v, "stale_plan")
	l.check(p, "rollback_preview")
	r.Body = []byte(fmt.Sprintf(`{"expectedRevision":3,"typedDomain":"one.test","planDigest":"%s","publish":true}`, testDigest))
	l.check(r, "reauth_required")
	return l, h, r, v
}

func TestDeploymentPublishRollback(t *testing.T) {
	l, h, r, v := publishRollback(t)
	l.check(v, "verified")
	const n = 8
	replies := make(chan management.Response, n)
	for range n {
		go func() { replies <- l.handle(t.Context(), r) }()
	}
	var id string
	accepted := 0
	for range n {
		res := <-replies
		if res.Code == "accepted" {
			accepted++
		} else if res.Code != "replayed" {
			t.Fatal(res.Code)
		}
		if id != "" && res.Submission.JobID != id {
			t.Fatal("two jobs")
		}
		id = res.Submission.JobID
	}
	if accepted != 1 || len(l.grants) != 0 {
		t.Fatal(accepted)
	}
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if !r.Publish || !start() {
			t.Fatal("lost publication")
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	for _, event := range []struct{ name, outcome string }{{"loopback.publish", "accepted"}, {"rollback.transition", Success}} {
		assertCount(t, l.s.db, 1, "audit WHERE event=? AND job=? AND outcome=?", event.name, id, event.outcome)
	}
}

func TestDeploymentReauthResetDuringHash(t *testing.T) {
	l, _, _, v := publishRollback(t)
	l.hash = func(ctx context.Context, salt, password []byte) ([]byte, error) {
		must(t, l.admin.password(ctx, true, []byte(testPassword), testHash))
		return testHash(ctx, salt, password)
	}
	l.check(v, "unavailable")
	if len(l.grants) != 0 {
		t.Fatal("stale grant")
	}
	assertCount(t, l.s.db, 0, "audit WHERE event='reauth.verified'")
}

func TestDeploymentReauthThrottle(t *testing.T) {
	l, _, r, v := publishRollback(t)
	l.at = l.at.Add(3 * time.Minute).Truncate(time.Minute)
	l.hashing.Lock()
	busy := l.check(v, "busy")
	l.hashing.Unlock()
	if busy.Retry != 1 {
		t.Fatal(busy)
	}
	v.Password = []byte("incorrect")
	for _, sec := range []int{1, 2, 4, 8, 16, 30, 30} {
		if l.check(v, "reauth_denied").Retry != sec || l.check(v, "throttled").Retry != sec {
			t.Fatal(sec)
		}
		l.at = l.at.Add(time.Duration(sec) * time.Second)
	}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	l.at = l.at.Add(121 * time.Second).Truncate(time.Minute).Add(time.Minute)
	l.check(v, "verified") // replace an expired grant without submitting it
	l.at = l.at.Add(2 * time.Minute)
	const n = 500
	for range n {
		l.check(r, "reauth_required")
	}
	must(t, l.s.denied.flush(l.s.db))
	assertCount(t, l.s.db, 1, "denials WHERE reason='reauth_required' AND minute=? AND total=?", l.at.Unix()/60, n)
	assertCount(t, l.s.db, 2, "denials WHERE reason='reauth_expired' AND total=1")
	assertCount(t, l.s.db, 2, "audit WHERE event='reauth.verified'")
	assertCount(t, l.s.db, 0, "requests")
}

func TestFirstActionSettingDraft(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action = "env-set"
	value := strings.Repeat("<&", 8192)
	preview := r
	preview.Action += "_preview"
	preview.Key = ""
	preview.Body = []byte(fmt.Sprintf(`{"name":"VALUE","kind":"secret","mode":"add","value":"%s"}`, value))
	begin := func() string {
		p := l.check(preview, "deployment_preview").Deployment
		if !slices.Equal(p.Requires, []string{"password"}) || p.Draft == "" {
			t.Fatal("missing draft")
		}
		r.Body = []byte(fmt.Sprintf(`{"name":"VALUE","kind":"secret","mode":"add","draftId":"%s","typedDomain":"one.test","planDigest":"%s","expectedRevision":3}`, p.Draft, testDigest))
		return p.Draft
	}
	verify := func() {
		v := r
		v.Action, v.Target, v.Body = "reauth", "", nil
		v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
		v.Password = []byte(testPassword)
		l.check(v, "verified")
	}
	first := begin()
	verify()
	old := r
	second := begin()
	if first == second {
		t.Fatal("reused reference")
	}
	l.check(old, "draft_expired")
	l.check(r, "reauth_required")
	cancel := preview
	cancel.Action = "env-set_cancel"
	cancel.Body = []byte(fmt.Sprintf(`{"draftId":"%s"}`, second))
	l.check(cancel, "verified")
	l.check(r, "draft_expired")
	begin()
	l.at = l.at.Add(120 * time.Second)
	l.check(r, "draft_expired")
	begin()
	verify()
	lookup := r
	lookup.Action = "env-set_lookup"
	lookup.Body = []byte("{}")
	l.check(lookup, "not_found")
	replies := make(chan management.Response, 2)
	for range 2 {
		go func() { replies <- l.handle(t.Context(), r) }()
	}
	firstReply, secondReply := <-replies, <-replies
	if firstReply.Code == "replayed" {
		firstReply, secondReply = secondReply, firstReply
	}
	if firstReply.Code != "accepted" || secondReply.Code != "replayed" || firstReply.Submission.JobID != secondReply.Submission.JobID {
		t.Fatal(firstReply.Code, secondReply.Code)
	}
	id := firstReply.Submission.JobID
	if len(l.grants)+len(l.reviews) != 0 {
		t.Fatal("kept draft or grant")
	}
	l.at = l.at.Add(3 * time.Minute)
	for _, replay := range []management.Request{r, lookup} {
		if l.check(replay, "replayed").Submission.JobID != id {
			t.Fatal("lost original receipt")
		}
	}
	lookup.Target = uuid.NewString()
	l.check(lookup, "not_found")
	h.execute = func(_ context.Context, j Job, req Request, start func() bool) Result {
		if req.Selection.Value == nil || *req.Selection.Value != value || !start() {
			t.Fatal("setting changed")
		}
		// The same accepted request with a different value must produce
		// the same permanent queue, export and inventory identity.
		other := "another secret"
		req.Selection.Value = &other
		raw, e := json.Marshal(req)
		must(t, e)
		fp := l.s.requestFingerprint(j.Actor, j.Environment, req, raw)
		var request, action []byte
		must(t, l.s.db.QueryRow("SELECT r.fingerprint,a.fingerprint FROM requests r JOIN api_actions a ON a.job=r.id WHERE r.id=?", j.ID).Scan(&request, &action))
		if !bytes.Equal(fp, j.Fingerprint[:]) || !bytes.Equal(fp, request) || !bytes.Equal(fp, action) {
			t.Fatal("value affected permanent identity")
		}
		rows, e := l.s.db.Query(actionJobs+" AND id=?", j.ID)
		must(t, e)
		defer rows.Close()
		if !rows.Next() {
			t.Fatal("missing export")
		}
		evidence, e := verifiedRow(rows, l.s)
		must(t, e)
		original, e := json.Marshal(evidence)
		must(t, e)
		public, ok := management.ParseDeployment(r.Action, r.Body)
		if !ok || public.Value != nil {
			t.Fatal("unexpected submission value")
		}
		wire, e := json.Marshal(public)
		must(t, e)
		evidence.Inputs = l.s.mac("actions/input/env-set/"+r.Target, wire)
		evidence.Fingerprint = fp
		revised, e := json.Marshal(evidence)
		must(t, e)
		if !bytes.Equal(original, revised) || evidence.stamp(l.s) != j.Action {
			t.Fatal("changed exported row or binding")
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
}

func TestSettingDraftWithdrawn(t *testing.T) {
	for _, reset := range []bool{true, false} {
		l, _, r := actionLab(t)
		r.Key = ""
		r.Action = "env-set_preview"
		r.Body = []byte(`{"name":"VALUE","kind":"secret","mode":"add","value":"temporary"}`)
		l.check(r, "deployment_preview")
		if reset {
			must(t, l.admin.password(t.Context(), true, []byte(testPassword), testHash))
		} else {
			must(t, l.admin.Control(t.Context(), "operator.revoke"))
		}
		deadline := time.Now().Add(4 * time.Second)
		for {
			l.mu.Lock()
			n := len(l.reviews)
			l.mu.Unlock()
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("retained revoked draft")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func TestDatabaseAdmission(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		l, h, r := actionLab(t)
		r.Action = "database-create"
		r.Body = []byte(fmt.Sprintf(`{"name":"orders","typedDomain":"one.test","expectedRevision":3,"planDigest":"%s"}`, testDigest))
		preview := r
		preview.Action += "_preview"
		preview.Key = ""
		preview.Body = []byte(`{"name":"orders"}`)
		l.check(preview, "deployment_preview")
		id := l.check(r, "accepted").Submission.JobID
		if l.check(r, "replayed").Submission.JobID != id {
			t.Fatal("duplicate")
		}
		h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
			if r.Selection.Name != "orders" {
				t.Fatal(r.Selection.Name)
			}
			state(t, l.queue, id, "queued")
			if withdraw {
				_, e := l.queue.Cancel(id)
				must(t, e)
				if start() {
					t.Fatal("withdrawn job claimed")
				}
				return Result{State: Blocked}
			}
			if !start() {
				t.Fatal("claim failed")
			}
			state(t, l.queue, id, background)
			if _, err := l.queue.Cancel(id); err == nil {
				t.Fatal("cancelled after claim")
			}
			return Result{Success, "complete"}
		}
		_, e := l.queue.runData(t.Context())
		must(t, e)
		if withdraw {
			state(t, l.queue, id, Cancelled)
		} else {
			state(t, l.queue, id, Success)
		}
		assertCount(t, l.s.db, 1, "audit WHERE event='database-create.accepted'")
	}
}

// The page shows a refused name beside its field, in the review and also when
// somebody took the name between the review and the confirmation.
func TestRefusedField(t *testing.T) {
	l, h, r := actionLab(t)
	r.Action = "database-create"
	r.Body = []byte(fmt.Sprintf(`{"name":"orders","typedDomain":"one.test","expectedRevision":3,"planDigest":"%s"}`, testDigest))
	preview := r
	preview.Action += "_preview"
	preview.Key = ""
	preview.Body = []byte(`{"name":"orders"}`)
	h.failure = site.InField(site.FieldOwner, Refusal("name_taken"))
	for _, r := range []management.Request{preview, r} {
		if got := l.check(r, "name_taken"); got.Field != "owner" || got.Variable != "" {
			t.Errorf("%s: %+v", r.Action, got)
		}
	}
	h.failure = Refusal("database_incomplete")
	if got := l.check(preview, "database_incomplete"); got.Field != "" {
		t.Errorf("%+v", got)
	}
	r.Action, r.Revision = "backup", new(int64)
	*r.Revision, r.Body = 3, nil
	l.check(r, "database_incomplete")
}
