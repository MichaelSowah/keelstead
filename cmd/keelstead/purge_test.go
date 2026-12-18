// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
)

type purgeTTY struct {
	io.Reader
	io.Writer
}

func (purgeTTY) Close() error { return nil }
func TestPurgePrompt(t *testing.T) {
	var p host.PurgeCheck
	p.Preview.Domain = "old.test"
	p.Ciphertext = strings.Repeat("a", 64)
	for _, waive := range []bool{true, false} {
		p.State.Waived = waive
		second := p.Ciphertext
		if waive {
			second = "PURGE WITHOUT BACKUP"
		}
		good := "old.test\n" + second + "\n"
		for _, v := range []string{"", "yes\n", "other.test\n" + second + "\n", "OLD.test\n" + second + "\n", "old.test\n", "old.test\nyes\n", strings.TrimSuffix(good, "\n"), good} {
			err := purgePrompt(p, func() (io.ReadWriteCloser, error) { return purgeTTY{strings.NewReader(v), io.Discard}, nil })
			if (err == nil) != (v == good) {
				t.Fatal(v, err)
			}
		}
	}
	if purgePrompt(p, func() (io.ReadWriteCloser, error) { return nil, errors.New("no tty") }) == nil {
		t.Fatal("unattended")
	}
}

type abandonCLI struct {
	purgeCLI
	op string
}

func (m abandonCLI) AbandonPurge(_ context.Context, id string, approve func(inventory.PurgeState) error) error {
	return approve(inventory.PurgeState{ID: m.op, Target: id})
}

func TestPurgeAbandonPrompt(t *testing.T) {
	const target = "9e298a8b-b602-40c8-9341-917156dd981b"
	const op = "d1792784-a025-4cbd-8966-b4601b684cc3"
	for _, line := range []string{"", "yes\n", target + "\n", op, op + "\n"} {
		var out strings.Builder
		code := purgeCommand(t.Context(), []string{"purge", target, "--abandon"}, &out, io.Discard, abandonCLI{op: op}, func() (io.ReadWriteCloser, error) {
			if line == "" {
				return nil, errors.New("no terminal")
			}
			return purgeTTY{strings.NewReader(line), &out}, nil
		})
		if (code == 0) != (line == op+"\n") || line != "" && (!strings.Contains(out.String(), op) || !strings.Contains(out.String(), target)) {
			t.Fatal(line, code, out.String())
		}
	}
}
