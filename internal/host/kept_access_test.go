// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// What still works after a person is removed is listed by site. A removed key and an
// account that is off open nothing, and the owner's login is not one that somebody added.
func TestManagementKeptAccess(t *testing.T) {
	h := setupHostLab(t, 40)
	m := h.SiteManager
	shop := liveSite(t, m, "shop.test")
	quiet, err := m.Create(site.Spec{Domain: "quiet.test", Type: "static", Health: "/"})
	must(t, err)
	if got, err := m.ManagementKeptAccess(t.Context()); err != nil || got == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if ready, err := m.ManagementEmailReady(t.Context()); err != nil || ready {
		t.Fatal(ready, err)
	}
	job := "(SELECT id FROM jobs WHERE target='" + shop.ID + "' LIMIT 1)"
	one, two := strings.Repeat("a", 64), strings.Repeat("b", 64)
	labSQL(t, m, "INSERT INTO ci_keys(site_id,fingerprint,name,public_key,state,old,installed) VALUES('"+shop.ID+"','"+one+"','github','ssh-ed25519 x','active',0,1),('"+shop.ID+"','"+two+"','former','ssh-ed25519 y','removed',0,1)")
	labSQL(t, m, "INSERT INTO sftp_accounts(name,site_id,uid,public_key,enabled) VALUES('esi','"+quiet.ID+"',2003,'ssh-ed25519 AAAA',0)")
	labSQL(t, m, "INSERT INTO sftp_accounts(name,site_id,uid,public_key,enabled) VALUES('ama','"+shop.ID+"',2001,'ssh-ed25519 AAAA',1),('kofi','"+shop.ID+"',2002,'ssh-ed25519 AAAA',0)")
	labSQL(t, m, "INSERT INTO database_accounts(name,database_id,site_id,job_id,role) VALUES('shop_owner',"+job+",'"+shop.ID+"',"+job+",'owner'),('report',"+job+",'"+shop.ID+"',"+job+",'read')")
	labSQL(t, m, "INSERT INTO message_services(kind,service,settings) VALUES('email','resend','{}')")
	got, err := m.ManagementKeptAccess(t.Context())
	must(t, err)
	want := []management.KeptAccess{{EnvironmentID: shop.ID, CIKeys: []string{"github"}, SFTP: []string{"ama"}, DatabaseUsers: []string{"report"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, want %+v (%s has nothing)", got, want, quiet.ID)
	}
	if ready, err := m.ManagementEmailReady(t.Context()); err != nil || !ready {
		t.Fatal(ready, err)
	}
}
