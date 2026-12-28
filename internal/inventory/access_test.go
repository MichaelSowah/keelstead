// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func TestAccessSecrets(t *testing.T) {
	ctx := t.Context()
	s, _, _ := setupFixture(t, 33)
	key := hostKey(t, s)
	owner := AccessSecret{ID: uuid.NewString(), Kind: AccessGitHub, Name: "Example-Org"}
	private := AccessSecret{ID: uuid.NewString(), Kind: AccessComposer, Name: "repo.example.com"}
	allowed := AccessSecret{ID: uuid.NewString(), Kind: AccessComposer, Name: "cdn.example.com"}
	workerCheck(t, s.AddAccess(ctx, key, owner, "", []byte("one")))
	workerCheck(t, s.AddAccess(ctx, key, private, "robot", []byte("two")))
	workerCheck(t, s.AddAccess(ctx, key, allowed, "", nil))
	same := owner
	same.ID, same.Name = uuid.NewString(), "example-org"
	if err := s.AddAccess(ctx, key, same, "", []byte("x")); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	list, err := s.AccessSecrets(ctx)
	workerCheck(t, err)
	if len(list) != 3 || AccessFor(list, AccessGitHub, "EXAMPLE-ORG").ID != owner.ID || AccessFor(list, AccessComposer, "Example-Org").ID != "" ||
		!AccessFor(list, AccessComposer, "repo.example.com").Token || AccessFor(list, AccessComposer, "cdn.example.com").Token || list[0].Saved == "" {
		t.Fatal(list)
	}
	// Two-factor login cannot be turned off while a token is stored. A host
	// that is only allowed does not count.
	names, err := s.CredentialNames(ctx)
	workerCheck(t, err)
	if want := []string{"github.com/Example-Org", "repo.example.com"}; !reflect.DeepEqual(names, want) {
		t.Fatal(names)
	}
	workerCheck(t, s.ReplaceAccess(ctx, key, owner.ID, "", []byte("three")))
	if _, token, err := s.AccessLogin(key, owner.ID); err != nil || string(token) != "three" {
		t.Fatal(string(token), err)
	}
	if user, token, err := s.AccessLogin(key, private.ID); err != nil || user != "robot" || string(token) != "two" {
		t.Fatal(user, err)
	}
	if s.ReplaceAccess(ctx, key, private.ID, "robot", nil) == nil || s.ReplaceAccess(ctx, key, private.ID, "ro\nbot", []byte("x")) == nil {
		t.Fatal("a user name that nobody could read back")
	}
	workerCheck(t, s.ReplaceAccess(ctx, key, private.ID, "", nil))
	if _, err := s.Secret(key, AccessScope(private.ID)); err == nil {
		t.Fatal("the old token stayed")
	}
	workerCheck(t, s.RemoveAccess(ctx, owner.ID))
	if _, err := s.Secret(key, AccessScope(owner.ID)); err == nil {
		t.Fatal("the token stayed")
	}
	if err = s.RemoveAccess(ctx, owner.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if err = s.ReplaceAccess(ctx, key, owner.ID, "", []byte("x")); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if names, err = s.CredentialNames(ctx); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
}

// The secret, its row and the answer to the request are one write.
func TestAccessAtomic(t *testing.T) {
	ctx := t.Context()
	for name, trigger := range map[string]string{
		"at the token":   "CREATE TRIGGER stop BEFORE INSERT ON secrets BEGIN SELECT RAISE(ABORT,'stopped'); END",
		"at the request": "CREATE TRIGGER stop BEFORE UPDATE ON request_journal BEGIN SELECT RAISE(ABORT,'stopped'); END",
	} {
		t.Run(name, func(t *testing.T) {
			s, _, old := setupFixture(t, 33)
			key := hostKey(t, s)
			saved := AccessSecret{ID: uuid.NewString(), Kind: AccessGitHub, Name: "one"}
			workerCheck(t, s.AddAccess(ctx, key, saved, "", []byte("one")))
			workerCheck(t, s.BeginRequest(uuid.NewString(), "access-add", old.ServerID, [32]byte{1}))
			_, err := s.db.Exec(trigger)
			workerCheck(t, err)
			if s.AddAccess(ctx, key, AccessSecret{ID: uuid.NewString(), Kind: AccessGitHub, Name: "two"}, "", []byte("two")) == nil || s.ReplaceAccess(ctx, key, saved.ID, "", []byte("two")) == nil {
				t.Fatal("not stopped")
			}
			if name == "at the request" && s.RemoveAccess(ctx, saved.ID) == nil {
				t.Fatal("not stopped")
			}
			list, err := s.AccessSecrets(ctx)
			workerCheck(t, err)
			if _, token, err := s.AccessLogin(key, saved.ID); err != nil || len(list) != 1 || string(token) != "one" {
				t.Fatal(list, err)
			}
		})
	}
}

func TestAccessOlderInventory(t *testing.T) {
	s, _, _ := setupFixture(t, 32)
	if list, err := s.AccessSecrets(t.Context()); err != nil || list != nil {
		t.Fatal(list, err)
	}
	if err := s.AddAccess(t.Context(), hostKey(t, s), AccessSecret{ID: uuid.NewString(), Kind: AccessGitHub, Name: "one"}, "", []byte("x")); err != site.FilesUpgrade {
		t.Fatal(err)
	}
}

func TestAccessRecovery(t *testing.T) {
	s, _, old := setupFixture(t, 33)
	for _, op := range []string{"access-add", "access-replace", "access-remove"} {
		id := uuid.NewString()
		s.request = ""
		workerCheck(t, s.BeginRequest(id, op, old.ServerID, [32]byte{1}))
		s.request = ""
		workerCheck(t, s.FinishInterrupted(id, "failed", "refused before changes"))
	}
}

// The user name says who may read the packages, so nothing keeps it readable.
func TestAccessNamesNobody(t *testing.T) {
	s, path, old := setupFixture(t, 33)
	key := hostKey(t, s)
	a := AccessSecret{ID: uuid.NewString(), Kind: AccessComposer, Name: "repo.example.com"}
	workerCheck(t, s.AddAccess(t.Context(), key, a, "marker-user", []byte("marker-token")))
	job := fillFiles(t, s, old)
	if job == "" {
		t.Fatal("no version")
	}
	for name, rows := range inventoryRows(t, s.db).tables {
		if text := fmt.Sprintf("%s", rows); strings.Contains(text, "marker-") {
			t.Error(name)
		}
	}
	workerCheck(t, s.Close())
	for _, file := range []string{path, path + "-wal"} {
		raw, err := os.ReadFile(file)
		if err != nil && !os.IsNotExist(err) || bytes.Contains(raw, []byte("marker-")) {
			t.Fatal(file, err)
		}
	}
}

// What GitHub said belongs to the token that it was asked about.
func TestAccessLastCheck(t *testing.T) {
	ctx := t.Context()
	s, _, old := setupFixture(t, 33)
	key := hostKey(t, s)
	hub, host := AccessSecret{ID: uuid.NewString(), Kind: AccessGitHub, Name: "acme"}, AccessSecret{ID: uuid.NewString(), Kind: AccessComposer, Name: "repo.example.com"}
	workerCheck(t, s.AddAccess(ctx, key, hub, "", []byte("one")))
	workerCheck(t, s.AddAccess(ctx, key, host, "", []byte("two")))
	now := func(id string) AccessSecret {
		t.Helper()
		list, err := s.AccessSecrets(ctx)
		workerCheck(t, err)
		return list[slices.IndexFunc(list, func(a AccessSecret) bool { return a.ID == id })]
	}
	if a, b := now(hub.ID), now(host.ID); a.Result != AccessOK || a.Checked == "" || b.Result != "" || b.Checked != "" {
		t.Fatal(a, b)
	}
	early := func(set string) { rows{t, s}.must("UPDATE access_secrets SET " + set + " WHERE kind='github'") }
	early("saved_at='2026-12-01 10:00:00',checked_at='2026-12-01 10:00:00'")
	read := now(hub.ID)
	workerCheck(t, s.CheckedAccess(ctx, read, "token_refused"))
	if a := now(hub.ID); a.Result != "token_refused" || a.Checked <= read.Checked || a.Saved != read.Saved {
		t.Fatal(a)
	}
	// Another answer of the same kind within five minutes writes nothing.
	early("checked_at=datetime('now','-4 minutes')")
	recent := now(hub.ID)
	workerCheck(t, s.CheckedAccess(ctx, read, "token_refused"))
	if a := now(hub.ID); !reflect.DeepEqual(a, recent) {
		t.Fatal(a)
	}
	workerCheck(t, s.ReplaceAccess(ctx, key, hub.ID, "", []byte("three")))
	workerCheck(t, s.CheckedAccess(ctx, read, "token_refused"))
	if a := now(hub.ID); a.Result != AccessOK {
		t.Fatal("the new token got the answer about the old one", a)
	}
	// The last finished check of a site says which hosts it needs.
	shop := earlierSite(t, s, old.ServerID, "shop.test")
	save := func(access ...string) {
		t.Helper()
		workerCheck(t, s.SavePrepared(shop, Prepared{ID: uuid.NewString(), Origin: "zip", Image: "x", Size: 1, SHA256: treeB, Files: treeA, Report: "{}", Access: access}))
	}
	save(host.ID, host.ID, uuid.NewString())
	if a := now(host.ID); !slices.Equal(a.Sites, []string{shop.ID}) || len(now(hub.ID).Sites) != 0 {
		t.Fatal(a)
	}
	save()
	if a := now(host.ID); len(a.Sites) != 0 {
		t.Fatal(a)
	}
	save(host.ID)
	workerCheck(t, s.RemoveAccess(ctx, host.ID))
}
