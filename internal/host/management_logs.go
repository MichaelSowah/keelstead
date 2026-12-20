// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// logBudget bounds the whole read, including the Docker scan of the window.
var logBudget = 5 * time.Second

type logPager interface {
	LogPage(ctx context.Context, s site.Site, since, until time.Time, limit, budget int, mask []string) ([]engine.LogLine, bool, error)
}

// ManagementLogs reads the active container's stdout and stderr, redacted
// like keelstead site logs, with the site's secret values masked.
func (m SiteManager) ManagementLogs(ctx context.Context, id string, since, until time.Time, limit int) (out management.LogPage, before time.Time, err error) {
	out.Lines = []management.LogLine{}
	if limit < 1 || limit > site.MaxTail || !since.Before(until) {
		return out, before, errors.New("invalid log window")
	}
	var s site.Site
	var env site.Environment
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		if s, e = db.ActiveEnvironment(ctx, id); e != nil {
			return e
		}
		if s.ServerID != h.ID {
			return site.ErrMissing
		}
		if s.Direct() || s.Revision == 0 {
			return nil
		}
		s.Candidate = s.Active
		env, e = m.environment(db, s, s.Candidate.Config)
		return e
	})
	switch {
	case err != nil:
		return out, before, err
	case s.Direct():
		out.Status = "container_only"
		return out, before, nil
	case s.Revision == 0:
		out.Status = "not_deployed"
		return out, before, nil
	}
	docker, err := m.connect()
	if err != nil {
		return out, before, err
	}
	defer docker.Close()
	pager, ok := docker.(logPager)
	if !ok {
		return out, before, errors.New("log pages unsupported")
	}
	ctx, cancel := context.WithTimeout(ctx, logBudget)
	defer cancel()
	live, err := docker.Inspect(ctx, s)
	if err != nil {
		return out, before, err
	}
	if live.State == "missing" {
		out.Status = "missing"
		return out, before, nil
	}
	lines, more, err := pager.LogPage(ctx, s, since, until, limit, management.LogBytes, env.Mask)
	if err != nil {
		return out, before, err
	}
	out.Status = "ok"
	for _, l := range lines {
		stream := "out"
		if l.Stderr {
			stream = "err"
		}
		out.Lines = append(out.Lines, management.LogLine{Time: l.Time.Format(time.RFC3339Nano), Stream: stream, Text: l.Text})
	}
	if more && len(lines) > 0 {
		before = lines[0].Time
	}
	out.Truncated = more && len(lines) < limit
	return out, before, nil
}
