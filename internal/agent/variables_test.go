// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

// Several variables go from the review to the queue without any value in the
// submission, in an answer or in a file of the agent.
func TestSeveralVariablesDraft(t *testing.T) {
	l, h, r := actionLab(t)
	const secret = "protected-fixture-value"
	preview := r
	preview.Action, preview.Key = "env-set_preview", ""
	preview.Body = []byte(`{"variables":[{"name":"ONE","kind":"secret","mode":"add","value":"` + secret + `"},{"name":"TWO","kind":"setting","mode":"replace","value":""},{"name":"THREE","kind":"secret","mode":"add","link":"DB_HOST"}],"restart":true}`)
	res := l.check(preview, "deployment_preview")
	if raw, _ := json.Marshal(res); bytes.Contains(raw, []byte(secret)) {
		t.Fatal("value in the review")
	}
	r.Action = "env-set"
	body := func(count int) []byte {
		return []byte(fmt.Sprintf(`{"count":%d,"restart":true,"draftId":"%s","planDigest":"%s","expectedRevision":3}`, count, res.Deployment.Draft, testDigest))
	}
	v := r
	v.Action, v.Target, v.Body = "reauth", "", nil
	v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	r.Body = body(2)
	l.check(r, "invalid")
	r.Body = body(3)
	id := l.check(r, "accepted").Submission.JobID
	if l.check(r, "replayed").Submission.JobID != id {
		t.Fatal("not the same job")
	}
	h.execute = func(_ context.Context, j Job, req Request, start func() bool) Result {
		list := req.Selection.Variables
		if len(list) != 3 || *list[0].Value != secret || *list[1].Value != "" || list[2].Value != nil || list[2].Link != "DB_HOST" || !req.Selection.Restart || !start() {
			t.Fatalf("%+v", list)
		}
		// Another value would leave the same permanent identity.
		other := "another"
		list[0].Value = &other
		raw, e := json.Marshal(req)
		must(t, e)
		if fp := l.s.requestFingerprint(j.Actor, j.Environment, req, raw); !bytes.Equal(fp, j.Fingerprint[:]) {
			t.Fatal("value affected permanent identity")
		}
		if *list[0].Value != other {
			t.Fatal("the fingerprint changed the request")
		}
		return Result{Success, "complete"}
	}
	var path string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	files, e := filepath.Glob(path + "*")
	must(t, e)
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for _, file := range files {
		raw, e := os.ReadFile(file)
		must(t, e)
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("plain value in", file)
		}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)
}
