// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"

	"github.com/keelstead/keelstead/internal/inventory"
)

var ErrPending = errors.New("recovery pending: download the encrypted export and confirm its SHA-256 checksum")

// Recovery writes binary data only for an explicit export. Status and confirmation
// return plain messages. The private age identity never enters this process.
func Recovery(action, checksum string, dst io.Writer) (string, error) {
	if err := Supported(); err != nil {
		return "", err
	}
	return production.recovery(action, checksum, dst)
}

func (l layout) recovery(action, checksum string, dst io.Writer) (string, error) {
	if err := l.directories(false); err != nil {
		return "", err
	}
	if err := private(l.database(), false); err != nil {
		return "", err
	}
	// Serialize export and confirmation so a failed transfer remains retryable.
	guard, err := waitLock(asCaller(context.Background(), exclusive), l.data)
	if err != nil {
		return "", err
	}
	defer guard.Close()
	s, err := inventory.Open(l.database(), action != "confirm")
	if err != nil {
		return "", err
	}
	defer s.Close()
	h, err := s.Server()
	if err != nil {
		return "", err
	}
	if err = l.verify(s, h); err != nil {
		return "", err
	}
	if h.Step == "complete" {
		if action != "status" {
			return "", errors.New("no recovery download pending")
		}
		if h.RecoveryDir != "" {
			return "Recovery exported to mounted storage.", nil
		}
		return "Recovery download confirmed.", nil
	}
	if h.Step != "awaiting_confirmation" || h.RecoveryDir != "" || len(h.Pending) == 0 {
		return "", errors.New("recovery setup incomplete; retry keelstead init")
	}
	switch action {
	case "status":
		return "Recovery pending for server " + h.ID + ". Download the export and confirm its SHA-256 checksum.", ErrPending
	case "export":
		_, err = io.Copy(dst, bytes.NewReader(h.Pending))
		return "", err
	case "confirm":
		digest := sha256.Sum256(h.Pending)
		got, err := hex.DecodeString(checksum)
		if err != nil || !bytes.Equal(digest[:], got) {
			return "", errors.New("checksum mismatch; keep the pending export and verify the downloaded file")
		}
		if err = s.ConfirmDownload(h); err != nil {
			return "", err
		}
		return "Recovery download confirmed. Pending export cleared.", nil
	default:
		return "", errors.New("unknown recovery action")
	}
}

// VerifyRecovery is read-only and works before the replacement is initialized.
func VerifyRecovery(path string, version int, in io.Reader) (int, error) {
	if err := private(path, false); err != nil {
		return 0, err
	}
	key, err := io.ReadAll(io.LimitReader(in, 33))
	defer clear(key)
	if err != nil || len(key) != 32 {
		return 0, errors.New("expected exactly 32 recovered key bytes on stdin")
	}
	db, err := inventory.Open(path, true)
	if err != nil {
		return 0, errors.New("cannot read recovery inventory")
	}
	defer db.Close()
	return db.VerifyKey(key, version)
}
