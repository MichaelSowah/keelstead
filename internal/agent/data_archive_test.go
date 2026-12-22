// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

type archiveFixture struct {
	*actionFixture
	runs, closed int
}

func (f *archiveFixture) ManagementDeployment(c context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	if !serverAction(op) {
		return f.actionFixture.ManagementDeployment(c, id, op, in)
	}
	b := serverBinding(f.binding.Server, f.binding.Inventory)
	return management.DeploymentPlan{Domain: "SERVER", Action: op, Protected: management.RuntimeProtected(op), Plan: testDigest, ServerID: b.Server}, b, nil
}
func (f *archiveFixture) ArchiveAction(c context.Context, j Job, r Request, claim func() bool) (Result, ArchiveWork) {
	if !claim() {
		return Result{State: "waiting"}, nil
	}
	return Result{}, f
}
func (f *archiveFixture) Run(c context.Context, allow func() bool) Result {
	if !allow() {
		return Result{Failed, "transfer_failed"}
	}
	f.runs++
	return Result{Success, "complete"}
}
func (f *archiveFixture) Close()                             { f.closed++ }
func (f *archiveFixture) RecoverArchive(Job, Request) Result { return Result{Review, "interrupted"} }
func TestArchiveHandoff(t *testing.T) {
	for _, host := range []bool{false, true} {
		l, h, r := actionLab(t)
		f := &archiveFixture{actionFixture: h}
		l.queue.host = f
		target := r.Target
		op, body, domain, revision := "site-backup-offsite", "{}", "one.test", 3
		if host {
			r.Target = ""
			target = h.binding.Server
			op = "host-backup"
			body = `{"mode":"offsite"}`
			domain = "SERVER"
			revision = 0
		}
		preview := r
		preview.Action = op + "_preview"
		preview.Key = ""
		preview.Body = []byte(body)
		l.check(preview, "deployment_preview")
		v := r
		v.Action = "reauth"
		v.Body = nil
		v.Target = ""
		v.Verification = &management.Verification{Environment: target, Operation: op, Plan: testDigest}
		v.Password = []byte(testPassword)
		l.check(v, "verified")
		r.Action = op
		extra := ""
		if host {
			extra = `"mode":"offsite",`
		}
		r.Body = []byte(fmt.Sprintf(`{%s"expectedRevision":%d,"typedDomain":"%s","planDigest":"%s"}`, extra, revision, domain, testDigest))
		id := l.check(r, "accepted").Submission.JobID
		if l.check(r, "replayed").Submission.JobID != id {
			t.Fatal("duplicate")
		}
		local := r
		local.Action = "backup"
		local.Body = nil
		local.Target = uuid.NewString()
		rev := int64(3)
		local.Revision = &rev
		l.check(local, "conflict")
		did, e := l.queue.runLane(t.Context(), true)
		must(t, e)
		if !did || len(l.queue.transfers) != 1 {
			t.Fatal("handoff")
		}
		state(t, l.queue, id, background)
		assertCount(t, l.s.db, 1, "requests WHERE state='background' AND step='await-transfer'")
		did, e = l.queue.runData(t.Context())
		must(t, e)
		if !did || f.runs != 1 || f.closed != 1 {
			t.Fatal("transfer")
		}
		state(t, l.queue, id, Success)
		r.Key = uuid.NewString()
		l.check(r, "backup_limit")
	}
}

func TestBackupCrossKey(t *testing.T) {
	l, h, r := backupLab(t)
	l.queue.host = &actionFixture{submissionHost: h}
	l.check(r, "accepted")
	r.Revision = nil
	r.Action = "site-verify"
	r.Body = []byte(fmt.Sprintf(`{"archiveId":"%s","expectedRevision":3,"planDigest":"%s"}`, uuid.NewString(), testDigest))
	l.check(r, "conflict")
}
