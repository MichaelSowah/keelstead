// SPDX-License-Identifier: AGPL-3.0-only
package agent

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

func TestDashboardExport(t *testing.T) {
	l := newAuth(t)
	session := l.check(l.credentials(), "login_ok")
	r := req("export_preview")
	r.Session, r.Proof = session.Token, session.Proof
	p := l.check(r, "audit_chunk").Export
	_, e := l.s.db.Exec(`WITH RECURSIVE n(x) AS(SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<1200) INSERT INTO audit(actor,event,outcome) SELECT 'local-root','session.logout','success' FROM n`)
	must(t, e)
	for i := range 500 {
		must(t, denialAt(t.Context(), l.s.db, "login", time.Now().Add(-time.Duration(i)*time.Minute)))
	}
	r.Action, r.Target, r.Key, r.Cursor = "export_start", p.ID, uuid.NewString(), p.Plan
	l.check(r, "stale_plan")
	must(t, l.s.denied.flush(l.s.db)) // Refusals wait up to a second, so they could end up in only one of the two exports.
	v := r
	v.Target, v.Cursor, v.Action = "", "", "reauth"
	v.Verification = &management.Verification{Environment: p.ID, Operation: "audit-export", Plan: p.Plan}
	v.Password = []byte(testPassword)
	l.check(v, "verified")
	page := l.check(r, "audit_chunk").Export
	var want, got bytes.Buffer
	must(t, l.admin.Export(t.Context(), &want))
	first := page.Cursor
	if first == "" {
		t.Fatal("missing cursor")
	}
	r.Action, r.Key, r.Target = "export_page", "", ""
	for {
		got.WriteString(page.Text)
		if page.Cursor == "" {
			break
		}
		r.Cursor = page.Cursor
		page = l.check(r, "audit_chunk").Export
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) || page.Sent != page.Total || page.Sent != int64(strings.Count(got.String(), "\n")) {
		t.Fatalf("CLI %d bytes dashboard %d, %d/%d", want.Len(), got.Len(), page.Sent, page.Total)
	}
	r.Cursor = first + "!"
	l.check(r, "stale_plan")
	_, e = l.s.db.Exec("DELETE FROM audit")
	must(t, e)
	r.Cursor = first
	l.check(r, "stale_plan")
	l.at = l.at.Add(6 * time.Minute)
	l.check(r, "stale_plan")
}
