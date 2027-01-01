// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

var madePassword = regexp.MustCompile(`^[A-Za-z0-9]{32}$`)

// confirmUser reviews one change of a database user and submits it.
func (l *authLab) confirmUser(r management.Request, op, fields string, password bool) (management.Request, management.Response) {
	l.t.Helper()
	r.Action, r.Key, r.Body = op+"_preview", "", []byte("{"+fields+"}")
	l.check(r, "deployment_preview")
	r.Action, r.Key = op, uuid.NewString()
	r.Body = []byte(fmt.Sprintf(`{%s,"expectedRevision":3,"planDigest":"%s"}`, fields, testDigest))
	if password {
		v := r
		v.Action, v.Target, v.Body = "reauth", "", nil
		v.Verification = &management.Verification{Environment: r.Target, Operation: op, Plan: testDigest}
		v.Password = []byte(testPassword)
		l.check(v, "verified")
	}
	return r, l.check(r, "accepted")
}

// The answer that accepts a request is the only one that ever has the
// password. The host reads the same one from the sealed request.
func TestDatabasePasswordShownOnce(t *testing.T) {
	seen := map[string]bool{}
	for op, fields := range map[string]string{
		"database-user-add":      `"database":"shop","name":"anna","permission":"read"`,
		"database-user-password": `"database":"shop","name":"shop_owner"`,
	} {
		t.Run(op, func(t *testing.T) {
			l, _, r := actionLab(t)
			r, first := l.confirmUser(r, op, fields, true)
			made := first.Submission.Password
			if !madePassword.MatchString(made) || seen[made] {
				t.Fatal("no fresh password in the answer")
			}
			seen[made] = true
			again := l.check(r, "replayed").Submission
			if again.JobID != first.Submission.JobID || again.Password != "" {
				t.Fatal("a repeated request showed the password")
			}
			j, e := l.s.lookup(first.Submission.JobID)
			must(t, e)
			input, e := l.s.load(&j)
			must(t, e)
			if input.Selection.Password != made {
				t.Fatal("the host would set another password")
			}
			status, e := l.queue.managementJob(t.Context(), &readHost{binding: j.Binding}, everything, j.ID)
			must(t, e)
			shown, _ := json.Marshal([]any{j, status})
			if bytes.Contains(shown, []byte(made)) {
				t.Fatal("the job shows the password")
			}
			var queue string
			must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&queue))
			files, _ := filepath.Glob(queue + "*")
			if len(files) == 0 {
				t.Fatal("no queue file to look at")
			}
			for _, f := range files {
				if data, e := os.ReadFile(f); e == nil && bytes.Contains(data, []byte(made)) {
					t.Fatal("readable on disk: ", filepath.Base(f))
				}
			}
			must(t, l.s.finish(j.ID, Result{Success, "complete"}))
			var kept bool
			must(t, l.s.db.QueryRow("SELECT payload IS NOT NULL FROM requests WHERE id=?", j.ID).Scan(&kept))
			if kept {
				t.Fatal("kept the sealed password after the job")
			}
		})
	}
}

func TestRemoveDatabaseUserRequest(t *testing.T) {
	l, _, r := actionLab(t)
	if _, got := l.confirmUser(r, "database-user-remove", `"database":"shop","name":"anna"`, false); got.Submission.Password != "" {
		t.Fatal("a removal has no password")
	}
}

// A browser never chooses the password, and the queue refuses a request that
// has none or one where it does not belong.
func TestDatabasePasswordInput(t *testing.T) {
	l, _, r := actionLab(t)
	r.Action, r.Key = "database-user-add_preview", ""
	r.Body = []byte(`{"database":"shop","name":"anna","permission":"read","password":"chosen-by-somebody-else"}`)
	l.check(r, "invalid")

	actor := uuid.NewString()
	request := func(op string, s management.Selection) Request {
		return Request{ID: uuid.NewString(), Operation: op, Domain: "one.test", ExpectedRevision: 3, Selection: &s, PlanDigest: testDigest}
	}
	good := "abcdefghijklmnopqrstuvwxyzABCDEF"
	for _, tc := range []struct {
		op   string
		s    management.Selection
		want bool
	}{
		{"database-user-add", management.Selection{Database: "shop", Name: "anna", Permission: "read", Password: good}, true},
		{"database-user-add", management.Selection{Database: "shop", Name: "anna", Permission: "read"}, false},
		{"database-user-add", management.Selection{Database: "shop", Name: "anna", Permission: "read", Password: "short"}, false},
		{"database-user-add", management.Selection{Database: "shop", Name: "anna", Permission: "second", Password: good}, false},
		{"database-user-password", management.Selection{Database: "shop", Name: "shop_owner", Password: good}, true},
		{"database-user-password", management.Selection{Database: "shop", Name: "shop_owner"}, false},
		{"database-user-remove", management.Selection{Database: "shop", Name: "anna"}, true},
		{"database-user-remove", management.Selection{Database: "shop", Name: "anna", Password: good}, false},
	} {
		if got := validSealed(request(tc.op, tc.s), actor); got != tc.want {
			t.Errorf("%s %+v: %t", tc.op, tc.s, got)
		}
	}
}
