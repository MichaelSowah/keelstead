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
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/management"
)

// namesFixture reviews what was asked, like the host.
type namesFixture struct {
	*actionFixture
	refused string
	missing []string
	seen    *certificate.Input
}

func (f *namesFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	p, b, err := f.actionFixture.ManagementDeployment(ctx, id, op, in)
	p.Draft, p.DNS = "", ""
	if op == management.InstallCertificate {
		if in.Certificate == nil {
			return p, b, Refusal("draft_expired")
		}
		f.seen = in.Certificate
		p.Certificate = &management.CertificateReview{Missing: f.missing}
	}
	for _, n := range in.Names {
		p.Names = append(p.Names, management.NameReview{Name: n, Refused: f.refused})
	}
	return p, b, err
}

type keyLab struct {
	*authLab
	host    *namesFixture
	preview management.Request
	key     string
}

func newKeyLab(t *testing.T) *keyLab {
	t.Helper()
	l, h, r := actionLab(t)
	f := &namesFixture{actionFixture: h}
	l.queue.host = f
	leaf := certtest.Leaf(t, nil, "one.test")
	key := string(leaf.Key(t))
	r.Action, r.Key = management.InstallCertificate+"_preview", ""
	r.Body, _ = json.Marshal(map[string]any{"names": []string{"one.test"}, "key": key, "certificate": string(leaf.PEM())})
	return &keyLab{l, f, r, key}
}

// review is a new request with its own body, because the agent clears that.
func (l *keyLab) review() management.Request {
	r := l.preview
	r.Body = bytes.Clone(r.Body)
	return r
}

// draft is the entered certificate that waits in the memory of the agent.
func (l *keyLab) draft(t *testing.T) *certificate.Input {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.reviews[digest(l.preview.Session)].draft
	if d == nil || !bytes.Contains(d.certificate.Key, []byte("PRIVATE")) {
		t.Fatal("no draft")
	}
	return d.certificate
}

// submission reviews once more and answers the password question.
func (l *keyLab) submission(t *testing.T) management.Request {
	t.Helper()
	p := l.check(l.review(), "deployment_preview").Deployment
	if p.Draft == "" || len(p.Requires) != 1 || p.Requires[0] != "password" {
		t.Fatalf("%+v", p)
	}
	r := l.review()
	r.Action, r.Key = management.InstallCertificate, uuid.NewString()
	r.Body = fmt.Appendf(nil, `{"names":["one.test"],"draftId":"%s","planDigest":"%s","expectedRevision":3}`, p.Draft, testDigest)
	v := r
	v.Action, v.Target, v.Body = "reauth", "", nil
	v.Verification = &management.Verification{Environment: r.Target, Operation: r.Action, Plan: testDigest}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	return r
}

func (l *keyLab) waiting() int {
	l.queue.mu.Lock()
	defer l.queue.mu.Unlock()
	return len(l.queue.keys)
}

// nowhere searches every file of the queue and every value in it.
func (l *keyLab) nowhere(t *testing.T) {
	t.Helper()
	secret := strings.Split(l.key, "\n")[1]
	var file string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file))
	names, err := filepath.Glob(filepath.Join(filepath.Dir(file), "*"))
	must(t, err)
	if len(names) == 0 {
		t.Fatal("no files")
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			continue // A folder.
		}
		if bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("PRIVATE KEY")) {
			t.Error("the key is in", filepath.Base(name))
		}
	}
	rows, err := l.s.db.Query("SELECT id FROM requests")
	must(t, err)
	var ids []string
	for rows.Next() {
		var id string
		must(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	must(t, rows.Err())
	for _, id := range ids {
		j, err := l.s.lookup(id)
		must(t, err)
		if j.Finished != "" {
			continue
		}
		r, err := l.s.decodeRequest(&j)
		must(t, err)
		data, err := json.Marshal(r)
		must(t, err)
		if r.Selection.Certificate != nil || bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte("PRIVATE")) {
			t.Error("the key is in the sealed request")
		}
	}
}

func TestKeyReachesOnlyTheHost(t *testing.T) {
	l := newKeyLab(t)
	r := l.submission(t)
	l.nowhere(t)
	res := l.check(r, "accepted")
	l.nowhere(t)
	if l.waiting() != 1 || l.check(r, "replayed").Submission.JobID != res.Submission.JobID {
		t.Fatal("lost the key or the receipt")
	}
	l.host.execute = func(_ context.Context, j Job, got Request, start func() bool) Result {
		if got.Selection.Certificate == nil || string(got.Selection.Certificate.Key) != l.key || !start() {
			t.Error("the host did not get the key")
		}
		l.nowhere(t)
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, res.Submission.JobID, Success)
	if _, err := l.queue.runOne(); err != nil || l.waiting() != 0 {
		t.Fatal("kept the key", err)
	}
	l.nowhere(t)
}

// A cancelled job must not leave its key in memory.
func TestKeyOfCancelledJob(t *testing.T) {
	l := newKeyLab(t)
	id := l.check(l.submission(t), "accepted").Submission.JobID
	l.queue.mu.Lock()
	kept := l.queue.keys[id]
	l.queue.mu.Unlock()
	_, err := l.queue.Cancel(id)
	must(t, err)
	_, err = l.queue.runOne()
	must(t, err)
	if l.waiting() != 0 || bytes.Contains(kept.certificate.Key, []byte("PRIVATE")) {
		t.Fatal("kept the key")
	}
}

// The agent ends between the submission and the start. The job then finds no
// key, and the host refuses before it changes anything.
func TestKeyAfterRestart(t *testing.T) {
	l := newKeyLab(t)
	id := l.check(l.submission(t), "accepted").Submission.JobID
	l.queue.mu.Lock()
	l.queue.keys = nil
	l.queue.mu.Unlock()
	must(t, l.queue.recover())
	l.host.execute = func(_ context.Context, _ Job, got Request, _ func() bool) Result {
		if got.Selection.Certificate != nil {
			t.Error("a key from nowhere")
		}
		return Result{Failed, "draft_expired"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Failed)
	detail := req("job")
	detail.Target, detail.Session = id, l.preview.Session
	if got := l.check(detail, "job").Job; got.ResultCode != "draft_expired" {
		t.Fatal(got.ResultCode)
	}
}

func TestKeyDraftEnds(t *testing.T) {
	l := newKeyLab(t)
	r := l.submission(t)
	l.at = l.at.Add(2 * time.Minute)
	l.check(r, "draft_expired")
	old := l.submission(t)
	l.check(l.review(), "deployment_preview")
	l.check(old, "draft_expired")
	assertCount(t, l.s.db, 0, "requests")
	if l.waiting() != 0 {
		t.Fatal("kept a key without a job")
	}
}

// The review shows why a name cannot be used. Sending it anyway is refused with
// the same reason.
func TestRefusedNames(t *testing.T) {
	l, h, r := actionLab(t)
	f := &namesFixture{actionFixture: h, refused: "certificate_waiting"}
	l.queue.host = f
	r.Action, r.Key = management.AddNames+"_preview", ""
	r.Body = []byte(`{"names":["www.one.test"],"mode":"serve"}`)
	p := l.check(r, "deployment_preview").Deployment
	if len(p.Names) != 1 || p.Names[0].Refused != "certificate_waiting" {
		t.Fatalf("%+v", p.Names)
	}
	r.Action, r.Key = management.AddNames, uuid.NewString()
	r.Body = fmt.Appendf(nil, `{"names":["www.one.test"],"mode":"serve","planDigest":"%s","expectedRevision":3,"typedDomain":"one.test"}`, testDigest)
	l.check(r, "certificate_waiting")
	assertCount(t, l.s.db, 0, "requests")
	f.refused = ""
	id := l.check(r, "accepted").Submission.JobID
	h.execute = func(_ context.Context, _ Job, got Request, start func() bool) Result {
		if len(got.Selection.Names) != 1 || got.Selection.Mode != "serve" || !start() {
			t.Error("lost the names")
		}
		return Result{Success, "complete"}
	}
	run(t, l.queue)
	state(t, l.queue, id, Success)

	k := newKeyLab(t)
	k.host.missing = []string{"www.one.test"}
	k.check(k.submission(t), "not_covered")
	assertCount(t, k.s.db, 0, "requests")
}

// However a review ends, its key does not stay readable in memory.
func TestKeyOfEveryEndedReview(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *keyLab, management.Request){
		"accepted": func(t *testing.T, l *keyLab, r management.Request) {
			id := l.check(r, "accepted").Submission.JobID
			if string(l.queue.keys[id].certificate.Key) != l.key {
				t.Error("the job lost its key")
			}
		},
		"replaced": func(t *testing.T, l *keyLab, _ management.Request) { l.check(l.review(), "deployment_preview") },
		"replaced by another action": func(t *testing.T, l *keyLab, r management.Request) {
			r.Action, r.Key, r.Body = "stage-promote_preview", "", nil
			l.reviewed(digest(r.Session), r.Target, "stage-promote", testDigest)
		},
		"cancelled": func(t *testing.T, l *keyLab, r management.Request) {
			id := l.reviews[digest(r.Session)].draft.id
			r.Action, r.Key, r.Body = "env-set_cancel", "", fmt.Appendf(nil, `{"draftId":"%s"}`, id)
			l.check(r, "verified")
		},
		"two minutes": func(t *testing.T, l *keyLab, r management.Request) {
			l.endDraft(digest(r.Session), l.reviews[digest(r.Session)].draft.id)
		},
		"found too old": func(t *testing.T, l *keyLab, _ management.Request) {
			l.at = l.at.Add(3 * time.Minute)
			l.reviewed([32]byte{1}, "", "other", testDigest)
		},
		"found too old by the next form": func(t *testing.T, l *keyLab, _ management.Request) {
			l.at = l.at.Add(3 * time.Minute)
			l.saveDraft([32]byte{1}, "", management.DeploymentPlan{Draft: uuid.NewString()}, reviewDraft{})
		},
		"session revoked": func(t *testing.T, l *keyLab, _ management.Request) {
			_, err := l.s.db.Exec("DELETE FROM sessions")
			must(t, err)
			l.sweepDrafts()
		},
		"logout": func(t *testing.T, l *keyLab, r management.Request) {
			r.Action, r.Key, r.Target, r.Body = "logout", "", "", nil
			l.check(r, "logout_ok")
		},
		"another state": func(t *testing.T, l *keyLab, r management.Request) {
			r.Body = bytes.Replace(r.Body, []byte(`"expectedRevision":3`), []byte(`"expectedRevision":4`), 1)
			l.check(r, "stale_plan")
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newKeyLab(t)
			r := l.submission(t)
			held := l.draft(t)
			key, leaf := held.Key, held.Certificate
			end(t, l, r)
			if bytes.Contains(key, []byte("PRIVATE")) || bytes.Contains(leaf, []byte("CERTIFICATE")) {
				t.Error("the key is still in memory")
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			if now := l.reviews[digest(r.Session)].draft; now != nil && now.certificate == held {
				t.Error("the review is still there")
			}
		})
	}
}

// The request and a refused review leave nothing either.
func TestKeyOfARequestIsCleared(t *testing.T) {
	l := newKeyLab(t)
	r := l.review()
	l.check(r, "deployment_preview")
	if bytes.Contains(r.Body, []byte("PRIVATE")) {
		t.Error("the body still holds the key")
	}
	l.host.failure = Refusal("key_mismatch")
	r = l.review()
	l.check(r, "key_mismatch")
	if bytes.Contains(r.Body, []byte("PRIVATE")) || bytes.Contains(l.host.seen.Key, []byte("PRIVATE")) {
		t.Error("a refused review keeps the key")
	}
	// A submission works on a copy, so the end of its review cannot take the key
	// away in the middle.
	l.host.failure = nil
	s := l.submission(t)
	held := l.draft(t)
	l.check(s, "accepted")
	if l.host.seen == held {
		t.Error("the host reads the draft itself")
	}
	if bytes.Contains(l.host.seen.Key, []byte("PRIVATE")) {
		t.Error("the copy of the submission stays")
	}
}
