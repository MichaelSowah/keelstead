// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Opt in because this writes a full-size static release to temporary storage.
func TestStaticRollbackBudget(t *testing.T) {
	if os.Getenv("KS_MEASURE_STATIC") != "1" {
		t.Skip("set KS_MEASURE_STATIC=1 to measure static previews")
	}
	for _, n := range []int{1, 50000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			m, _ := backupFixture(t)
			ctx := t.Context()
			s, e := m.Create(site.Spec{Domain: "sizing.test", Type: "static", Health: "/"})
			must(t, e)
			for i := int64(0); i < 2; i++ {
				src, e := filepath.EvalSymlinks(t.TempDir())
				must(t, e)
				must(t, os.WriteFile(src+"/index.html", []byte(fmt.Sprint(i)), 0600))
				if i == 0 {
					if n == 1 {
						must(t, os.Truncate(src+"/index.html", 1<<30))
					}
					for j := 1; j < n; j++ {
						must(t, os.WriteFile(fmt.Sprintf("%s/file-%05d.txt", src, j), []byte("x"), 0600))
					}
				}
				c, e := m.Prepare(ctx, s.Domain, "static", src, i, false)
				must(t, e)
				must(t, m.Activate(ctx, s.Domain, c.ID, "local", i))
			}
			for range 3 {
				start := time.Now()
				p, _, e := m.ManagementRollback(ctx, s.ID)
				t.Logf("files=%d elapsed=%v eligible=%t reason=%s err=%v", n, time.Since(start), p.Eligible, p.Refusal, e)
				if e != nil || !p.Eligible || p.TargetRevision != 1 {
					t.Fail()
				}
			}
		})
	}
}
