// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// Keep the large fixture out of the normal suite.
func TestHistoryMeasurement(t *testing.T) {
	if os.Getenv("KS_MEASURE_HISTORY") != "1" {
		t.Skip("set KS_MEASURE_HISTORY=1")
	}
	l, _, r := historyLab(t)
	seed(t, l, 300, "queued")
	seed(t, l, 300, Review)
	ids := seed(t, l, 99400, Success)
	for _, view := range []string{"all", "active", "review", "finished"} {
		for _, size := range []int{25, 100} {
			r.View = fmt.Sprintf("%s/%d", view, size)
			r.Cursor = ""
			for n := 1; n <= 2; n++ {
				var total time.Duration
				for i := 0; i < 10; i++ {
					start := time.Now()
					p := page(t, l, r)
					total += time.Since(start)
					if len(p.Items) != size || p.NextCursor == "" {
						t.Fatal("short page")
					}
				}
				t.Logf("%s page %d mean %v", r.View, n, total/10)
				if n == 1 {
					r.Cursor = page(t, l, r).NextCursor
				}
			}
		}
	}
	r.View = "finished/100"
	r.Cursor = ""
	stop := make(chan struct{})
	done := make(chan int, 1)
	var slowest time.Duration
	go func() {
		count := 0
		for {
			select {
			case <-stop:
				done <- count
				return
			default:
			}
			writeStart := time.Now()
			if _, err := l.s.db.Exec("UPDATE requests SET step=? WHERE id=?", fmt.Sprint(count), ids[0]); err != nil {
				t.Error(err)
				done <- count
				return
			}
			slowest = max(slowest, time.Since(writeStart))
			count++
			time.Sleep(time.Millisecond)
		}
	}()
	before := l.s.db.Stats()
	start := time.Now()
	for i := 0; i < 50; i++ {
		page(t, l, r)
	}
	close(stop)
	count := <-done
	t.Logf("longest write including connection wait and commit %v", slowest)
	end := l.s.db.Stats()
	t.Logf("50 reads in %v, concurrent writes %d, pool waits %d, total pool wait %v", time.Since(start), count, end.WaitCount-before.WaitCount, end.WaitDuration-before.WaitDuration)
	if count == 0 {
		t.Fatal("no queue progress")
	}
}
