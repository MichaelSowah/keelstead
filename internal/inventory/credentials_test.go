// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func TestCredentials(t *testing.T) {
	ctx := t.Context()
	s, _, old := setupFixture(t, 31)
	key := hostKey(t, s)
	begin := func(op string) string {
		s.request = ""
		id := uuid.NewString()
		workerCheck(t, s.BeginRequest(id, op, old.ServerID, [32]byte{1}))
		return id
	}
	finished := func(id string) {
		t.Helper()
		if state, info, err := s.RequestOutcome(id); err != nil || state != "succeeded" || info != "complete" {
			t.Fatal(state, info, err)
		}
	}
	add := func(registry, path, token string) string {
		t.Helper()
		id, request := uuid.NewString(), begin("credential-add")
		workerCheck(t, s.AddCredential(ctx, key, Credential{ID: id, Registry: registry, Path: path, Username: "robot"}, token))
		finished(request)
		return id
	}
	whole, owner, image := add("ghcr.io", "", "one"), add("ghcr.io", "acme", "two"), add("ghcr.io", "acme/shop", "three")
	list, err := s.Credentials(ctx)
	workerCheck(t, err)
	if len(list) != 3 || list[0].ID != whole || list[0].Created == "" || list[0].Checked == "" || list[0].Result != "ok" {
		t.Fatal(list)
	}
	for repository, want := range map[string]string{
		"ghcr.io/other/x": whole, "ghcr.io/acme/x": owner, "ghcr.io/acme/shop": image, "ghcr.io/acme/shop/web": image, "ghcr.io/acme/shopping": owner, "quay.io/acme/shop": "",
	} {
		if c := CredentialFor(list, repository); c.ID != want {
			t.Error(repository, c.Path)
		}
	}

	// The same place twice, an unknown one and an older inventory change nothing.
	request := begin("credential-add")
	if err = s.AddCredential(ctx, key, Credential{ID: uuid.NewString(), Registry: "ghcr.io", Path: "acme", Username: "robot"}, "four"); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	if err = s.ReplaceCredential(ctx, key, uuid.NewString(), "robot", "four"); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if err = s.RemoveCredential(ctx, uuid.NewString()); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if state, _, _ := s.RequestOutcome(request); state != "started" {
		t.Fatal(state)
	}
	var secrets int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM secrets WHERE site='@host' AND name='registry'").Scan(&secrets))
	if secrets != 3 {
		t.Fatal(secrets)
	}

	request = begin("credential-replace")
	workerCheck(t, s.ReplaceCredential(ctx, key, owner, "other", "five"))
	finished(request)
	token, err := s.Secret(key, CredentialScope(owner))
	workerCheck(t, err)
	list, err = s.Credentials(ctx)
	workerCheck(t, err)
	if string(token) != "five" || list[1].Username != "other" || list[1].Registry != "ghcr.io" || list[1].Path != "acme" {
		t.Fatal(list[1])
	}
	workerCheck(t, s.CheckedCredential(ctx, owner, false))
	list, err = s.Credentials(ctx)
	workerCheck(t, err)
	if list[1].Result != "refused" {
		t.Fatal(list[1])
	}

	request = begin("credential-remove")
	workerCheck(t, s.RemoveCredential(ctx, owner))
	finished(request)
	var left int
	workerCheck(t, s.db.QueryRow("SELECT (SELECT count(*) FROM credentials WHERE id=?1)+(SELECT count(*) FROM secrets WHERE environment=?1)", owner).Scan(&left))
	if left != 0 {
		t.Fatal("a removed credential left something")
	}
	workerCheck(t, s.CheckedCredential(ctx, owner, true)) // Removed meanwhile.
}

// The row, the token and the answer to the request are one step. A stop at
// any of them leaves none of the three.
func TestCredentialAtomic(t *testing.T) {
	ctx := t.Context()
	for name, trigger := range map[string]string{
		"at the token":   "CREATE TRIGGER stop BEFORE INSERT ON secrets BEGIN SELECT RAISE(ABORT,'stopped'); END",
		"at the request": "CREATE TRIGGER stop BEFORE UPDATE ON request_journal BEGIN SELECT RAISE(ABORT,'stopped'); END",
		"at the removal": "CREATE TRIGGER stop BEFORE DELETE ON credentials BEGIN SELECT RAISE(ABORT,'stopped'); END",
	} {
		t.Run(name, func(t *testing.T) {
			s, _, old := setupFixture(t, 31)
			key := hostKey(t, s)
			saved := uuid.NewString()
			workerCheck(t, s.AddCredential(ctx, key, Credential{ID: saved, Registry: "quay.io", Username: "robot"}, "one"))
			workerCheck(t, s.BeginRequest(uuid.NewString(), "credential-add", old.ServerID, [32]byte{1}))
			_, err := s.db.Exec(trigger)
			workerCheck(t, err)
			next := uuid.NewString()
			if name != "at the removal" {
				if s.AddCredential(ctx, key, Credential{ID: next, Registry: "ghcr.io", Username: "robot"}, "two") == nil || s.ReplaceCredential(ctx, key, saved, "other", "two") == nil {
					t.Fatal("not stopped")
				}
			}
			if name != "at the token" && s.RemoveCredential(ctx, saved) == nil {
				t.Fatal("not stopped")
			}
			list, err := s.Credentials(ctx)
			workerCheck(t, err)
			token, err := s.Secret(key, CredentialScope(saved))
			workerCheck(t, err)
			if len(list) != 1 || list[0].Username != "robot" || string(token) != "one" {
				t.Fatal(list)
			}
			if state, _, _ := s.RequestOutcome(s.request); state != "started" {
				t.Fatal(state)
			}
		})
	}
}

func TestCredentialsOlderInventory(t *testing.T) {
	ctx := t.Context()
	s, _, _ := setupFixture(t, 30)
	if list, err := s.Credentials(ctx); err != nil || list != nil {
		t.Fatal(list, err)
	}
	if err := s.AddCredential(ctx, hostKey(t, s), Credential{ID: uuid.NewString(), Registry: "ghcr.io", Username: "robot"}, "x"); err == nil {
		t.Fatal("saved in an older inventory")
	}
	workerCheck(t, s.CheckedCredential(ctx, uuid.NewString(), true))
}

// A credential request that never finished changed nothing.
func TestCredentialRecovery(t *testing.T) {
	s, _, old := setupFixture(t, 31)
	for _, op := range []string{"credential-add", "credential-replace", "credential-remove"} {
		id := uuid.NewString()
		s.request = ""
		workerCheck(t, s.BeginRequest(id, op, old.ServerID, [32]byte{1}))
		s.request = ""
		if err := s.FinishInterrupted(id, "succeeded", "complete"); err == nil {
			t.Fatal("invented a success")
		}
		workerCheck(t, s.FinishInterrupted(id, "failed", "refused before changes"))
	}
}
