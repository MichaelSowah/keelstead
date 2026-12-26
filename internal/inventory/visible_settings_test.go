// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

// A copy shows what the original showed, and nothing else.
func TestCopiedSettingsVisibility(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	save := func(batch map[string]site.Setting) {
		t.Helper()
		_, err := s.ChangeSettings(shop, key, batch)
		workerCheck(t, err)
		shop = reload(t, s, "shop.test")
	}
	save(map[string]site.Setting{"MODE": {Value: "fast", Visible: true}, "EARLIER": {Value: "promised"}, "TOKEN": {Value: "private", Secret: true, Visible: true}, "AGAIN": {Value: "one", Visible: true}})
	save(map[string]site.Setting{"AGAIN": {Value: "two"}, "EARLIER": {Value: "promised"}})
	want := map[string]site.Setting{"MODE": {Value: "fast", Visible: true}, "EARLIER": {}, "TOKEN": {Secret: true}, "AGAIN": {}}
	check := func(item site.Site) {
		t.Helper()
		got, err := s.ShownSettings(item, item.Config, key)
		workerCheck(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
	}
	check(shop)
	records, err := s.BackupRecords(t.Context(), shop)
	workerCheck(t, err)
	raw, err := json.Marshal(records)
	workerCheck(t, err)
	copied := approvedSite(t, s, old.ServerID, "copy.test")
	workerCheck(t, s.ImportRecords(copied, shop, raw, key, key))
	check(reload(t, s, "copy.test"))
}
