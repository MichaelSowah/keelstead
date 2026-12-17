// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
)

const rescue = "rescue.test"

func setupRescue(t *testing.T, m SiteManager) {
	t.Helper()
	_, err := m.Create(site.Spec{Domain: rescue, Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Authorize(rescue, stageRepo))
	for i, image := range []string{sourceImage, stageRepo + "@sha256:" + strings.Repeat("d", 64)} {
		c, e := m.Launch(t.Context(), rescue, image, int64(i))
		must(t, e)
		must(t, m.Activate(t.Context(), rescue, c.ID, "local", int64(i)))
	}
}

// Pause immediately on each side of the decision with the receipt published.
// Wait until the rollback has actually signalled or observed protection.
func TestSafetyDirectRollback(t *testing.T) {
	for _, before := range []bool{true, false} {
		phase := "promotion intent committed"
		if before {
			phase = "promotion backup verified"
		}
		t.Run(phase, func(t *testing.T) {
			m, _, req := promotionFixture(t, "docker", "")
			setupRescue(t, m)
			req = previewPromotion(t, m, req)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			ctx = withPromotionOwner(ctx)
			ready, release := make(chan struct{}), make(chan struct{})
			promotion := make(chan error, 1)
			go func() {
				progress := agent.WithProgress(ctx, func(reason string) {
					if reason == phase {
						close(ready)
						select {
						case <-release:
						case <-ctx.Done():
						}
					}
				})
				_, err := m.Promote(progress, req, io.Discard)
				promotion <- err
			}()
			select {
			case <-ready:
			case err := <-promotion:
				t.Fatal("missed cutoff", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if m.Rollback(t.Context(), rescue, 3) == nil {
				t.Fatal("accepted stale rollback")
			}
			owner := ctx.Value(captureKey{}).(*captureOwner)
			flag := func() byte {
				var b [1]byte
				_, err := owner.file.ReadAt(b[:], 0)
				must(t, err)
				return b[0]
			}
			if flag() != 0 {
				t.Fatal("ineligible rollback interrupted promotion")
			}
			rollback := make(chan error, 1)
			observed := make(chan string, 1)
			report := WithWaitReporter(t.Context(), func(reason string) error {
				if reason != "" && reason != "admission" {
					select {
					case observed <- reason:
					default:
					}
				}
				return nil
			})
			go func() { rollback <- m.Rollback(report, rescue, 2) }()
			select {
			case reason := <-observed:
				if (reason == "promotion safety backup") != before {
					t.Fatal(reason)
				}
			case err := <-rollback:
				t.Fatal("rollback did not wait", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			for before && flag() == 0 {
				must(t, ctx.Err())
				time.Sleep(time.Millisecond)
			}
			if !before && flag() != 0 {
				t.Fatal("protected intent interrupted")
			}
			close(release)
			err := <-promotion
			if before {
				if !errors.Is(err, errPromotionCancelled) {
					t.Fatal(err)
				}
			} else {
				must(t, err)
			}
			must(t, <-rollback)
			s, err := m.recorded(stageSource)
			must(t, err)
			if s.Candidate.Open() || before && s.Revision != 1 || !before && s.Revision != 2 {
				t.Fatal(s.Revision)
			}
			history, err := m.BackupHistory()
			must(t, err)
			if len(history) != 1 || history[0].State != "complete" {
				t.Fatal(history)
			}
			_, err = m.VerifyBackup(history[0].Archive)
			must(t, err)
		})
	}
}
