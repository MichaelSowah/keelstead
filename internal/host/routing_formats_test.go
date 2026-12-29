// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/management"
)

func routingRows(t *testing.T, m SiteManager, id string) (out []string) {
	t.Helper()
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	found, err := db.Query("SELECT document FROM routing_versions WHERE site_id=? ORDER BY number", id)
	must(t, err)
	defer found.Close()
	for found.Next() {
		var text string
		must(t, found.Scan(&text))
		out = append(out, text)
	}
	must(t, found.Err())
	return out
}

// Until something puts the new settings into use, no way in accepts them: not
// the draft, not the review of one that is there already, and not
// the terminal. Below schema 35 the answer is the command for the upgrade.
func TestNewRoutingSettingsRefused(t *testing.T) {
	for schema, want := range map[int]management.RoutingProblem{
		34: {Code: "upgrade_required", Field: "basicAuth", Command: "keelstead inventory upgrade --to=35"},
		35: {Code: "not_connected", Field: "basicAuth"},
	} {
		m, lab, s := newDraftLabAt(t, schema)
		state := lab.state(t, m, s.ID)
		if state.Refusal != "" || state.Upgrade != "" || state.SettingsUpgrade != want.Command {
			t.Fatalf("%d: %+v", schema, state)
		}
		refused := func(way string, err error) {
			t.Helper()
			if p := management.ProblemOf(err); p == nil || *p != want {
				t.Errorf("%d, %s: %+v %v", schema, way, p, err)
			}
		}
		protected := state.Document
		protected.BasicAuth, protected.OpenPaths = true, []string{"/webhooks/"}
		_, err := save(t, m, s.ID, 0, protected)
		refused("draft", err)
		if again := lab.state(t, m, s.ID); !reflect.DeepEqual(again, state) {
			t.Fatalf("a refusal saved something: %+v", again)
		}

		// Everything else works as before, and v0.4.6 can read what is saved.
		plain := fullDocument(state.Document)
		draft, err := save(t, m, s.ID, 0, plain)
		must(t, err)
		saved, err := m.savedDraft(s.ID)
		must(t, err)
		var fields map[string]json.RawMessage
		must(t, json.Unmarshal(saved.Document, &fields))
		if _, there := fields["basicAuth"]; there || len(fields) != 22 {
			t.Error("fields of the draft:", len(fields), string(saved.Document))
		}
		s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
		rows := routingRows(t, m, s.ID)
		if len(rows) != 2 || slices.ContainsFunc(rows, func(row string) bool { return !strings.HasPrefix(row, `{"format":1`) }) {
			t.Error(rows)
		}

		// A draft that got there another way.
		plain.RoutingAccess = protected.RoutingAccess
		plain.HTTPS, plain.Keep = true, 9
		raw, err := plain.Text()
		must(t, err)
		number := lab.state(t, m, s.ID).Draft.Number
		must(t, m.host.withActivity(func(a *activity.Store) (err error) {
			number, err = a.SaveDraft(s.ID, number, raw, time.Now())
			return err
		}))
		if shown := lab.state(t, m, s.ID).Draft; shown.Error == nil || *shown.Error != want || shown.Document == nil {
			t.Errorf("%d: %+v", schema, shown)
		}
		loads := lab.reloads
		_, _, err = m.ManagementDeployment(t.Context(), s.ID, management.RoutingApply, management.Selection{RoutingDraft: number})
		refused("review", err)

		// A version that a later Keelstead put into use.
		labSQL(t, m, `INSERT INTO jobs(id,operation,target,step,finished_at) VALUES('later','site.routing','`+s.ID+`','complete',CURRENT_TIMESTAMP)`)
		labSQL(t, m, `INSERT INTO routing_versions(site_id,number,job_id,document) VALUES('`+s.ID+`',3,'later','{"format":2,"login":{}}')`)
		_, err = m.PreviewRoutingRevert(s.Domain, 3)
		refused("terminal", err)
		if err = m.RevertRouting(t.Context(), s.Domain, 3, "any"); !errors.As(err, new(*management.RoutingError)) {
			t.Error(schema, err)
		}
		if now, err := m.recorded(s.Domain); err != nil || !now.Equal(s) || lab.reloads != loads {
			t.Error("a refusal changed the site", err)
		}
	}
}
