// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package host initializes and verifies Keelstead's local state.
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/vault"
)

type Options struct{ Recipient, RecoveryDir string }
type Result struct {
	ID, Export string
	Existing   bool
	Pending    bool
}

func Init(o Options) (Result, error) {
	if err := Supported(); err != nil {
		return Result{}, err
	}
	return production.initialize(o, checkDestination)
}

func (o Options) validate(check func(string) error) error {
	if o.Recipient == "" {
		return errors.New("first initialization needs --recipient with an off-host age public key")
	}
	if _, err := vault.Recipient(o.Recipient); err != nil {
		return err
	}
	if o.RecoveryDir != "" {
		return check(o.RecoveryDir)
	}
	return nil
}

func (l layout) start(o Options) error {
	for _, path := range []string{l.keyPath(1), l.keyPath(2), l.settings()} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("host files exist without inventory; restore the original inventory before retrying")
		}
	}
	return publish(l.database(), func(path string) error {
		s, err := inventory.Open(path, false)
		if err != nil {
			return err
		}
		defer s.Close()
		return s.Create(platform, o.Recipient, o.RecoveryDir)
	})
}

func config(id string, version int) []byte {
	return fmt.Appendf(nil, "server_id: %s\nkey_version: %d\n", id, version)
}

func (l layout) initialize(o Options, check func(string) error) (Result, error) {
	var result Result
	_, statErr := os.Lstat(l.database())
	firstRun := errors.Is(statErr, os.ErrNotExist)
	if firstRun {
		if err := o.validate(check); err != nil {
			return result, err
		}
	}
	if err := l.directories(true); err != nil {
		return result, err
	}
	guard, err := waitLock(asCaller(context.Background(), exclusive), l.data)
	if err != nil {
		return result, err
	}
	defer guard.Close()
	fresh := false
	if err = private(l.database(), false); errors.Is(err, os.ErrNotExist) {
		if !firstRun {
			return result, errors.New("inventory disappeared during initialization")
		}
		if err = l.start(o); err != nil {
			return result, err
		}
		fresh = true
	} else if err != nil {
		return result, err
	}
	s, err := inventory.Open(l.database(), false)
	if err != nil {
		return result, err
	}
	defer s.Close()
	h, err := s.Server()
	if err != nil {
		return result, err
	}
	result.ID = h.ID
	if (o.Recipient != "" && o.Recipient != h.Recipient) || (o.RecoveryDir != "" && o.RecoveryDir != h.RecoveryDir) {
		return result, errors.New("recovery settings differ from the original initialization; refusing to change them")
	}
	if h.Step == "complete" || h.Step == "awaiting_confirmation" {
		result.Existing = true
		result.Pending = h.Step == "awaiting_confirmation"
		return result, l.verify(s, h)
	}
	result.Export, err = l.finish(s, h, fresh, check)
	result.Pending = err == nil && h.RecoveryDir == ""
	return result, err
}

// finish runs under the host lock. Only the planned step may create a key.
// After staging, every retry must publish the exact bytes from the journal.
func (l layout) finish(s *inventory.Store, h inventory.Server, fresh bool, check func(string) error) (string, error) {
	if h.Step != "planned" && h.Step != "exporting" {
		return "", errors.New("unknown initialization step")
	}
	if !fresh {
		if err := (Options{h.Recipient, h.RecoveryDir}).validate(check); err != nil {
			return "", err
		}
		if err := s.Retry(h.Job); err != nil {
			return "", err
		}
	}
	if err := ensure(l.settings(), config(h.ID, l.keyVersion())); err != nil {
		return "", err
	}
	if h.Step == "planned" {
		if err := l.stage(s, h); err != nil {
			return "", err
		}
		var err error
		h, err = s.Server()
		if err != nil {
			return "", err
		}
	}
	if err := l.verify(s, h); err != nil {
		return "", err
	}
	if len(h.Pending) == 0 {
		return "", errors.New("missing encrypted recovery export")
	}
	if h.RecoveryDir == "" {
		return "", s.WaitForDownload(h)
	}
	// Recheck the mount after staging in case storage went offline.
	if err := check(h.RecoveryDir); err != nil {
		return "", err
	}
	path := filepath.Join(h.RecoveryDir, fmt.Sprintf("keelstead-%s-v%d.age", h.ID, l.keyVersion()))
	if err := ensure(path, h.Pending); err != nil {
		return "", err
	}
	if err := match(path, h.Pending); err != nil {
		return "", err
	}
	return path, s.Complete(h)
}

func (l layout) stage(s *inventory.Store, h inventory.Server) error {
	if err := private(l.key(), false); errors.Is(err, os.ErrNotExist) {
		if err = writeNew(l.key(), vault.Generate()); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	key, err := os.ReadFile(l.key())
	if err != nil {
		return err
	}
	proof, err := vault.SealVersion(key, inventory.Proof(h.ID), []byte(h.ID), l.keyVersion())
	if err != nil {
		return err
	}
	recipient, err := vault.Recipient(h.Recipient)
	if err != nil {
		return err
	}
	export, err := vault.Export(key, recipient)
	if err != nil {
		return err
	}
	return s.Stage(h, proof, export)
}

func (l layout) verify(s *inventory.Store, h inventory.Server) error {
	if h.OS != platform || h.Architecture != runtime.GOARCH {
		return errors.New("host platform differs from inventory")
	}
	v, err := s.KeyVersion()
	if err != nil {
		return err
	}
	if err := match(l.settings(), config(h.ID, v)); err != nil {
		return err
	}
	if err := private(l.key(), false); err != nil {
		return fmt.Errorf("check or recover key-v%d: %w", v, err)
	}
	key, err := os.ReadFile(l.key())
	if err != nil {
		return err
	}
	value, err := s.Secret(key, inventory.Proof(h.ID))
	if err != nil || string(value) != h.ID {
		return errors.New("cannot verify host key against inventory; recover the matching key")
	}
	return nil
}

func NeedsRecovery() bool {
	_, err := os.Lstat(production.database())
	return errors.Is(err, os.ErrNotExist)
}
