// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestPublishAdmission(t *testing.T) {
	l, h, r := actionLab(t)
	preview := r
	preview.Action, preview.Key, preview.Body = "publish_preview", "", []byte(`{"domain":"shop.example.org"}`)
	submit := func() {
		r.Action, r.Key = "publish", uuid.NewString()
		r.Body = []byte(`{"domain":"shop.example.org","expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	}
	// The page can show what is wrong with the name. A job cannot start.
	h.dns = "missing"
	p := l.check(preview, "deployment_preview").Deployment
	if p.DNS != "missing" || p.NewDomain != "shop.example.org" || p.Domain != "one.test" || len(p.Requires) != 0 {
		t.Fatalf("%+v", p)
	}
	submit()
	l.check(r, "dns_missing")
	h.dns = "elsewhere"
	if p = l.check(preview, "deployment_preview").Deployment; p.DNS != "elsewhere" {
		t.Fatal(p.DNS)
	}
	h.failure = Refusal("dns_unavailable")
	l.check(preview, "dns_unavailable")
	h.failure = nil
	view := req("job")
	view.Session = r.Session
	for _, c := range []struct{ state, info, code string }{
		{Failed, "dns_missing", "dns_missing"}, {Failed, "dns_unavailable", "dns_unavailable"}, {Failed, "https_failed", "https_failed"},
		{Failed, "publish_failed", "publish_failed"}, {Failed, "settings_pending", "settings_pending"}, {Failed, "something private", "failed"},
		{Review, "scheduler_drain_pending", "scheduler_drain_pending"}, {Success, "complete", "completed"},
	} {
		l, h, r = actionLab(t)
		view.Session = r.Session
		submit()
		id := l.check(r, "accepted").Submission.JobID
		h.execute = func(_ context.Context, _ Job, got Request, start func() bool) Result {
			if got.Selection.Address != "shop.example.org" || got.Domain != "one.test" {
				t.Error(got.Domain, got.Selection)
			}
			start()
			return Result{c.state, c.info}
		}
		run(t, l.queue)
		view.Target = id
		got := l.check(view, "job").Job
		if got.ResultCode != c.code || (got.CommittedRevision == 4) != (c.state == Success) {
			t.Error(c, got.ResultCode, got.CommittedRevision)
		}
		assertCount(t, l.s.db, 1, "audit WHERE event='publish.accepted'")
	}
}
