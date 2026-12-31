// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
)

const loginPass = "a-pass-of-this-test"

func (f *actionFixture) ManagementWordPressLogin(_ context.Context, _, user, browser string) (string, error) {
	f.preview = user + browser
	return loginPass, f.failure
}

func TestWordPressLogin(t *testing.T) {
	l, h, r := previewLab(t)
	r = previewOpen(r, token())
	r.Action = management.WordPressLogin
	for code, change := range map[string]func(*management.Request){
		"csrf":    func(q *management.Request) { q.Proof = "" },
		"session": func(q *management.Request) { q.Session = "" },
		"origin":  func(q *management.Request) { q.Origin = "https://" + previewSite + ":9443" },
		"invalid": func(q *management.Request) { q.Target = "one" },
	} {
		wrong := r
		change(&wrong)
		if res := l.check(wrong, code); res.Pass != "" {
			t.Fatal(code, res)
		}
	}
	bad := r
	bad.User = "a\nb"
	l.check(bad, "invalid")
	for _, challenge := range []string{r.Challenge[1:], r.Challenge + "A", r.Challenge[:42] + "+", base64.RawURLEncoding.EncodeToString([]byte("short"))} {
		wrong := r
		wrong.Challenge = challenge
		l.check(wrong, "invalid")
	}
	if res := l.check(r, management.WordPressLogin); res.Pass != loginPass || h.preview != r.Challenge {
		t.Fatal(res, h.preview)
	}
	private := r
	private.Challenge, private.User = "", "kofi"
	if res := l.check(private, management.WordPressLogin); res.Pass != loginPass || h.preview != "kofi" {
		t.Fatal(res, h.preview)
	}
	h.failure = Refusal("site_stopped")
	if res := l.check(r, "site_stopped"); res.Pass != "" {
		t.Fatal(res)
	}

	// Each one is in the history, and the pass is nowhere.
	var n int
	must(t, l.s.db.QueryRow("SELECT COUNT(*) FROM audit WHERE event='wordpress.login' AND outcome='success' AND target=?", r.Target).Scan(&n))
	if n != 2 {
		t.Fatal(n)
	}
	var path string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	raw, err := os.ReadFile(path)
	must(t, err)
	if bytes.Contains(raw, []byte(loginPass)) || bytes.Contains(raw, []byte(r.Challenge)) {
		t.Fatal("stored the pass")
	}
}
