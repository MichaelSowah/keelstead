// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestCommandIsolation(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}}
	args := []string{"php", "artisan", "a b", "$(literal)"}
	for _, pg := range []bool{false, true} {
		opts := commandOptions(s, site.Environment{Postgres: pg}, args)
		if !slices.Equal(opts.Config.Entrypoint, args[:1]) || !slices.Equal(opts.Config.Cmd, args[1:]) {
			t.Fatal("rewrote command arguments")
		}
		h := opts.HostConfig
		if h.NetworkMode != "none" || len(h.PortBindings) != 0 || !h.ReadonlyRootfs || h.RestartPolicy.Name != "no" || h.Privileged {
			t.Fatal("unexpected one-off privileges")
		}
		if pg && (len(h.Mounts) != 1 || h.Mounts[0].Source != site.Socket || !h.Mounts[0].ReadOnly) || !pg && len(h.Mounts) != 0 {
			t.Fatal("unexpected database mount")
		}
	}
}

func TestSettingRedaction(t *testing.T) {
	var out bytes.Buffer
	w := logLines{out: &out, mask: []string{"synthetic-value", "x\ty"}}
	for _, b := range []string{"prefix synthetic-", "value\nx\ty\nvisible\n"} {
		if _, err := w.Write([]byte(b)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "[redacted]\n[redacted]\nvisible\n" {
		t.Fatal("unfiltered application output")
	}
}
