// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func print(n int) string { return fmt.Sprintf("%064x", n) }

func addWaiting(t *testing.T, s *Store, item site.Site, n int) string {
	t.Helper()
	workerCheck(t, s.AddCIKey(item, "github", "ssh-ed25519 x", print(n)))
	return print(n)
}

func addActive(t *testing.T, s *Store, item site.Site, n int) string {
	t.Helper()
	fp := addWaiting(t, s, item, n)
	workerCheck(t, s.InstallCIKey(item.ID, fp, nil))
	return fp
}

func keyState(t *testing.T, s *Store, item site.Site, fp string) string {
	t.Helper()
	k, err := s.CIKey(item.ID, fp)
	if err == CIKeyMissing {
		return "none"
	}
	workerCheck(t, err)
	if k.Reason != "" {
		return k.State + " " + k.Reason
	}
	return k.State
}

func wantState(t *testing.T, s *Store, item site.Site, fp, want string) {
	t.Helper()
	if got := keyState(t, s, item, fp); got != want {
		t.Errorf("key %s is %q, expected %q", fp[60:], got, want)
	}
}

func refuses(t *testing.T, want CIRefusal, err error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("expected %s, got %v", string(want), err)
	}
}

func TestCIKeyLife(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop, other := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test")
	one := addWaiting(t, s, shop, 1)
	refuses(t, CIKeyKnown, s.AddCIKey(other, "github", "ssh-ed25519 x", one))
	refuses(t, CIKeyMissing, s.StopCIKey(shop.ID, one, false)) // It is discarded instead.
	refuses(t, CIKeyNotReady, s.InstallCIKey(other.ID, one, nil))
	workerCheck(t, s.InstallCIKey(shop.ID, one, nil))
	refuses(t, CIKeyNotReady, s.InstallCIKey(shop.ID, one, nil))
	refuses(t, CIKeyMissing, s.DiscardCIKey(shop.ID, one))
	wantState(t, s, shop, one, "active")
	refuses(t, CIKeyMissing, s.StopCIKey(other.ID, one, false))
	for range 2 { // A repeated Stop is no error.
		workerCheck(t, s.StopCIKey(shop.ID, one, false))
		wantState(t, s, shop, one, "stopped")
	}
	refuses(t, CIKeyNotReady, s.InstallCIKey(shop.ID, one, nil))
	workerCheck(t, s.AllowCIKey(shop.ID, one))
	wantState(t, s, shop, one, "active")
	refuses(t, CIKeyMissing, s.AllowCIKey(shop.ID, one))
	workerCheck(t, s.RemoveCIKey(shop.ID, one, false))
	wantState(t, s, shop, one, "removed")
	refuses(t, CIKeyMissing, s.AllowCIKey(shop.ID, one))
	refuses(t, CIKeyMissing, s.StopCIKey(shop.ID, one, false))
	refuses(t, CIKeyKnown, s.AddCIKey(shop, "again", "ssh-ed25519 x", one))
	two := addWaiting(t, s, shop, 2)
	workerCheck(t, s.DiscardCIKey(shop.ID, two))
	wantState(t, s, shop, two, "none")
	addWaiting(t, s, other, 2) // Nobody ever used it.

	// An old key has no entry before it is stopped.
	refuses(t, CIKeyMissing, s.StopCIKey(shop.ID, print(3), false))
	workerCheck(t, s.StopCIKey(shop.ID, print(3), true))
	workerCheck(t, s.RemoveCIKey(other.ID, print(3), true))
	wantState(t, s, shop, print(3), "stopped")
	wantState(t, s, other, print(3), "removed")
	refuses(t, CIKeyKnown, s.AddCIKey(shop, "again", "ssh-ed25519 x", print(3)))
}

func TestCIKeyLimits(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop, other := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test")
	for n := range MaxWaitingKeys {
		addWaiting(t, s, shop, n)
	}
	refuses(t, CITooWaiting, s.AddCIKey(shop, "github", "ssh-ed25519 x", print(90)))
	addWaiting(t, s, other, 91)
	// A key that ended makes room, and cannot be installed any more.
	rows{t, s}.must("UPDATE ci_keys SET ends_at=datetime('now','-1 second') WHERE fingerprint=?", print(0))
	wantState(t, s, shop, print(0), "none")
	refuses(t, CIKeyNotReady, s.InstallCIKey(shop.ID, print(0), nil))
	addWaiting(t, s, shop, 90)
	var hours float64
	workerCheck(t, s.db.QueryRow("SELECT (julianday(ends_at)-julianday('now'))*24 FROM ci_keys WHERE fingerprint=?", print(90)).Scan(&hours))
	if hours < 23.9 || hours > 24.1 {
		t.Error("waits for hours:", hours)
	}
	rows{t, s}.must("DELETE FROM ci_keys")
	for n := range MaxActiveKeys {
		addActive(t, s, shop, n)
	}
	extra := addWaiting(t, s, shop, 80)
	refuses(t, CITooActive, s.InstallCIKey(shop.ID, extra, nil))
	workerCheck(t, s.StopCIKey(shop.ID, print(0), false))
	workerCheck(t, s.InstallCIKey(shop.ID, extra, nil))
	refuses(t, CITooActive, s.AllowCIKey(shop.ID, print(0)))

	// Keys from before the list take no room, and need none.
	workerCheck(t, s.StopCIKey(shop.ID, print(70), true))
	workerCheck(t, s.AllowCIKey(shop.ID, print(70)))
	wantState(t, s, shop, print(70), "active")
	workerCheck(t, s.StopCIKey(shop.ID, print(1), false))
	workerCheck(t, s.AllowCIKey(shop.ID, print(0)))
}

// goOnline takes a release through the same steps as a deployment.
func goOnline(t *testing.T, s *Store, item site.Site, mode, digest string, commit bool) (site.Site, Change) {
	t.Helper()
	var err error
	item.Candidate, err = s.BeginCandidate(item, "registry.test/shop@sha256:"+digestOf(digest), "", item.Revision)
	workerCheck(t, err)
	p, err := s.BeginRoute(readied(t, s, item), mode, "site.activate")
	workerCheck(t, err)
	if commit {
		workerCheck(t, s.CommitRoute(p))
		workerCheck(t, s.FinishRoute(p.ID, true))
	}
	item, err = s.Site(item.Domain)
	workerCheck(t, err)
	return item, p
}

func TestKeysStopAtPutOnline(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop, other := approvedSite(t, s, old.ServerID, "shop.example.com"), approvedSite(t, s, old.ServerID, "other.example.com")
	shop, _ = goOnline(t, s, shop, "local", "a", true)
	active, waiting, neighbor := addActive(t, s, shop, 1), addWaiting(t, s, shop, 2), addActive(t, s, other, 3)
	workerCheck(t, s.StopCIKey(shop.ID, print(4), true))
	workerCheck(t, s.StopCIKey(shop.ID, print(5), true))
	workerCheck(t, s.AllowCIKey(shop.ID, print(5)))
	// A private version changes nothing.
	shop, _ = goOnline(t, s, shop, "local", "b", true)
	wantState(t, s, shop, active, "active")
	// Interrupted before the version is current, the site is still private.
	shop, p := goOnline(t, s, shop, "public", "c", false)
	wantState(t, s, shop, active, "active")
	wantState(t, s, shop, waiting, "waiting")
	// The repair commits, and the keys stop with it.
	workerCheck(t, s.CommitRoute(p))
	for fp, want := range map[string]string{active: "stopped went_online", waiting: "stopped went_online", print(4): "stopped", print(5): "stopped went_online"} {
		wantState(t, s, shop, fp, want)
	}
	wantState(t, s, other, neighbor, "active")
	workerCheck(t, s.FinishRoute(p.ID, true))
	// Allowed again with the password: installed keys work, others wait.
	workerCheck(t, s.AllowCIKey(shop.ID, active))
	workerCheck(t, s.AllowCIKey(shop.ID, waiting))
	wantState(t, s, shop, active, "active")
	wantState(t, s, shop, waiting, "waiting")
	// Later versions of a public site keep its keys.
	shop, err := s.Site(shop.Domain)
	workerCheck(t, err)
	shop, _ = goOnline(t, s, shop, "public", "d", true)
	wantState(t, s, shop, active, "active")
	wantState(t, s, shop, waiting, "waiting")
}

// The first version ever can be public. An old line says so itself and may put
// it online. A new key never decides who sees the site.
func TestFirstPublicVersion(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := approvedSite(t, s, old.ServerID, "shop.example.com")
	fresh, byHand := addActive(t, s, shop, 1), print(2)
	workerCheck(t, s.StopCIKey(shop.ID, byHand, true))
	workerCheck(t, s.AllowCIKey(shop.ID, byHand))
	shop, _ = goOnline(t, s, shop, "public", "a", true)
	wantState(t, s, shop, fresh, "stopped went_online")
	wantState(t, s, shop, byHand, "active")
}

func TestUseCIKey(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := approvedSite(t, s, old.ServerID, "shop.example.com")
	image := "registry.test/shop@sha256:" + digestOf("a")
	begin := func(actor string) error {
		t.Helper()
		item, err := s.Site(shop.Domain)
		workerCheck(t, err)
		c, err := s.BeginCI(item, image, actor, "local")
		if err == nil {
			item.Candidate = c
			workerCheck(t, s.AdvanceCandidate(&c, "removing", "", ""))
			workerCheck(t, s.AdvanceCandidate(&c, "failed", "", ""))
		}
		return err
	}
	active := addActive(t, s, shop, 1)
	workerCheck(t, begin(active))
	if k, err := s.CIKey(shop.ID, active); err != nil || k.LastUse == "" || k.Old {
		t.Fatal(k, err)
	}
	// An old key that nobody had seen is listed after its first request.
	workerCheck(t, begin(print(2)))
	if k, err := s.CIKey(shop.ID, print(2)); err != nil || k.LastUse == "" || !k.Old || k.State != "active" {
		t.Fatal(k, err)
	}
	workerCheck(t, begin("actor"))
	waiting := addWaiting(t, s, shop, 3)
	workerCheck(t, s.StopCIKey(shop.ID, active, false))
	workerCheck(t, s.RemoveCIKey(shop.ID, print(2), true))
	var before, after int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM jobs").Scan(&before))
	for _, fp := range []string{active, print(2), waiting} {
		refuses(t, CIStoppedKey, begin(fp))
	}
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM jobs").Scan(&after))
	if before != after {
		t.Fatal("a refused key left a job")
	}
}

func TestCISettings(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop, other := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "other.test")
	for _, want := range []bool{false, true, false} {
		if want {
			workerCheck(t, s.SetCICommands(shop.ID, true))
		} else {
			workerCheck(t, s.SetCICommands(shop.ID, false))
		}
		if on, err := s.CICommands(shop.ID); err != nil || on != want {
			t.Fatal(on, err)
		}
	}
	workerCheck(t, s.SetCICommands(shop.ID, true))
	if on, err := s.CICommands(other.ID); err != nil || on {
		t.Fatal("another site", on, err)
	}
	if host, port, err := s.CIAddress(); err != nil || host != "" || port != 0 {
		t.Fatal(host, port, err)
	}
	for port := range 2 {
		workerCheck(t, s.SetCIAddress("a.example", port+22))
		if host, got, err := s.CIAddress(); err != nil || host != "a.example" || got != port+22 {
			t.Fatal(host, got, err)
		}
	}
}

// A server that was not upgraded has no list, and says so.
func TestCIKeysNeedTheUpgrade(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	refuses(t, CIUpgrade, s.AddCIKey(shop, "github", "x", print(1)))
	refuses(t, CIUpgrade, s.StopCIKey(shop.ID, print(1), true))
	refuses(t, CIUpgrade, s.SetCICommands(shop.ID, true))
	refuses(t, CIUpgrade, s.SetCIAddress("a.example", 22))
	if keys, err := s.CIKeys(""); err != nil || keys != nil {
		t.Fatal(keys, err)
	}
	if on, err := s.CICommands(shop.ID); err != nil || on {
		t.Fatal(on, err)
	}
	if !strings.Contains(CIUpgrade.Error(), "34") {
		t.Fatal(CIUpgrade.Error())
	}
}

// The switch itself asks for the key, before it starts and in the step that
// makes the version count.
func TestStoppedKeyAtTheSwitch(t *testing.T) {
	s, _, old := setupFixture(t, 34)
	shop := approvedSite(t, s, old.ServerID, "shop.example.com")
	key := addActive(t, s, shop, 1)
	c, err := s.BeginCI(shop, "registry.test/shop@sha256:"+digestOf("a"), key, "local")
	workerCheck(t, err)
	shop.Candidate = c
	shop = readied(t, s, shop)
	workerCheck(t, s.StopCIKey(shop.ID, key, false))
	_, err = s.BeginRoute(shop, "local", "site.activate")
	refuses(t, CIStoppedKey, err)
	if p, e := s.PendingRoute(); e != nil || p.ID != "" {
		t.Fatal(p, e)
	}
	workerCheck(t, s.AllowCIKey(shop.ID, key))
	p, err := s.BeginRoute(shop, "local", "site.activate")
	workerCheck(t, err)
	workerCheck(t, s.StopCIKey(shop.ID, key, false))
	refuses(t, CIStoppedKey, s.CommitRoute(p))
	if now, e := s.Site(shop.Domain); e != nil || now.Revision != 0 {
		t.Fatal(now, e)
	}
	workerCheck(t, s.AllowCIKey(shop.ID, key))
	workerCheck(t, s.CommitRoute(p))
}
