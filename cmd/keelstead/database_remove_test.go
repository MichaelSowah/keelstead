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
	"github.com/keelstead/keelstead/internal/site"
)

type removerCLI struct {
	plan    host.DatabaseRemoval
	removed *bool
}

func (m removerCLI) RemoveDatabase(_ context.Context, _, _, _ string, confirm func(host.DatabaseRemoval) error) (host.DatabaseRemoval, error) {
	if err := confirm(m.plan); err != nil {
		return m.plan, err
	}
	*m.removed = true
	return m.plan, nil
}

func TestDatabaseRemovePrompt(t *testing.T) {
	plan := host.DatabaseRemoval{Domain: "shop.test", Database: site.Database{Name: "analytics", Real: "analytics"}, Bytes: 8_400_000, Users: []string{"anna"}, Variables: []string{"ANALYTICS_DB_HOST"}}
	for _, line := range []string{"", "yes\n", "Analytics\n", "analytics", "analytics \n", "analytics\n"} {
		var shown, out strings.Builder
		removed := false
		code := removeDatabaseCommand("shop.test", "analytics", &out, io.Discard, removerCLI{plan, &removed}, func() (io.ReadWriteCloser, error) {
			if line == "" {
				return nil, errors.New("no terminal")
			}
			return purgeTTY{strings.NewReader(line), &shown}, nil
		})
		if good := line == "analytics\n"; removed != good || (code == 0) != good {
			t.Errorf("%q removed=%t code=%d", line, removed, code)
		}
		if line != "" {
			for _, want := range []string{"shop.test", "8.4 MB", "anna", "ANALYTICS_DB_HOST", "backup", "cannot be undone"} {
				if !strings.Contains(shown.String(), want) {
					t.Error("missing", want)
				}
			}
		}
	}
}
