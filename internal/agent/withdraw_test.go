// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"github.com/google/uuid"
	"testing"
)

func TestDashboardWithdraw(t *testing.T) {
	for _, kind := range []string{"backup", "rollback", "register"} {
		l, _, r := actionLab(t)
		if kind == "backup" {
			l, _, r = backupLab(t)
		}
		if kind == "register" {
			r = registration(r, "sample")
		}
		id := l.check(r, "accepted").Submission.JobID
		r.Action = "job_cancel"
		r.Key = ""
		r.Revision = nil
		r.Body = nil
		r.Target = uuid.NewString()
		l.check(r, "not_found")
		r.Target = id
		l.check(r, "job_cancelled")
		l.check(r, "job_cancelled")
		state(t, l.queue, id, Cancelled)
		assertCount(t, l.s.db, 1, "audit WHERE job=? AND outcome='cancelled'", id)
	}
}
