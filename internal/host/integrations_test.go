// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func (d *stageDocker) Command(_ context.Context, s site.Site, env site.Environment, _ []string, _ io.Writer) (int, error) {
	d.last, d.command = s, s
	d.env = env
	return 0, nil
}

func TestIntegrationPolicyAcrossLaunchPaths(t *testing.T) {
	for _, kind := range []string{"php", "go", "docker"} {
		t.Run(kind, func(t *testing.T) {
			m, d, b := stagingFixture(t, kind, "runtime")
			ctx := t.Context()
			must(t, m.Authorize(stageTarget, stageRepo))
			for _, key := range []string{"APP_ENV", "PAYMENTS_ENABLED", "SMTP_HOST", "WEBHOOK_URL", "KEELSTEAD_QUEUE", "SCHEDULER_ENABLED"} {
				if _, err := m.ChangeSettings(stageTarget, map[string]site.Setting{"OTHER": {Value: "unused"}, key: {Value: "live", Secret: true}}); err == nil {
					t.Fatal("accepted", key)
				}
			}
			current, values, err := m.Settings(stageTarget)
			must(t, err)
			if len(values) != 0 || current.Config != 0 {
				t.Fatal("partial import")
			}
			verify := func() {
				t.Helper()
				if d.last.ID != current.ID || len(d.env.Values) != len(current.StagingControls()) {
					t.Fatal("wrong environment")
				}
				must(t, current.VerifyIntegrations(d.env.Values))
			}
			_, err = m.Run(ctx, stageTarget, RunOptions{Args: []string{"check"}, Image: sourceImage}, io.Discard)
			must(t, err)
			verify()
			first, err := m.LaunchStaging(ctx, stageSource, stageTarget, b.ID)
			must(t, err)
			verify()
			must(t, m.Activate(ctx, stageTarget, first.ID, "local", 0))
			g, err := m.BindCI(stageTarget, "local", "test")
			must(t, err)
			_, err = m.DeployCI(ctx, g, sourceImage[:len(sourceImage)-1]+"b", 1)
			must(t, err)
			verify()
			must(t, m.Rollback(ctx, stageTarget, 2))
			verify()
			must(t, m.Lifecycle(ctx, stageTarget, "restart", 3))
			verify()
			_, err = m.Run(ctx, stageSource, RunOptions{Args: []string{"check"}}, io.Discard)
			must(t, err)
			if !slices.Equal(d.env.Values, []string{"LIVE_ONLY=production-test"}) {
				t.Fatal("production settings changed")
			}
		})
	}
}
