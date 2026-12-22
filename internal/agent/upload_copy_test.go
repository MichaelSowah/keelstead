// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"testing"
)

type privateFixture struct {
	*actionFixture
	parent, baseline string
}

func (f *privateFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	p, b, e := f.actionFixture.ManagementDeployment(ctx, id, op, in)
	p.Revision = 0
	p.StageDomain = "source.test"
	b.Source = &UploadSource{Production: f.parent, ProductionRevision: 1, Baseline: f.baseline, Version: 1}
	return p, b, e
}
func TestUploadCopyAdmission(t *testing.T) {
	l, h, r := actionLab(t)
	f := &privateFixture{h, uuid.NewString(), uuid.NewString()}
	l.queue.host = f
	preview := r
	preview.Key = ""
	preview.Action = copyUploads + "_preview"
	preview.Body = []byte("{}")
	l.check(preview, "deployment_preview")
	v := r
	v.Action = "reauth"
	v.Body = nil
	v.Target = ""
	v.Password = []byte(testPassword)
	v.Verification = &management.Verification{Operation: copyUploads, Environment: r.Target, Plan: testDigest}
	l.check(v, "verified")
	r.Action = copyUploads
	r.Body = []byte(fmt.Sprintf(`{"consent":true,"typedDomain":"one.test","expectedRevision":0,"planDigest":"%s"}`, testDigest))
	id := l.check(r, "accepted").Submission.JobID
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if j.peer() != f.parent || j.Pair != nil || j.StageID != "" || r.Selection.StageDomain != "source.test" || !start() {
			t.Fatal("copy binding")
		}
		return Result{Success, "complete"}
	}
	did, e := l.queue.runData(t.Context())
	must(t, e)
	if !did {
		t.Fatal("not selected")
	}
	state(t, l.queue, id, Success)
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("replay")
	}
	must(t, checkActions(l.s))
}
