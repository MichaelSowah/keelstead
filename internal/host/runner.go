// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// commandRunner starts, stops and finds the commands of a site. Every use has
// an open record with the ID of the run before it calls StartCommand.
type commandRunner interface {
	CheckProgram(context.Context, site.Site, []string) string
	StartCommand(context.Context, site.Site, site.Environment, engine.CommandRun) error
	InspectCommand(context.Context, site.Site, engine.CommandRun) (engine.CommandResult, error)
	WaitCommand(context.Context, site.Site, engine.CommandRun) (engine.CommandResult, error)
	StopCommand(context.Context, site.Site, engine.CommandRun) (engine.CommandResult, error)
	CommandOutput(context.Context, site.Site, engine.CommandRun, []string) (string, bool, error)
	RemoveCommand(context.Context, site.Site, engine.CommandRun) error
	commandFinder
}

type commandFinder interface {
	LeftCommands(context.Context, string) ([]engine.LeftCommand, error)
	EndCommand(context.Context, engine.LeftCommand) error
}

var _ commandRunner = (*engine.Docker)(nil)

// sweepCommands ends the commands that nobody waits for: a killed program can
// leave one behind, and an older inventory from a backup does not know it. The
// one that has an open record belongs to the part that wrote the record. The
// records are read after the containers, because a record comes first.
func (m SiteManager) sweepCommands(ctx context.Context, db *inventory.Store, h inventory.Server, d candidateEngine, busy func(string) bool) error {
	finder, ok := d.(commandFinder)
	if !ok {
		return nil
	}
	left, err := finder.LeftCommands(ctx, h.ID)
	if err != nil || len(left) == 0 {
		return err
	}
	open, err := db.OpenCommands()
	if err != nil {
		return err
	}
	runs, err := m.recordedRuns()
	if err != nil {
		return err
	}
	for _, r := range runs {
		open[r.ID] = true
	}
	for _, l := range left {
		if !open[l.ID] && !busy(l.SiteID) {
			err = errors.Join(err, finder.EndCommand(ctx, l))
		}
	}
	return err
}

// recordedRuns lists the cron runs that have not ended.
func (m SiteManager) recordedRuns() (runs []activity.Run, err error) {
	if _, err = os.Lstat(m.host.activity()); err == nil {
		err = m.host.withActivity(func(s *activity.Store) (e error) {
			runs, e = s.OpenRuns()
			return
		})
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return
}
