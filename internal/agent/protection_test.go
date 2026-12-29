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
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type protectionFake struct {
	*actionFixture
	err error
}

func (h protectionFake) ManagementProtection(_ context.Context, id string) (management.ProtectionState, error) {
	return management.ProtectionState{State: id, Saved: management.Traffic{Names: []string{"ann"}}}, h.err
}

func (h protectionFake) ManagementCloudflare(context.Context) (management.CloudflareState, error) {
	return management.CloudflareState{Changed: true}, h.err
}

// The password of a visitor ends with the review. Only its hash goes on, sealed.
func TestProtectionSave(t *testing.T) {
	const password = "a very private word"
	l, f, r := actionLab(t)
	f.loosens = []string{"Added visitor ann"}
	id := f.binding.Environment
	change := fmt.Sprintf(`"protection":{"state":"%s","traffic":{"basic":true,"names":["ann"],"paths":[],"cloudflare":false,"filter":false,"exceptions":[]}}`, testDigest)
	r.Action, r.Target, r.Key, r.Revision = management.SaveProtection+"_preview", id, "", nil
	r.Body = []byte(`{` + change + `,"passwords":[{"name":"ann","password":"` + password + `"}]}`)
	res := l.check(r, "deployment_preview")
	p := res.Deployment
	if p.Draft == "" || !slices.Equal(p.Requires, []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	submit := r
	submit.Action, submit.Key = management.SaveProtection, uuid.NewString()
	submit.Body = []byte(fmt.Sprintf(`{%s,"draftId":"%s","expectedRevision":%d,"planDigest":"%s"}`, change, p.Draft, p.Revision, p.Plan))
	l.check(submit, "reauth_required")
	v := submit
	v.Action, v.Target, v.Body, v.Password, v.Key = "reauth", "", nil, []byte(testPassword), submit.Key
	v.Verification = &management.Verification{Environment: id, Operation: management.SaveProtection, Plan: testDigest}
	l.check(v, "verified")
	first := l.check(submit, "accepted")
	l.check(submit, "replayed")
	j, err := l.s.lookup(first.Submission.JobID)
	must(t, err)
	input, err := l.s.load(&j)
	must(t, err)
	logins := input.Selection.Logins
	if len(logins) != 1 || logins[0].Name != "ann" || bcrypt.CompareHashAndPassword(logins[0].Hash, []byte(password)) != nil || !management.ValidLogins(logins) {
		t.Fatalf("%+v", logins)
	}
	if cost, err := bcrypt.Cost(logins[0].Hash); err != nil || cost != 10 {
		t.Fatal(cost, err)
	}
	// Nothing outside the sealed payload knows the password or the hash.
	var audit bytes.Buffer
	must(t, l.s.denied.flush(l.s.db))
	must(t, l.admin.Export(t.Context(), &audit))
	shown, err := json.Marshal([]any{res, first, j})
	must(t, err)
	found := map[string][]byte{"audit": audit.Bytes(), "answers": shown}
	var queue string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&queue))
	files, err := filepath.Glob(queue + "*")
	must(t, err)
	for _, name := range files {
		data, err := os.ReadFile(name)
		must(t, err)
		found[filepath.Base(name)] = data
	}
	if len(files) == 0 {
		t.Fatal("nothing to search in")
	}
	for name, data := range found {
		for _, secret := range [][]byte{[]byte(password), logins[0].Hash, []byte(`"logins"`)} {
			if bytes.Contains(data, secret) {
				t.Errorf("%s holds %q", name, secret)
			}
		}
	}
	mark := func(hash string) []byte {
		in := *input.Selection
		in.Logins = []management.VisitorLogin{{Name: "ann", Hash: []byte(hash)}}
		r := input
		r.Selection = &in
		data, err := json.Marshal(r)
		must(t, err)
		return l.s.requestFingerprint(j.Actor, j.Environment, r, data)
	}
	if !bytes.Equal(mark("one"), mark("two")) {
		t.Fatal("the fingerprint tells passwords apart")
	}
	// A review holds for one page and one change.
	other := submit
	other.Key = uuid.NewString()
	l.check(other, "draft_expired")
	r.Body = []byte(`{` + change + `,"logins":[]}`)
	l.check(r, "invalid")
}

func (f *protectionFake) ManagementCache(_ context.Context, id string) (management.CacheState, error) {
	return management.CacheState{State: id}, f.err
}

func TestProtectionReads(t *testing.T) {
	l, f, r := actionLab(t)
	host := &protectionFake{actionFixture: f}
	l.queue.host = host
	r.Key, r.Revision, r.Body = "", nil, nil
	r.Action, r.Target = management.ProtectionRead, f.binding.Environment
	if res := l.check(r, management.ProtectionRead); res.Protection == nil || res.Protection.State != r.Target {
		t.Fatalf("%+v", res)
	}
	host.err = site.ErrMissing
	l.check(r, "not_found")
	host.err = nil
	r.Target = "x"
	l.check(r, "invalid")
	r.Action, r.Target = management.CacheRead, f.binding.Environment
	if res := l.check(r, management.CacheRead); res.Cache == nil || res.Cache.State != r.Target {
		t.Fatalf("%+v", res)
	}
	r.Action, r.Target = management.CloudflareRead, ""
	if res := l.check(r, management.CloudflareRead); res.Cloudflare == nil || !res.Cloudflare.Changed {
		t.Fatalf("%+v", res)
	}
	host.err = errors.New("broken")
	l.check(r, "unavailable")
	r.Session = "x"
	l.check(r, "session")
}
