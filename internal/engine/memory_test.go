// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDesiredCapacity(t *testing.T) {
	info := func(n int) string { return fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\n", n*1024, n*1024) }
	// 256 reserve + 256 web + 512 worker + 256 draining + 128 migration
	// + 256 candidate + 256 missing scheduler + 256 additional worker.
	want := map[string]int64{"web": 256, "worker": 256, "candidate": 256, "scheduler": 256}
	live := map[string]int64{"web": 256, "worker": 512, "draining": 256, "migration": 128, "candidate": 256}
	if err := checkCapacity(info(2176), want, live, 256); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(checkCapacity(info(2175), want, live, 256), ErrOvercommit) {
		t.Fatal("missed one MiB excess")
	}
	if checkCapacity("MemTotal: 4194304 kB\nMemAvailable: 523264 kB", want, live, 256) == nil {
		t.Fatal("ignored available memory")
	}
}

func TestWorkerStartupReserve(t *testing.T) {
	var batch WorkerStarts
	batch.Record(256)
	batch.Record(256)
	const need = 256 + 2*256 + reserve
	if err := availableForStart(need, 256, batch.pending); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(availableForStart(need-1, 256, batch.pending), ErrInsufficientMemory) {
		t.Fatal("omitted a pending start")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(batch.Wait(ctx), context.Canceled) || batch.pending != 512 {
		t.Fatal("lost pending budget on cancellation")
	}
	batch.until = time.Now().Add(-time.Second)
	if err := batch.Wait(t.Context()); err != nil || batch.pending != 0 {
		t.Fatal(err, batch.pending)
	}
	if err := availableForStart(need-1, 256, batch.pending); err != nil {
		t.Fatal(err)
	}
}
