// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type sftpFixture struct {
	*actionFixture
	asked []string
	err   error
}

func (f *sftpFixture) ManagementSFTP(_ context.Context, id string) (management.SFTPAccess, error) {
	f.asked = append(f.asked, "page "+id)
	return management.SFTPAccess{Port: 2222}, nil
}
func (f *sftpFixture) ManagementSFTPChange(_ context.Context, id, action string, in management.SFTPInput) error {
	f.asked = append(f.asked, action+" "+id+" "+in.Username)
	return f.err
}

func TestSFTPNow(t *testing.T) {
	l, h, r := actionLab(t)
	f := &sftpFixture{actionFixture: h}
	l.queue.host = f
	r.Key = ""
	for action, body := range map[string]string{
		management.EditSFTP: `{"username":"media","label":"a","home":"/uploads"}`, management.StopSFTP: `{"username":"media"}`, management.RemoveSFTP: `{"username":"media"}`,
	} {
		r.Action, r.Body = action, []byte(body)
		for name, change := range map[string]func(*management.Request){
			"csrf": func(r *management.Request) { r.Proof = "other" }, "session": func(r *management.Request) { r.Session = "other" }, "origin": func(r *management.Request) { r.Origin = "" },
		} {
			bad := r
			change(&bad)
			l.check(bad, name)
		}
		for _, change := range []func(*management.Request){
			func(r *management.Request) { r.Body = []byte(`{"x":1}`) }, func(r *management.Request) { r.Target = "x" }, func(r *management.Request) { r.Password = []byte("x") }, func(r *management.Request) { r.Key = r.Target },
		} {
			bad := r
			change(&bad)
			l.check(bad, "invalid")
		}
		if len(f.asked) != 0 {
			t.Fatal(f.asked)
		}
		if l.check(r, management.SFTPRead).SFTP.Port != 2222 || !slices.Equal(f.asked, []string{action + " " + r.Target + " media", "page " + r.Target}) {
			t.Fatal(f.asked)
		}
		f.asked = nil
	}
	for _, code := range management.SFTPRefusals {
		f.err = site.InField("username", Refusal(code))
		if res := l.check(r, code); res.Field != "username" {
			t.Fatalf("%+v", res)
		}
	}
	f.err = errors.New("private text")
	l.check(r, "unavailable")
	events, err := l.queue.store.auditEvents(t.Context(), everything, auditFilter{}, 100)
	must(t, err)
	named := 0
	for _, e := range events {
		if strings.HasPrefix(e.Event, "sftp.") {
			named++
			if e.Account != "media" || e.Job != "" || e.Fingerprint != "" || e.Target != r.Target {
				t.Errorf("%+v", e)
			}
		}
	}
	if named != 3 {
		t.Fatalf("%+v", events)
	}
	assertCount(t, l.s.db, 0, "requests")

	f.asked = nil
	read := r
	read.Action, read.Body, read.Proof, read.Origin = management.SFTPRead, nil, "", ""
	if l.check(read, management.SFTPRead).SFTP.Port != 2222 {
		t.Fatal("no page")
	}
	read.Session = "other"
	l.check(read, "session")
}

func TestSFTPEntry(t *testing.T) {
	l, _, r := actionLab(t)
	account := `"sftp":{"username":"media","label":"a","home":"/uploads","publicKey":"ssh-ed25519 AAAA"}`
	preview := r
	preview.Action, preview.Key, preview.Body = management.AddSFTP+"_preview", "", []byte(`{`+account+`}`)
	l.check(preview, "deployment_preview")
	r.Action = management.AddSFTP
	r.Body = []byte(`{` + account + `,"typedDomain":"one.test","expectedRevision":3,"planDigest":"` + testDigest + `"}`)
	l.check(r, "reauth_required")
	l.confirm(r, r.Target, management.AddSFTP, testDigest)
	id := l.check(r, "accepted").Submission.JobID
	var out strings.Builder
	must(t, (&Admin{l.s.db}).Export(t.Context(), &out))
	if strings.Count(out.String(), `"requestId":"`+id+`","jobId":"`+id+`"`) != 1 || strings.Count(out.String(), `"account":"media"`) != 1 || strings.Contains(out.String(), "AAAA") {
		t.Fatal(out.String())
	}
}
