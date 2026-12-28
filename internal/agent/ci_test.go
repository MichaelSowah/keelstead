// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type ciFixture struct {
	*actionFixture
	asked []string
	in    management.CIInput
	err   error
}

func (f *ciFixture) ManagementCIAccess(_ context.Context, id string) (management.CIAccess, error) {
	f.asked = append(f.asked, "page "+id)
	return management.CIAccess{Kind: "image"}, f.err
}
func (f *ciFixture) ManagementCIKeys(context.Context) (management.CIKeyList, error) {
	f.asked = append(f.asked, "keys")
	return management.CIKeyList{Items: []management.SiteCIKey{}}, f.err
}
func (f *ciFixture) ManagementCIChange(_ context.Context, id, action string, in management.CIInput) (management.CIAccess, error) {
	f.asked, f.in = append(f.asked, action+" "+id), in
	return management.CIAccess{Kind: "image"}, f.err
}

// The direct changes need the session and its token, and nothing else. They
// leave a line in the audit list, without the key, and never a job in the queue.
func TestCINow(t *testing.T) {
	l, h, r := actionLab(t)
	f := &ciFixture{actionFixture: h}
	l.queue.host = f
	bodies := map[string]string{
		management.CIAddKey:      `{"name":"github","publicKey":"ssh-ed25519 SECRETLOOKING"}`,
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
		if l.check(r, management.CIAccessRead).CIAccess.Kind != "image" || len(f.asked) != 1 || f.asked[0] != action+" "+r.Target {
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
	events, err := l.queue.store.auditEvents(t.Context(), 100)
	must(t, err)
	raw, _ := json.Marshal(events)
	for _, event := range ciEvents {
		if bytes.Count(raw, []byte(`"`+event+`"`)) != 1 {
			t.Error(event, string(raw))
		}
	}
	if bytes.Contains(raw, []byte("SECRETLOOKING")) || bytes.Contains(raw, []byte("203.0.113.5")) {
		t.Fatal(string(raw))
	}
	assertCount(t, l.s.db, 0, "requests")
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
	must(t, a.Event(t.Context(), "ci.install", r.Target))
	events, err := l.queue.store.auditEvents(t.Context(), 5)
	must(t, err)
	if len(events) == 0 || events[0].Event != "ci.install" || events[0].Actor != "server" || events[0].Target != r.Target {
		t.Fatalf("%+v", events)
	}
}
