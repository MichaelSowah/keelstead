// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"errors"
	"os/exec"
	"syscall"
	"testing"
)

func TestDiskReserve(t *testing.T) {
	for _, tc := range []struct {
		size, free uint64
		same, ok   bool
	}{
		{10 << 30, 1 << 30, true, false}, {10 << 30, 1<<30 + 2, true, true},
		{100 << 30, 5<<30 + 1, true, false}, {100 << 30, 5<<30 + 1, false, true}, {0, 0, true, false},
	} {
		ctx := WithCapacityProbe(t.Context(), func(p string) (Capacity, error) {
			c := Capacity{1, tc.size, tc.free}
			if !tc.same && p == "output" {
				c.Device++
			}
			return c, nil
		})
		err := CheckSpace(ctx, SpaceNeed{"scratch", 1}, SpaceNeed{"output", 1})
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}
func TestSpaceDuringDumpStream(t *testing.T) {
	// Match pg_dump's stdout transport, with no live database dependency.
	var buf bytes.Buffer
	ctx := WithCapacityProbe(t.Context(), func(string) (Capacity, error) {
		return Capacity{1, 10 << 30, 1<<30 + 128<<10 - uint64(buf.Len())}, nil
	})
	cmd := exec.CommandContext(ctx, "head", "-c", "1048576", "/dev/zero")
	cmd.Stdout = GuardWrites(ctx, "dump", &buf)
	if cmd.Run() == nil || buf.Len() == 0 || buf.Len() > 128<<10 {
		t.Fatal("dump did not stop", buf.Len())
	}
	ctx = WithCapacityProbe(t.Context(), func(string) (Capacity, error) { return Capacity{1, 10 << 30, 9 << 30}, nil })
	if _, err := GuardWrites(ctx, "output", fullDisk{}).Write([]byte("data")); !errors.Is(err, ErrSpace) || !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }
