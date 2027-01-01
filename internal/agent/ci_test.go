// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

type ciFixture struct {
	*actionFixture
	asked []string
	in    management.CIInput
	err   error
	// saved runs after a change is saved, and page fails the read after it.
	saved func()
	page  error
}

func (f *ciFixture) ManagementCIAccess(ctx context.Context, id string) (management.CIAccess, error) {
	f.asked = append(f.asked, "page "+id)
	return management.CIAccess{Kind: "image"}, errors.Join(f.err, f.page, ctx.Err())
}
func (f *ciFixture) ManagementCIKeys(context.Context) (management.CIKeyList, error) {
	f.asked = append(f.asked, "keys")
	return management.CIKeyList{Items: []management.SiteCIKey{}}, f.err
}
func (f *ciFixture) ManagementCIChange(_ context.Context, id, action string, in management.CIInput) error {
	f.asked, f.in = append(f.asked, action+" "+id), in
	if f.saved != nil {
		f.saved()
	}
	return f.err
}

// The direct changes need the session and its token, and nothing else. They
// leave a line in the audit list, without the key, and never a job in the queue.
func TestCINow(t *testing.T) {
	l, h, r := actionLab(t)
	f := &ciFixture{actionFixture: h}
	l.queue.host = f
	bodies := map[string]string{
		management.CIAddKey:      `{"name":"github","publicKey":"` + ciTestLine + `"}`,
		management.CIDiscardKey:  `{"keyId":"` + testDigest + `"}`,
		management.CIStopKey:     `{"keyId":"` + testDigest + `"}`,
		management.CISetAddress:  `{"host":"203.0.113.5","port":2222}`,
		management.CICommandsOff: `{}`,
	}
	r.Key = ""
	for action, body := range bodies {
		r.Action, r.Body = action, []byte(body)
		for name, change := range map[string]func(*management.Request){
			"csrf": func(r *management.Request) { r.Proof = "other" }, "session": func(r *management.Request) { r.Session = "other" }, "origin": func(r *management.Request) { r.Origin = "" },
		} {
			bad := r
			change(&bad)
			l.check(bad, name)
		}
		for _, change := range []func(*management.Request){
			func(r *management.Request) { r.Body = []byte(`{"x":1}`) }, func(r *management.Request) { r.Target = "x" }, func(r *management.Request) { r.Target = "" },
			func(r *management.Request) { r.Password = []byte("x") }, func(r *management.Request) { r.Key = r.Target }, func(r *management.Request) { r.View = "x" },
		} {
			bad := r
			change(&bad)
			l.check(bad, "invalid")
		}
		if len(f.asked) != 0 {
			t.Fatal(f.asked)
		}
		if l.check(r, management.CIAccessRead).CIAccess.Kind != "image" || !slices.Equal(f.asked, []string{action + " " + r.Target, "page " + r.Target}) {
			t.Fatal(f.asked)
		}
		f.asked = nil
	}
	r.Action, r.Body = management.CISetAddress, []byte(bodies[management.CISetAddress])
	for _, code := range management.CIRefusals {
		f.err = Refusal(code)
		l.check(r, code)
	}
	f.err = site.InField(management.FieldCIServer, Refusal("invalid"))
	if res := l.check(r, "invalid"); res.Field != "host" {
		t.Fatal(res.Field)
	}
	f.err = site.ErrMissing
	l.check(r, "not_found")
	f.err = errors.New("private text")
	l.check(r, "unavailable")
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 100)
	must(t, err)
	raw, _ := json.Marshal(events)
	for _, event := range ciEvents {
		if bytes.Count(raw, []byte(`"`+event+`"`)) != 1 {
			t.Error(event, string(raw))
		}
	}
	// Every change of a key says which one, as the page shows it.
	named := map[string]string{"ci.key_add": sshkeys.Display(ciTestFingerprint(t)), "ci.key_discard": sshkeys.Display(testDigest), "ci.key_stop": sshkeys.Display(testDigest)}
	for _, e := range events {
		if e.Fingerprint != named[e.Event] || strings.HasPrefix(e.Event, "ci.") && e.Job != "" {
			t.Errorf("%+v", e)
		}
	}
	if bytes.Contains(raw, []byte(ciTestLine[12:])) || bytes.Contains(raw, []byte("203.0.113.5")) {
		t.Fatal(string(raw))
	}
	assertCount(t, l.s.db, 0, "requests")
}

const ciTestLine = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f"

func ciTestFingerprint(t *testing.T) string {
	t.Helper()
	k, err := sshkeys.Parse([]byte(ciTestLine))
	must(t, err)
	return k.Fingerprint
}

// Without a log nobody gets a new key. Whatever takes a right away works.
func TestCINowWithoutALog(t *testing.T) {
	l, h, r := actionLab(t)
	f := &ciFixture{actionFixture: h}
	l.queue.host = f
	_, err := l.s.db.Exec("CREATE TRIGGER full BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'disk full'); END")
	must(t, err)
	r.Key = ""
	for action, body := range map[string]string{management.CIStopKey: `{"keyId":"` + testDigest + `"}`, management.CIDiscardKey: `{"keyId":"` + testDigest + `"}`, management.CICommandsOff: `{}`} {
		r.Action, r.Body = action, []byte(body)
		l.check(r, management.CIAccessRead)
	}
	f.asked = nil
	r.Action, r.Body = management.CIAddKey, []byte(`{"name":"github","publicKey":"`+ciTestLine+`"}`)
	l.check(r, "unavailable")
	if len(f.asked) != 2 || f.asked[1] != management.CIDiscardKey+" "+r.Target || f.in.ID != ciTestFingerprint(t) {
		t.Fatal(f.asked, f.in)
	}
}

// A change that is saved is in the log and gets its answer, also if the browser
// gave up in that moment or the page cannot be read after it.
func TestCINowInTheLastMoment(t *testing.T) {
	l, h, r := actionLab(t)
	f := &ciFixture{actionFixture: h}
	l.queue.host = f
	r.Key = ""
	entries := func(event string) (n int) {
		t.Helper()
		must(t, l.s.db.QueryRow("SELECT count(*) FROM audit WHERE event=?", event).Scan(&n))
		return
	}
	for action, body := range map[string]string{management.CIAddKey: `{"name":"github","publicKey":"` + ciTestLine + `"}`, management.CIStopKey: `{"keyId":"` + testDigest + `"}`} {
		r.Action, r.Body = action, []byte(body)
		ctx, cancel := context.WithCancel(t.Context())
		f.asked, f.saved, f.page = nil, cancel, nil
		if res := l.handle(ctx, r); res.Code != management.CIAccessRead || entries(ciEvents[action]) != 1 || len(f.asked) != 2 {
			t.Error(action, res.Code, entries(ciEvents[action]), f.asked)
		}
		f.asked, f.saved, f.page = nil, nil, errors.New("private text")
		if l.check(r, "unavailable"); entries(ciEvents[action]) != 2 || len(f.asked) != 2 {
			t.Error(action, entries(ciEvents[action]), f.asked)
		}
	}
}

// A key that gets its right back goes through the queue. Its entry names it, too.
func TestAllowCIEntry(t *testing.T) {
	l, _, r := actionLab(t)
	preview := r
	preview.Action, preview.Key, preview.Body = management.AllowCI+"_preview", "", []byte(`{"keyId":"`+testDigest+`"}`)
	l.check(preview, "deployment_preview")
	r.Action = management.AllowCI
	r.Body = []byte(`{"keyId":"` + testDigest + `","typedDomain":"one.test","expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	l.confirm(r, r.Target, management.AllowCI, testDigest)
	id := l.check(r, "accepted").Submission.JobID
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 100)
	must(t, err)
	found := false
	for _, e := range events {
		if e.Event == "ci-allow.accepted" {
			found = e.Fingerprint == sshkeys.Display(testDigest) && e.Job == id
		} else if e.Fingerprint != "" {
			t.Errorf("%+v", e)
		}
	}
	if !found {
		t.Fatalf("%+v", events)
	}
	var out strings.Builder
	must(t, (&Admin{l.s.db}).Export(t.Context(), &out))
	if strings.Count(out.String(), `"requestId":"`+id+`","jobId":"`+id+`"`) != 1 || strings.Count(out.String(), `"fingerprint":"`+sshkeys.Display(testDigest)+`"`) != 1 || strings.Contains(out.String(), testDigest) {
		t.Fatal(out.String())
	}
}

func TestCIReads(t *testing.T) {
	l, h, r := actionLab(t)
	f := &ciFixture{actionFixture: h}
	l.queue.host = f
	page := management.Request{Host: r.Host, Session: r.Session, Target: r.Target, Action: management.CIAccessRead}
	keys := management.Request{Host: r.Host, Session: r.Session, Action: management.CIKeysRead}
	if l.check(page, management.CIAccessRead).CIAccess == nil || l.check(keys, management.CIKeysRead).CIKeys == nil {
		t.Fatal("no answer")
	}
	bad := page
	bad.Target = ""
	l.check(bad, "invalid")
	bad = page
	bad.Session = "other"
	l.check(bad, "session")
	bad = keys
	bad.Target = r.Target
	l.check(bad, "invalid")
	if len(f.asked) != 2 {
		t.Fatal(f.asked)
	}
	f.err = site.ErrMissing
	l.check(page, "not_found")
}

// Root's commands in the terminal are in the same list.
func TestTerminalEvent(t *testing.T) {
	l, _, r := actionLab(t)
	a := &Admin{l.s.db}
	must(t, a.Event(t.Context(), "ci.install", r.Target, testDigest))
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 5)
	must(t, err)
	if len(events) == 0 || events[0].Event != "ci.install" || events[0].Actor != "server" || events[0].Target != r.Target || events[0].Fingerprint != sshkeys.Display(testDigest) {
		t.Fatalf("%+v", events)
	}
}
