// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

func TestSFTPRows(t *testing.T) {
	s, _, old := setupFixture(t, 35)
	shop, blog := earlierSite(t, s, old.ServerID, "shop.test"), earlierSite(t, s, old.ServerID, "blog.test")
	refused := func(want, err error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	one := SFTPAccount{Name: "media", Site: shop.ID, UID: 70000, Label: "Laptop", Key: "ssh-ed25519 AAAA", Home: "/uploads", On: true}
	workerCheck(t, s.SaveSFTP(SFTPAccount{}, one))
	refused(SFTPTaken, s.SaveSFTP(SFTPAccount{}, SFTPAccount{Name: "media", Site: blog.ID, UID: 70001, Key: "ssh-ed25519 AAAA"}))
	if err := s.SaveSFTP(SFTPAccount{}, SFTPAccount{Name: "other", Site: blog.ID, UID: 70000, Key: "ssh-ed25519 AAAA"}); err == nil {
		t.Fatal("one number twice")
	}
	list, err := s.SFTPAccounts(shop.ID)
	workerCheck(t, err)
	if len(list) != 1 || list[0] != one {
		t.Fatalf("%+v", list)
	}
	next := one
	next.Key = "ssh-ed25519 BBBB"
	workerCheck(t, s.SaveSFTP(one, next))
	refused(SFTPChanged, s.SaveSFTP(one, next)) // Somebody was faster.

	// Another site reaches nothing of it.
	refused(SFTPMissing, s.StopSFTP(blog.ID, "media"))
	refused(SFTPMissing, s.EditSFTP(blog.ID, "media", "a", "/uploads"))
	refused(SFTPMissing, s.RemoveSFTP(shop.ID, "media")) // It is still on.
	workerCheck(t, s.EditSFTP(shop.ID, "media", "Desk", "/storage"))
	at := time.Date(2026, 12, 29, 8, 52, 0, 0, time.UTC)
	workerCheck(t, s.UsedSFTP(map[string]time.Time{"media": at, "nobody": at}))
	workerCheck(t, s.UsedSFTP(map[string]time.Time{"media": at.Add(-time.Hour)}))
	workerCheck(t, s.StopSFTP(shop.ID, "media"))
	if list, err = s.SFTPAccounts(""); err != nil || len(list) != 1 || list[0].On || list[0].Label != "Desk" || list[0].Home != "/storage" || list[0].LastUsed != "2026-12-29 08:52:00" {
		t.Fatalf("%+v %v", list, err)
	}
	workerCheck(t, s.RemoveSFTP(shop.ID, "media"))
	for i := range MaxSFTPAccounts {
		one.Name, one.UID = fmt.Sprintf("media%d", i), 70000+i
		workerCheck(t, s.SaveSFTP(SFTPAccount{}, one))
	}
	one.Name, one.UID = "more", 70100
	refused(SFTPMany, s.SaveSFTP(SFTPAccount{}, one))

	// The names that a copy did not get stay until an account is added.
	tx, err := s.db.Begin()
	workerCheck(t, err)
	workerCheck(t, s.leaveOutSFTP(tx, blog.ID, []string{"b", "a"}))
	workerCheck(t, tx.Commit())
	left := func(id string, want ...string) {
		t.Helper()
		if got, err := s.SFTPLeftOut(id); err != nil || !slices.Equal(got, want) {
			t.Fatal(got, err)
		}
	}
	left(blog.ID, "a", "b")
	left(shop.ID)
	workerCheck(t, s.SaveSFTP(SFTPAccount{}, SFTPAccount{Name: "a", Site: blog.ID, UID: 70200, Key: "ssh-ed25519 AAAA", On: true}))
	left(blog.ID)

	p, err := s.BeginRetirement(blog)
	workerCheck(t, err)
	workerCheck(t, s.Archive(p))
	refused(site.ErrMissing, s.SaveSFTP(SFTPAccount{Name: "a", Site: blog.ID}, SFTPAccount{Name: "a", Site: blog.ID, UID: 70200, On: true}))
	refused(site.ErrMissing, s.EditSFTP(blog.ID, "a", "x", "/uploads"))
}
