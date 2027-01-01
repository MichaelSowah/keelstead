// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

type ciJobFixture struct {
	*actionFixture
	err error
}

func (f *ciJobFixture) BindPush(_ context.Context, id string, in CIDeployment) (Request, Binding, error) {
	b := f.binding
	b.Environment = in.Site
	return Request{ID: id, Operation: "update", Domain: "one.test", ExpectedRevision: 3, CI: &in}, b, f.err
}

func ciJobLab(t *testing.T) (*authLab, *ciJobFixture, management.Request, CIDeployment) {
	t.Helper()
	l, h, r := actionLab(t)
	f := &ciJobFixture{actionFixture: h}
	l.queue.host = f
	return l, f, r, CIDeployment{Site: r.Target, Key: testDigest, Files: uuid.NewString()}
}

func (l *authLab) pushed(in CIDeployment) Job {
	l.t.Helper()
	j, err := l.queue.SubmitCI(uuid.NewString(), in)
	must(l.t, err)
	return j
}

// What CI asks for names the site, the key and one version, and nothing else.
// Such a request comes only over its own action of the local socket.
func TestCIJobRequest(t *testing.T) {
	l, f, _, in := ciJobLab(t)
	id := uuid.NewString()
	bad := map[string]CIDeployment{
		"no site":       {Key: in.Key, Files: in.Files},
		"no key":        {Site: in.Site, Files: in.Files},
		"wrong key":     {Site: in.Site, Key: "SHA256:x", Files: in.Files},
		"nothing":       {Site: in.Site, Key: in.Key},
		"wrong files":   {Site: in.Site, Key: in.Key, Files: "../x"},
		"wrong image":   {Site: in.Site, Key: in.Key, Image: "php:8"},
		"two versions":  {Site: in.Site, Key: in.Key, Files: in.Files, Image: updateImageOf("one")},
		"wrong site id": {Site: "one.test", Key: in.Key, Files: in.Files},
	}
	for name, v := range bad {
		if _, err := l.queue.SubmitCI(id, v); err == nil {
			t.Error("accepted: " + name)
		}
	}
	if _, err := l.queue.SubmitCI("x", in); err == nil {
		t.Error("accepted a wrong ID")
	}
	assertCount(t, l.s.db, 0, "requests")
	// Not over the way of root's own requests, and only by the same version.
	r := request("rollback")
	r.CI = &in
	if _, err := l.queue.Submit(r); err == nil {
		t.Fatal("submitted by root")
	}
	if validSealed(Request{ID: id, Operation: "update", Domain: "one.test", ExpectedRevision: 3, CI: &in}, l.queue.id(t)) {
		t.Fatal("sealed for the operator")
	}
	for op, want := range map[string]bool{"update": true, "restart": false, "rollback": false} {
		if validSealed(Request{ID: id, Operation: op, Domain: "one.test", ExpectedRevision: 3, CI: &in}, CIActor) != want {
			t.Fatal(op)
		}
	}
	if validSealed(Request{ID: id, Operation: "update", Domain: "one.test", ExpectedRevision: 3}, CIActor) {
		t.Fatal("sealed without what CI sent")
	}
	for _, m := range []Message{
		{Version: "v0.4.5", Action: "ci", ID: id, CI: &in}, {Version: Version, Action: "ci", ID: id},
		{Version: Version, Action: "ci", CI: &in}, {Version: Version, Action: "get", ID: id, CI: &in},
	} {
		m.Protocol = Protocol
		if reply := l.queue.handle(m); reply.Error == "" || reply.Job != nil {
			t.Fatal(m, reply)
		}
	}
	reply := l.queue.handle(Message{Protocol: Protocol, Version: Version, Action: "ci", ID: id, CI: &in})
	if reply.Error != "" || reply.Job == nil || reply.Job.State != "queued" || reply.Job.Actor != CIActor {
		t.Fatal(reply)
	}
	// Asked again after a lost answer, it is the same job. Nothing else may use
	// its ID.
	if again := l.queue.handle(Message{Protocol: Protocol, Version: Version, Action: "ci", ID: id, CI: &in}); again.Error != "" || again.Job.ID != id {
		t.Fatal(again)
	}
	other := in
	other.Files = uuid.NewString()
	if _, err := l.queue.SubmitCI(id, other); err == nil {
		t.Fatal("another version under the same ID")
	}
	assertCount(t, l.s.db, 1, "requests")
	must(t, checkActions(l.s))
	f.err = Refusal("not_found")
	if _, err := l.queue.SubmitCI(uuid.NewString(), in); err == nil || err.Error() != "not_found" {
		t.Fatal(err)
	}
}

func updateImageOf(name string) string {
	return "registry.test/" + name + "@sha256:" + strings.Repeat("a", 64)
}

func (q *Queue) id(t *testing.T) (id string) {
	t.Helper()
	must(t, q.store.db.QueryRow("SELECT id FROM accounts").Scan(&id))
	return id
}

// The job runs in the lane of the updates, whether or not anybody uses the
// dashboard. The host gets the whole request.
func TestCIJobRuns(t *testing.T) {
	for _, operator := range []bool{true, false} {
		l, h, _, in := ciJobLab(t)
		if !operator {
			must(t, l.admin.Control(t.Context(), "api.disable"))
		}
		ran := 0
		h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
			if j.Actor != CIActor || r.CI == nil || *r.CI != in || r.Selection != nil || r.PlanDigest != "" || r.ExpectedRevision != 3 || !start() {
				t.Errorf("%+v %+v", j, r)
			}
			ran++
			return Result{Success, "complete"}
		}
		id := l.pushed(in).ID
		if did, err := l.queue.runLane(t.Context(), "update"); err != nil || !did || ran != 1 {
			t.Fatal(operator, did, ran, err)
		}
		state(t, l.queue, id, Success)
		must(t, checkActions(l.s))
	}
}

// The site takes one change at a time, whoever makes it.
func TestCIJobBesideTheDashboard(t *testing.T) {
	refused := func(l *authLab, in CIDeployment, want string) {
		l.t.Helper()
		_, err := l.queue.SubmitCI(uuid.NewString(), in)
		var code Refusal
		if !errors.As(err, &code) || string(code) != want {
			l.t.Fatalf("%v, want %s", err, want)
		}
	}
	l, _, r, in := ciJobLab(t)
	first := l.pushed(in)
	l.check(updateBody(r), "change_pending")
	refused(l, in, "change_pending")
	must(t, l.s.finish(first.ID, Result{Success, "complete"}))
	id := l.check(updateBody(r), "accepted").Submission.JobID
	refused(l, in, "change_pending")
	must(t, l.s.finish(id, Result{Review, "interrupted"}))
	refused(l, in, "review_hold")
	_, err := l.queue.acknowledge(id, false)
	must(t, err)
	must(t, l.queue.pause(true))
	refused(l, in, "dispatch_paused")
	must(t, l.queue.pause(false))
	l.queue.reason = "blocked"
	refused(l, in, "dispatch_blocked")
	l.queue.reason = ""
	l.queue.stopping = true
	refused(l, in, "agent_stopping")
	l.queue.stopping = false

	// Pushes to other sites do not take the two places of the dashboard.
	for range 3 {
		other := in
		other.Site = uuid.NewString()
		l.pushed(other)
	}
	l.check(updateBody(r), "replayed")
	next := updateBody(r)
	next.Key = uuid.NewString()
	id = l.check(next, "accepted").Submission.JobID
	// It waits for the ones before it, and they do not wait for it.
	j, err := l.queue.managementJob(t.Context(), l.queue.host.(managementReader), everything, id)
	must(t, err)
	if j.State != "queued" {
		t.Fatal(j)
	}
	// Two deployments of the dashboard leave room for a push too.
	next.Key, next.Target = uuid.NewString(), uuid.NewString()
	l.check(next, "accepted")
	other := in
	other.Site = uuid.NewString()
	l.pushed(other)
}

// Jobs, the activity of a site and the audit log say that CI did it, and with
// which key.
func TestCIJobRead(t *testing.T) {
	l, h, r, in := ciJobLab(t)
	id := l.pushed(in).ID
	j, err := l.queue.managementJob(t.Context(), h, everything, id)
	must(t, err)
	if j.Source != "ci" || j.Operation != "update" || j.CanCancel || !j.BlocksLaterChanges {
		t.Fatalf("%+v", j)
	}
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 100)
	must(t, err)
	at := slices.IndexFunc(events, func(e management.AuditEvent) bool { return e.Event == "update.accepted" })
	if at < 0 || events[at].Actor != "ci" || events[at].Fingerprint == "" || events[at].Job != id || events[at].Target != r.Target {
		t.Fatalf("%+v", events)
	}
	var out strings.Builder
	must(t, l.admin.Export(t.Context(), &out))
	if !strings.Contains(out.String(), `"actor":"ci","event":"update.accepted"`) || strings.Contains(out.String(), CIActor) {
		t.Fatal(out.String())
	}
	must(t, l.s.finish(id, Result{Failed, "commands_finished"}))
	if j, err = l.queue.managementJob(t.Context(), h, everything, id); err != nil || j.ResultCode != "commands_finished" {
		t.Fatal(j, err)
	}
	// The page names every other reason of such a job too.
	for _, code := range []string{"stopped_key", "commands_off", "backup_missing", "copy_not_ready", "migration_doubt"} {
		id = l.pushed(in).ID
		must(t, l.s.finish(id, Result{Failed, code}))
		if j, err = l.queue.managementJob(t.Context(), h, everything, id); err != nil || j.ResultCode != code {
			t.Error(code, j.ResultCode, err)
		}
	}
}

// A job that waited for an agent of another version ends. CI hears about it and
// runs again, and nobody has to cancel it by hand.
func TestCIJobOfAnotherVersion(t *testing.T) {
	l, h, r, in := ciJobLab(t)
	id := l.pushed(in).ID
	must(t, l.queue.recover())
	state(t, l.queue, id, "queued")
	_, err := l.s.db.Exec("UPDATE requests SET version='v0.4.5' WHERE id=?", id)
	must(t, err)
	must(t, l.queue.recover())
	state(t, l.queue, id, Cancelled)
	must(t, checkActions(l.s))

	// One that already ran is settled by the host, like every update.
	in.Site = r.Target
	id = l.pushed(in).ID
	if ok, e := l.s.claimData(t.Context(), id, "update"); e != nil || !ok {
		t.Fatal(ok, e)
	}
	h.recovered = Result{Failed, "command_failed"}
	must(t, l.queue.recover())
	state(t, l.queue, id, Failed)
}

// An agent of the earlier version that finds such a job knows neither its actor
// nor its request. These are its own statements: the job stays visible, nothing
// runs, and it can be cancelled.
func TestCIJobAfterAReturn(t *testing.T) {
	l, _, _, in := ciJobLab(t)
	id := l.pushed(in).ID
	_, err := l.s.db.Exec("UPDATE requests SET state='incompatible',step='cancel and resubmit after review' WHERE state='queued' AND version<>?", "v0.4.5")
	must(t, err)
	must(t, checkActions(l.s))
	var data []byte
	must(t, l.s.db.QueryRow("SELECT binding FROM requests WHERE id=?", id).Scan(&data))
	var b map[string]any
	must(t, json.Unmarshal(data, &b))
	for name := range b {
		if !slices.Contains([]string{"Action", "Server", "Environment", "StageID", "Inventory", "Config"}, name) {
			t.Error("the earlier agent does not know", name)
		}
	}
	if _, err = l.queue.Cancel(id); err != nil {
		t.Fatal(err)
	}
	state(t, l.queue, id, Cancelled)
}
