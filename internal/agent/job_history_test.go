// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

func (f *readHost) ManagementActive(_ context.Context, targets []management.Target) ([]bool, error) {
	f.batches++
	out := make([]bool, len(targets))
	for i, t := range targets {
		out[i] = t.Server == f.binding.Server && t.Inventory == f.binding.Inventory && t.Environment == f.binding.Environment && t.Domain == "one.test"
	}
	return out, f.failure
}

func historyLab(t *testing.T) (*authLab, *readHost, management.Request) {
	l, h, r := readLab(t)
	r.Action, r.View = "jobs", "all"
	return l, h, r
}

// seed inserts n finished terminal rows directly, oldest first.
func seed(t *testing.T, l *authLab, n int, state string) []string {
	t.Helper()
	tx, err := l.s.db.Begin()
	must(t, err)
	ids := make([]string, n)
	op := "backup"
	if state == "running" {
		op = "deploy" // one running backup at most
	}
	for i := range ids {
		ids[i] = uuid.NewString()
		_, err = tx.Exec(`INSERT INTO requests(id,operation,actor,domain,version,revision,binding,priority,state,step,submitted,result,fingerprint,payload)
 VALUES(?,?,'local-root','one.test','v0','3','{"Server":"test"}',0,?,'secret text','2026-12-19T10:00:00.123Z','secret text',x'00',x'00')`, ids[i], op, state)
		must(t, err)
	}
	must(t, tx.Commit())
	return ids
}

func page(t *testing.T, l *authLab, r management.Request) *management.JobPage {
	t.Helper()
	return l.check(r, "jobs").Jobs
}

func TestJobHistoryPagingAndArrivals(t *testing.T) {
	l, h, r := historyLab(t)
	empty := page(t, l, r)
	if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 || empty.NextCursor != "" {
		t.Fatalf("empty %+v", empty)
	}
	ids := seed(t, l, 30, Success)
	first := page(t, l, r)
	if first.Total != 30 || len(first.Items) != 25 || len(first.NextCursor) != 80 || first.Items[0].ID != ids[29] || first.Items[24].ID != ids[5] {
		t.Fatalf("first page %d %q", len(first.Items), first.NextCursor)
	}
	it := first.Items[0]
	if it.Source != "terminal" || it.Operation != "backup" || it.Scope != "site" || it.SiteActive || it.Domain != "" || it.SubmittedAt != "2026-12-19T10:00:00Z" || it.StartedAt != "" || it.ResultCode != "completed" {
		t.Fatalf("summary %+v", it)
	}
	// A new arrival goes to a fresh first page and never shifts older pages.
	seed(t, l, 1, "queued")
	r.Cursor = first.NextCursor
	second := page(t, l, r)
	if second.Total != 31 || len(second.Items) != 5 || second.NextCursor != "" || second.Items[0].ID != ids[4] || second.Items[4].ID != ids[0] {
		t.Fatalf("second page %+v", second)
	}
	if h.batches != 0 {
		t.Fatal("inventory read for unbound rows")
	}
}

func TestJobHistoryViewsAndInventory(t *testing.T) {
	l, h, r := historyLab(t)
	states := []string{"queued", "waiting", "running", Success, Failed, Cancelled, Review, Switched, "incompatible", "secret text"}
	ids := map[string]string{}
	for _, s := range states {
		ids[s] = seed(t, l, 1, s)[0]
	}
	acked := seed(t, l, 1, Review)[0]
	_, err := l.s.db.Exec("INSERT INTO acknowledgements VALUES(?,'2026-12-19T10:00:00Z')", acked)
	must(t, err)
	binding, _ := json.Marshal(h.binding)
	_, err = l.s.db.Exec("UPDATE requests SET binding=?, actor=? WHERE id=?", string(binding), uuid.NewString(), ids[Success])
	must(t, err)
	want := map[string][]string{
		"active":   {ids["queued"], ids["waiting"], ids["running"]},
		"review":   {ids[Review], ids[Switched], ids["incompatible"]},
		"finished": {acked, ids[Success], ids[Failed], ids[Cancelled]},
	}
	for view, list := range want {
		r.View = view
		p := page(t, l, r)
		got := map[string]bool{}
		for _, it := range p.Items {
			got[it.ID] = true
		}
		if p.Total != len(list) || len(p.Items) != len(list) || p.NextCursor != "" {
			t.Fatalf("%s: %d items", view, len(p.Items))
		}
		for _, id := range list {
			if !got[id] {
				t.Fatalf("%s missing %s", view, id)
			}
		}
	}
	r.View = "all"
	p := page(t, l, r)
	if p.Total != len(states)+1 || len(p.Items) != len(states)+1 || h.batches == 0 {
		t.Fatalf("all %d", len(p.Items))
	}
	raw, _ := json.Marshal(p)
	for _, secret := range []string{"secret", "local-root", h.binding.Server, h.binding.Inventory} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("leaked %q", secret)
		}
	}
	for _, it := range p.Items {
		switch it.ID {
		case ids[Success]:
			if !it.SiteActive || it.Domain != "one.test" || it.EnvironmentID != h.binding.Environment || it.Source != "dashboard" {
				t.Fatalf("active row %+v", it)
			}
		case acked:
			if !it.Acknowledged {
				t.Fatal("acknowledgement")
			}
		case ids["secret text"]:
			if it.State != "unknown" || it.ResultCode != "unknown" {
				t.Fatalf("unknown state %+v", it)
			}
		}
	}
	h.failure = errors.New("private failure")
	l.check(r, "unavailable")
}

func TestJobHistorySparseView(t *testing.T) {
	l, _, r := historyLab(t)
	held := seed(t, l, 1, Review)[0]
	seed(t, l, 1010, Success)
	r.View = "review"
	p := page(t, l, r)
	if p.Total != 1 || len(p.Items) != 1 || p.Items[0].ID != held || p.NextCursor != "" {
		t.Fatalf("sparse view %+v", p)
	}
}

func TestJobHistoryPageSizes(t *testing.T) {
	l, _, r := historyLab(t)
	ids := seed(t, l, 100, Success)
	for view, size := range map[string]int{"all/25": 25, "all/50": 50, "all/100": 100} {
		r.View, r.Cursor = view, ""
		for end := len(ids); end > 0; end -= size {
			p := page(t, l, r)
			if p.Total != len(ids) || len(p.Items) != size || (p.NextCursor != "") != (end > size) {
				t.Fatalf("%s: total %d, page length %d, cursor %q", view, p.Total, len(p.Items), p.NextCursor)
			}
			for i, item := range p.Items {
				if item.ID != ids[end-i-1] {
					t.Fatal("skipped or repeated job")
				}
			}
			r.Cursor = p.NextCursor
		}
	}
	r.View = "all"
	r.Cursor = page(t, l, r).NextCursor
	r.View = "all/50"
	l.check(r, "invalid")
	r.Cursor = ""
	for _, bad := range []string{"all/0", "active/10", "review/50/25", "finished/500", "other/25"} {
		r.View = bad
		l.check(r, "invalid")
	}
}

func TestJobHistoryCursorBinding(t *testing.T) {
	l, _, r := historyLab(t)
	ids := seed(t, l, 26, Success)
	cursor := page(t, l, r).NextCursor
	if !strings.HasPrefix(cursor, ids[1]+".") {
		t.Fatalf("cursor %q", cursor)
	}
	other := r
	other.Cursor = cursor
	other.View = "finished"
	l.check(other, "invalid")
	other = r
	other.Cursor = cursor
	other.Session = l.check(l.credentials(), "login_ok").Token
	l.check(other, "invalid")
	other = r
	other.Cursor = uuid.NewString() + cursor[36:]
	l.check(other, "invalid")
	flip := byte('A')
	if cursor[50] == 'A' {
		flip = 'B'
	}
	other.Cursor = cursor[:50] + string(flip) + cursor[51:]
	l.check(other, "invalid")
	_, err := l.s.db.Exec("DELETE FROM requests WHERE id=?", ids[1])
	must(t, err)
	other.Cursor = cursor
	l.check(other, "invalid")
	for _, bad := range []management.Request{
		func() management.Request { x := r; x.View = ""; return x }(),
		func() management.Request { x := r; x.View = "secret"; return x }(),
		func() management.Request { x := r; x.Target = ids[0]; return x }(),
		func() management.Request { x := r; x.Action = "job"; x.Target = ids[0]; return x }(),
		func() management.Request { x := r; x.Action = "environments"; return x }(),
	} {
		l.check(bad, "invalid")
	}
	r.Cursor = ""
	l.check(r, "jobs")
	must(t, l.admin.Control(t.Context(), "operator.revoke"))
	l.check(r, "session")
}
