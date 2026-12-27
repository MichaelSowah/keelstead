// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestDatabaseUsers(t *testing.T) {
	s, path, old := setupFixture(t, 30)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := reload(t, s, "shop.test")
	anna := site.DatabaseUser{Name: "anna", Role: site.UserRead}
	d, err := s.CreateDatabase(shop, choice("shop"), key)
	workerCheck(t, err)
	shop = reload(t, s, "shop.test")
	if s.AddUser(shop, d, anna, "verifier-one", key) == nil {
		t.Fatal("added a user to an unfinished database")
	}
	workerCheck(t, s.FinishDatabase(shop))
	shop = reload(t, s, "shop.test")
	d = shop.Database

	list := func(want ...User) {
		t.Helper()
		got, e := s.Users(d)
		workerCheck(t, e)
		if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
			t.Fatal(got, want)
		}
	}
	list()
	workerCheck(t, s.AddUser(shop, d, anna, "verifier-one", key))
	list(User{anna, "adding"})
	// A backup of the server never waits for a user that is not finished.
	workerCheck(t, s.BackupReady(""))
	// The same request again, with the password of its new answer.
	workerCheck(t, s.AddUser(shop, d, anna, "verifier-two", key))
	list(User{anna, "adding"})
	if v, e := s.UserVerifier(key, shop, d, anna); e != nil || v != "verifier-two" {
		t.Fatal(v, e)
	}
	if e := s.AddUser(shop, d, site.DatabaseUser{Name: "anna", Role: site.UserWrite}, "verifier", key); !errors.Is(e, site.ErrNameTaken) {
		t.Fatal(e)
	}
	workerCheck(t, s.FinishUser(d, "anna"))
	list(User{anna, "complete"})
	// A user of the server has one owner, whatever kind of login it is.
	for _, name := range []string{"anna", "shop_app", "shop_owner"} {
		if e := s.AddUser(shop, d, site.DatabaseUser{Name: name, Role: site.UserRead}, "verifier", key); !errors.Is(e, site.ErrNameTaken) {
			t.Error(name, e)
		}
	}
	other := approvedSite(t, s, old.ServerID, "other.test")
	if _, e := s.CreateDatabase(other, site.DatabaseChoice{Name: "fine", Owner: "anna"}, key); !errors.Is(e, site.ErrNameTaken) {
		t.Error(e)
	}

	workerCheck(t, s.ChangeUser(shop, d, anna, "verifier-three", key))
	list(User{anna, "password"})
	if v, e := s.UserVerifier(key, shop, d, anna); e != nil || v != "verifier-three" {
		t.Fatal(v, e)
	}
	workerCheck(t, s.FinishUser(d, "anna"))
	list(User{anna, "complete"})

	workerCheck(t, s.StopUser(shop, d, anna))
	list(User{anna, "removing"})
	workerCheck(t, s.StopUser(shop, d, anna))
	if s.ChangeUser(shop, d, anna, "verifier-four", key) == nil {
		t.Error("changed a user that is being removed")
	}
	workerCheck(t, s.FinishUser(d, "anna"))
	list()
	if _, e := s.UserVerifier(key, shop, d, anna); e == nil {
		t.Error("kept the verifier of a removed user")
	}
	if s.StopUser(shop, d, anna) == nil || s.ChangeUser(shop, d, anna, "v", key) == nil || s.FinishUser(d, "anna") == nil || s.FinishUser(d, "shop_app") == nil {
		t.Error("changed a user that does not exist")
	}
	// The name is free again, also for another database.
	d2, err := s.CreateDatabase(other, site.DatabaseChoice{Name: "fine", Owner: "anna"}, key)
	workerCheck(t, err)
	if d2.Role(true) != "anna" {
		t.Fatal(d2)
	}
	raw, err := os.ReadFile(path)
	workerCheck(t, err)
	if bytes.Contains(raw, []byte("verifier-")) {
		t.Error("a verifier is readable in the inventory file")
	}
}

// What a request began is found again after a crash, by the request alone.
func TestDatabaseUserRequest(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.CreateDatabase(reload(t, s, "shop.test"), choice("shop"), key)
	workerCheck(t, err)
	workerCheck(t, s.FinishDatabase(reload(t, s, "shop.test")))
	shop := reload(t, s, "shop.test")
	anna := site.DatabaseUser{Name: "anna", Role: site.UserMigration}

	id := uuid.NewString()
	workerCheck(t, s.BeginRequest(id, "database-user-add", shop.ID, [32]byte{}))
	pending := func(want AccountChange) {
		t.Helper()
		if got, e := s.PendingAccount(id); e != nil || got != want {
			t.Fatalf("%+v %v", got, e)
		}
	}
	complete := func(want bool) {
		t.Helper()
		if got, e := s.AccountComplete(id); e != nil || got != want {
			t.Fatal(got, e)
		}
	}
	pending(AccountChange{})
	complete(false)
	workerCheck(t, s.AddUser(shop, shop.Database, anna, "verifier", key))
	pending(AccountChange{Database: shop.Database.ID, Name: "anna", Role: anna.Role, Step: "adding"})
	complete(false)
	workerCheck(t, s.FinishUser(shop.Database, "anna"))
	pending(AccountChange{})
	complete(true)

	s.request, id = "", uuid.NewString()
	workerCheck(t, s.BeginRequest(id, "database-user-password", shop.ID, [32]byte{}))
	workerCheck(t, s.BeginPassword(key, shop, shop.Database, true, "new-owner-password"))
	pending(AccountChange{Database: shop.Database.ID, Name: "shop_owner", Role: "owner", Step: "password"})
	complete(false)
	workerCheck(t, s.FinishPassword(key, shop, shop.Database, true))
	pending(AccountChange{})
	complete(true)
}

func TestDatabaseUserLimit(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	shop := reload(t, s, "shop.test")
	_, err := s.CreateDatabase(shop, choice("shop"), key)
	workerCheck(t, err)
	workerCheck(t, s.FinishDatabase(reload(t, s, "shop.test")))
	shop = reload(t, s, "shop.test")
	add := func(name, role string) error {
		return s.AddUser(shop, shop.Database, site.DatabaseUser{Name: name, Role: role}, "verifier", key)
	}
	for i := range 20 {
		workerCheck(t, add(fmt.Sprintf("user%d", i), site.UserRead))
	}
	if e := add("onemore", site.UserRead); !errors.Is(e, site.ErrUserLimit) {
		t.Fatal(e)
	}
	// Keelstead's own short-lived login does not need room.
	workerCheck(t, add("shop_app_2", site.UserSecond))
	workerCheck(t, s.RemoveUsers(shop))
	if list, e := s.Users(shop.Database); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	workerCheck(t, add("user0", site.UserWrite))
}

func TestChangeDatabasePassword(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.CreateDatabase(reload(t, s, "shop.test"), choice("shop"), key)
	workerCheck(t, err)
	workerCheck(t, s.FinishDatabase(reload(t, s, "shop.test")))
	shop := reload(t, s, "shop.test")
	app, err := s.Password(key, shop, false)
	workerCheck(t, err)
	owner, err := s.Password(key, shop, true)
	workerCheck(t, err)
	if next, e := s.NextPassword(key, shop, shop.Database, true); e != nil || next != "" {
		t.Fatal("a change nobody began", e)
	}
	// Until the database server has it, the old one stays the password.
	workerCheck(t, s.BeginPassword(key, shop, shop.Database, true, "unused-password"))
	workerCheck(t, s.BeginPassword(key, shop, shop.Database, true, "new-owner-password"))
	workerCheck(t, s.BackupReady(""))
	if next, e := s.NextPassword(key, shop, shop.Database, true); e != nil || next != "new-owner-password" {
		t.Fatal(e)
	}
	if pw, e := s.Password(key, shop, true); e != nil || pw != owner {
		t.Fatal("used the new password too early", e)
	}
	workerCheck(t, s.FinishPassword(key, shop, shop.Database, true))
	if pw, e := s.Password(key, shop, true); e != nil || pw != "new-owner-password" {
		t.Fatal(e)
	}
	if next, e := s.NextPassword(key, shop, shop.Database, true); e != nil || next != "" {
		t.Fatal("still changing", e)
	}
	if s.FinishPassword(key, shop, shop.Database, true) == nil {
		t.Fatal("finished a change nobody began")
	}
	if pw, e := s.Password(key, shop, false); e != nil || pw != app {
		t.Fatal("changed the application's password too", e)
	}
}

// On schema 29 nobody can have users, and asking is not an error.
func TestDatabaseUsersNeedTheUpgrade(t *testing.T) {
	s, _, old := setupFixture(t, 29)
	key := hostKey(t, s)
	approvedSite(t, s, old.ServerID, "shop.test")
	_, err := s.PlanDatabase(reload(t, s, "shop.test"), "app", key)
	workerCheck(t, err)
	workerCheck(t, s.FinishDatabase(reload(t, s, "shop.test")))
	shop := reload(t, s, "shop.test")
	if list, e := s.Users(shop.Database); e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
	workerCheck(t, s.RemoveUsers(shop))
	if e := s.AddUser(shop, shop.Database, site.DatabaseUser{Name: "anna", Role: site.UserRead}, "v", key); !errors.Is(e, site.DatabasesUpgrade) {
		t.Fatal(e)
	}
}
