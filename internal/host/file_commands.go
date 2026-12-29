// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// filesUse marks the containers of commands that create files.
const filesUse = "files"

// fileRun is one run of the commands that create files. The folders of the
// version in site.Candidate exist and are on its saved list, and nothing of it
// has started.
type fileRun struct {
	site site.Site
	env  site.Environment
	// job is open in the journal for as long as the commands run: the start of
	// the version, or a job of its own if that start is not a job.
	job string
	// commands have their words and their limits. The context ends after all
	// limits together.
	commands []site.NumberedCommand
}

// createFiles runs the commands that create files, as they were saved with the
// version. An error stops the start, and the folders are made anew next time.
func (m SiteManager) createFiles(ctx context.Context, db *inventory.Store, s site.Site, env site.Environment) (err error) {
	run := fileRun{site: s, env: env, job: s.Candidate.ID}
	if run.commands, err = s.Candidate.Tree.FileCommands(); err != nil || len(run.commands) == 0 {
		return err
	}
	starts := s.Candidate.Step == "creating"
	if !starts {
		if run.job, err = db.BeginFiles(s); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.Candidate.Tree.CommandTime())
	defer cancel()
	err = m.runFiles(ctx, db, run)
	if !starts {
		if e := db.EndFiles(run.job, err == nil); e != nil {
			return fmt.Errorf("the result of the commands was not saved: %w", errors.Join(errNotRun, e, err))
		}
	}
	return err
}

func (m SiteManager) runFiles(ctx context.Context, db *inventory.Store, run fileRun) error {
	d, runner, err := m.runner()
	if err != nil {
		return err
	}
	defer d.Close()
	if err = db.PlanFileRuns(run.site.ID, run.job, run.site.Candidate.Tree.Key, run.commands); err != nil {
		return err
	}
	for _, c := range run.commands {
		if err = createFile(ctx, db, runner, run, c); err != nil {
			return err
		}
	}
	return nil
}

// createFile runs one of them as a migration runs: without a network, and with
// the sockets of the databases. It gets the variables of the web container and
// not the owner of the tables, because it must not change data.
func createFile(ctx context.Context, db *inventory.Store, d commandRunner, run fileRun, c site.NumberedCommand) error {
	id, err := db.BeginFileRun(run.job, c.Number)
	if err != nil {
		return err
	}
	r := engine.CommandRun{ID: id, Use: filesUse, Args: c.Words, Limit: c.Duration()}
	end, state := engine.CommandResult{Code: -1}, inventory.StepMissing
	start := d.StartCommand(ctx, run.site, run.env, r)
	// A start that was given up must still clear up and write its end.
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if !errors.Is(start, engine.ErrProgramMissing) {
		end, err = d.WaitCommand(ctx, run.site, r)
		switch {
		case err != nil:
			// Unlike a command of a deployment, nobody waits for it later.
			state, end.Code = inventory.StepUnknown, -1
			_, stop := d.StopCommand(clean, run.site, r)
			err = errors.Join(err, stop)
		case end.State == engine.CommandMissing && start == nil:
			state = inventory.StepUnknown
		case end.State == engine.CommandDone && end.TimedOut:
			state = inventory.StepTimedOut
		case end.State == engine.CommandDone && end.Code == 0:
			state = inventory.StepOK
		default:
			state = inventory.StepFailed
		}
	}
	// Losing the text must not change what is recorded about the command.
	text, cut, _ := d.CommandOutput(clean, run.site, r, run.env.Mask)
	if e := db.FinishFileRun(id, state, end.Status(), text, cut); e != nil {
		return errors.Join(err, e)
	}
	_ = d.RemoveCommand(clean, run.site, r) // What stays has no open record and is swept.
	if state == inventory.StepOK {
		return nil
	}
	if state == inventory.StepUnknown || start != nil && state != inventory.StepMissing && end.State != engine.CommandDone {
		err = errors.Join(errNotRun, err)
	}
	return errors.Join(fmt.Errorf("%w (command %d: %s)", site.FilesCommand, c.Number, state), start, err)
}

// errNotRun is beside the refusal if it was not the command that failed.
var errNotRun = errors.New("Docker did not run it to its end")

func (m SiteManager) endFileCommands(ctx context.Context, s site.Site) error {
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	return endFileCommands(ctx, d, s)
}

// endFileCommands ends those of a site that a stopped program left. The caller
// is the only writer of the site, so nobody waits for them.
func endFileCommands(ctx context.Context, d candidateEngine, s site.Site) error {
	finder, ok := d.(commandFinder)
	if !ok || !s.Candidate.FromFiles() {
		return nil
	}
	left, err := finder.LeftCommands(ctx, s.ServerID)
	for _, l := range left {
		if l.SiteID == s.ID && l.Use == filesUse {
			err = errors.Join(err, finder.EndCommand(ctx, l))
		}
	}
	return err
}
