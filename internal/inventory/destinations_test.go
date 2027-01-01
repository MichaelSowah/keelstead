// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

func TestDestinations(t *testing.T) {
	s, _, old := serverFixture(t)
	ctx, key := t.Context(), hostKey(t, s)
	vault := Destination{ID: uuid.NewString(), Name: "Vault", Kind: "s3", Settings: `{"bucket":"b"}`, Keep: 30}
	if err := s.AddDestination(ctx, key, vault, []byte("one")); !errors.Is(err, ErrServerSchema) || !strings.Contains(err.Error(), "--to=40") {
		t.Fatal(err)
	}
	if _, err := s.SaveBackupSchedule(old.ID, "daily", 30, vault.ID); !errors.Is(err, ErrServerSchema) {
		t.Fatal(err)
	}
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	workerCheck(t, s.AddDestination(ctx, key, vault, []byte("one")))
	other := Destination{ID: uuid.NewString(), Name: "vault", Kind: "sftp", Settings: "{}"}
	if err := s.AddDestination(ctx, key, other, nil); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	other.Name = "Box"
	workerCheck(t, s.AddDestination(ctx, key, other, nil))
	if _, err := s.Secret(key, DestinationScope(other.ID)); err == nil {
		t.Fatal("a secret that nobody gave")
	}
	got, err := s.Destination(vault.ID)
	workerCheck(t, err)
	if got.Changed = ""; got != vault {
		t.Fatal(got)
	}

	// The schedule keeps its destination in the same write.
	row, err := s.SaveBackupSchedule(old.ID, "daily", 30, vault.ID)
	workerCheck(t, err)
	if all, err := s.BackupSchedules(); err != nil || row.Destination != vault.ID || all[old.ID] != row {
		t.Fatal(row, all, err)
	}
	if _, err = s.SaveBackupSchedule(old.ID, "weekly", 30, uuid.NewString()); err == nil {
		t.Fatal("an unknown destination")
	}
	if same, err := s.BackupSchedule(old.ID); err != nil || same != row {
		t.Fatal(same, err)
	}
	if err = s.RemoveDestination(ctx, vault.ID); !errors.Is(err, ErrInUse) {
		t.Fatal(err)
	}

	sent := RemoteCopy{Destination: vault.ID, Backup: uuid.NewString(), Schedule: row.ID, Scope: old.ID, Size: 5}
	again, err := s.StartCopy(ctx, sent)
	workerCheck(t, err)
	workerCheck(t, s.NoteUpload(ctx, vault.ID, sent.Backup, "upload+1"))
	retried, err := s.StartCopy(ctx, sent)
	workerCheck(t, err)
	if again || !retried {
		t.Fatal(again, retried)
	}
	workerCheck(t, s.KeepCopy(ctx, vault.ID, sent.Backup))
	if again, err = s.StartCopy(ctx, sent); err != nil || again {
		t.Fatal(again, err)
	}
	list, err := s.RemoteCopies("")
	workerCheck(t, err)
	if len(list) != 1 || list[0].State != CopyKept || list[0].Upload != "" || list[0].Sent == "" || list[0].Scope != old.ID {
		t.Fatal(list)
	}
	workerCheck(t, s.LeaveCopies(ctx, vault.ID, []string{sent.Backup}))

	// Another name or period keeps the list, another place forgets it. The secret
	// is always the one of the last form.
	vault.Name, vault.Keep = "VAULT", 0
	workerCheck(t, s.ReplaceDestination(ctx, key, vault, []byte("two"), false))
	if list, err = s.RemoteCopies(vault.ID); err != nil || len(list) != 1 || list[0].State != CopyLeaving {
		t.Fatal(list, err)
	}
	if secret, err := s.Secret(key, DestinationScope(vault.ID)); err != nil || string(secret) != "two" {
		t.Fatal(err)
	}
	vault.Name = "box"
	if err = s.ReplaceDestination(ctx, key, vault, nil, false); !errors.Is(err, site.ErrConflict) {
		t.Fatal(err)
	}
	vault.Name = "Vault"
	workerCheck(t, s.ReplaceDestination(ctx, key, vault, nil, true))
	if list, err = s.RemoteCopies(vault.ID); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err = s.Secret(key, DestinationScope(vault.ID)); err == nil {
		t.Fatal("the old secret stayed")
	}
	if _, err = s.SaveBackupSchedule(old.ID, "daily", 30, ""); err != nil {
		t.Fatal(err)
	}
	workerCheck(t, s.RemoveDestination(ctx, vault.ID))
	if err = s.RemoveDestination(ctx, vault.ID); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

func TestServerDetailsAndLimits(t *testing.T) {
	s, _, old := serverFixture(t)
	ctx := t.Context()
	if err := s.SetDiskLimit(ctx, old.ID, 5); !errors.Is(err, ErrServerSchema) {
		t.Fatal(err)
	}
	if limits, err := s.DiskLimits(); err != nil || len(limits) != 0 {
		t.Fatal(limits, err)
	}
	workerCheck(t, s.UpgradeServerSchema(ctx, uuid.NewString()))
	for _, d := range []ServerDetails{{}, {"web", "Accra", "Africa/Accra"}, {"web 2", "", ""}} {
		if d != (ServerDetails{}) {
			workerCheck(t, s.SaveServerDetails(ctx, d))
		}
		if got, err := s.ServerDetails(); err != nil || got != d {
			t.Fatal(got, err)
		}
	}
	workerCheck(t, s.SetDiskLimit(ctx, old.ID, 5))
	workerCheck(t, s.SetDiskLimit(ctx, old.ID, 7))
	if limits, err := s.DiskLimits(); err != nil || !reflect.DeepEqual(limits, map[string]int64{old.ID: 7}) {
		t.Fatal(limits, err)
	}
	workerCheck(t, s.SetDiskLimit(ctx, old.ID, 0))
	if limits, err := s.DiskLimits(); err != nil || len(limits) != 0 {
		t.Fatal(limits, err)
	}
	if err := s.SetDiskLimit(ctx, uuid.NewString(), 5); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}
