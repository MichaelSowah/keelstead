// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// earlierRouting is what v0.4.6 reads. It refuses every other field and format.
type earlierRouting struct {
	Format    int  `json:"format"`
	HTTP      bool `json:"http,omitempty"`
	Redirects []struct {
		From, To string
		Code     int
	} `json:"redirects,omitempty"`
	Rewrites        []struct{ From, To string }        `json:"rewrites,omitempty"`
	Headers         []struct{ On, Name, Value string } `json:"headers,omitempty"`
	RealIP          bool                               `json:"real_ip,omitempty"`
	ForwardedServer bool                               `json:"forwarded_server,omitempty"`
	Compression     string                             `json:"compression,omitempty"`
	MaxBody         int                                `json:"max_body,omitempty"`
	Logs            *struct {
		Format string
		Days   int
	} `json:"logs,omitempty"`
}

func readableBefore(t *testing.T, s *Store) {
	t.Helper()
	documents, err := s.db.Query("SELECT document FROM routing_versions")
	workerCheck(t, err)
	defer documents.Close()
	n := 0
	for ; documents.Next(); n++ {
		var text string
		workerCheck(t, documents.Scan(&text))
		d := json.NewDecoder(strings.NewReader(text))
		d.DisallowUnknownFields()
		var r earlierRouting
		if err := d.Decode(&r); err != nil || r.Format != 1 {
			t.Errorf("v0.4.6 cannot read %s: %v", text, err)
		}
	}
	if workerCheck(t, documents.Err()); n == 0 {
		t.Fatal("no settings")
	}
}

// Below schema 35 the inventory takes nothing that v0.4.6 cannot read, whoever
// asks for it. On 35 the same settings are saved and copied.
func TestRoutingFormatOfInventory(t *testing.T) {
	added := &site.Routing{Format: 2, MaxBody: 5, CloudflareOnly: true, Login: &site.Login{OpenPaths: []string{"/ping"}},
		Clear: &site.ClearCommand{Command: site.Command{Text: "php artisan cache:clear", Limit: 5}, Approved: true}}
	for _, schema := range []int{34, 35} {
		s, _, old := setupFixture(t, schema)
		r := rows{t, s}
		key := hostKey(t, s)
		shop := approvedSite(t, s, old.ServerID, "shop.test")
		// Format 2 without a new setting is saved as format 1.
		shop = r.edit(shop, &site.Route{Rules: &site.Routing{Format: 2, MaxBody: 7}})
		if shop.Route.Rules.Format != 1 || shop.Route.Rules.MaxBody != 7 {
			t.Fatalf("%+v", shop.Route.Rules)
		}
		if schema == 34 {
			readableBefore(t, s)
			_, err := s.BeginRouteEdit(shop, "site.routing", &site.Route{Rules: added}, nil)
			if !errors.Is(err, ErrProtectionSchema) || !strings.Contains(err.Error(), "--to=35 first") {
				t.Fatal(err)
			}
			tx, err := s.db.Begin()
			workerCheck(t, err)
			if err = startRouting(tx, shop.ID, added, 301); !errors.Is(err, ErrProtectionSchema) {
				t.Error(err)
			}
			workerCheck(t, tx.Rollback())
			if again := r.load(shop.Domain); !again.Equal(shop) {
				t.Error("a refusal changed the settings")
			}
			readableBefore(t, s)
			continue
		}

		shop = r.edit(shop, &site.Route{Rules: added})
		if !reflect.DeepEqual(shop.Route, &site.Route{Rules: added}) {
			t.Fatalf("%+v", shop.Route)
		}
		stage := approvedSite(t, s, old.ServerID, "stage.shop.test")
		tx, err := s.db.Begin()
		workerCheck(t, err)
		workerCheck(t, copyRouting(tx, schema, shop.ID, stage.ID))
		workerCheck(t, tx.Commit())
		if stage = r.load(stage.Domain); stage.Route.Rules.CloudflareOnly || !reflect.DeepEqual(stage.Route.Rules.Login, added.Login) || !reflect.DeepEqual(stage.Route.Rules.Clear, added.Clear) || stage.Route.Rules.MaxBody != added.MaxBody {
			t.Fatalf("staging: %+v", stage.Route)
		}
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		one := approvedSite(t, s, old.ServerID, "one.test")
		workerCheck(t, s.ImportRecords(one, shop, raw, key, key))
		// A command of a backup waits for the password.
		back := *added
		back.Clear = &site.ClearCommand{Command: added.Clear.Command}
		if one = r.load(one.Domain); !reflect.DeepEqual(one.Route.Rules, &back) {
			t.Fatalf("restored: %+v", one.Route)
		}
		older, _, target := setupFixture(t, 34)
		if err = older.ImportRecords(target, shop, raw, hostKey(t, older), hostKey(t, older)); !errors.Is(err, ErrProtectionSchema) {
			t.Error("an older inventory", err)
		}
	}
}
