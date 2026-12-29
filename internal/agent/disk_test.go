// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

type diskAsked struct {
	*credentialsHost
	asked   []string
	refused error
	data    []byte
}

func (h *diskAsked) ManagementDisk(_ context.Context, site, verb string, in management.DiskInput) (out management.DiskAnswer, err error) {
	h.asked = append(h.asked, site+" "+verb)
	if h.refused != nil {
		return out, h.refused
	}
	if verb == management.DiskRead {
		out.Data = h.data
		return
	}
	if !management.DiskReads(verb) {
		out.Event = "disk." + verb
	}
	out.Value = in
	return
}

func (h *diskAsked) ManagementDiskPiece(_ context.Context, site, task string, n int64, data []byte) (out management.DiskAnswer, err error) {
	h.asked = append(h.asked, site+" piece")
	out.Value = management.DiskTask{ID: task, Next: n + 1, Done: int64(len(data))}
	return out, h.refused
}

func TestDiskNow(t *testing.T) {
	x := newCredentialLab(t)
	h := &diskAsked{credentialsHost: x.host}
	x.queue.host = h
	id := x.host.binding.Environment
	ask := func(verb, body string) management.Request {
		r := x.r
		r.Action, r.View, r.Target, r.Key, r.Revision, r.Body = management.Disk, verb, id, "", nil, []byte(body)
		return r
	}
	if res := x.check(ask("trash", `{"ids":["a"]}`), management.Disk); !json.Valid(res.Disk) || res.DiskData != nil {
		t.Fatalf("%+v", res)
	}
	assertCount(t, x.s.db, 1, "audit WHERE event='disk.trash' AND outcome='accepted' AND target=?", id)
	x.check(ask("list", `{"id":"a"}`), management.Disk)
	assertCount(t, x.s.db, 1, "audit WHERE event LIKE 'disk.%'")
	// The end of a file is not the same as no answer.
	if res := x.check(ask("read", `{"id":"a","version":"1","at":9}`), management.Disk); res.DiskData == nil || len(*res.DiskData) != 0 {
		t.Fatalf("%+v", res)
	}
	h.data = bytes.Repeat([]byte{0xff}, management.DiskReadSize)
	res := x.check(ask("read", `{"id":"a","version":"1","at":0}`), management.Disk)
	if raw, err := json.Marshal(res); err != nil || len(raw) > 1<<20 {
		t.Fatal(len(raw), err)
	}
	n := int64(3)
	sent := ask("piece", "abc")
	sent.Cursor, sent.Revision = testUpload, &n
	x.check(sent, management.Disk)

	h.asked = nil
	for want, change := range map[string]func(*management.Request){
		"session": func(r *management.Request) { r.Session = "gone" },
		"csrf":    func(r *management.Request) { r.Proof = "wrong" },
		"origin":  func(r *management.Request) { r.Origin = "https://other.test" },
	} {
		for _, r := range []management.Request{ask("places", `{}`), sent} { // Reading needs all of it too.
			change(&r)
			x.check(r, want)
		}
	}
	for _, change := range []func(*management.Request){
		func(r *management.Request) { r.Target = "x" },
		func(r *management.Request) { r.Body = nil },
		func(r *management.Request) { r.Body = []byte(`{"ids":[],"x":1}`) },
		func(r *management.Request) { r.View = "other" },
		func(r *management.Request) { r.Revision = &n },
		func(r *management.Request) { r.Key = testUpload },
	} {
		r := ask("trash", `{"ids":["a"]}`)
		change(&r)
		x.check(r, "invalid")
	}
	if len(h.asked) != 0 {
		t.Fatal("reached the host", h.asked)
	}
	h.refused = &management.CheckRefusal{Code: "files_busy", Reason: "staging"}
	if res := x.check(ask("empty", `{}`), "files_busy"); res.Refusal == nil || res.Refusal.Reason != "staging" {
		t.Fatalf("%+v", res)
	}
	assertCount(t, x.s.db, 0, "audit WHERE event='disk.empty' AND outcome='accepted'")
}
