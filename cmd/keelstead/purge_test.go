// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"github.com/keelstead/keelstead/internal/host"
	"io"
	"strings"
	"testing"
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
