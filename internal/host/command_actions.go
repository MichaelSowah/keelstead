// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// commandsPlan shows a new set as the words that will run. The plan covers
// the set that it replaces, so nobody saves over an unseen one.
func (m SiteManager) commandsPlan(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	const invalid = agent.Refusal("invalid")
	if !s.Container() || in.CommandSet == nil {
		return p, invalid
	}
	if ready, err := db.CommandsReady(); err != nil {
		return p, err
	} else if !ready {
		return p, needs32(db)
	}
	list, err := in.CommandSet.List()
	if err != nil {
		return p, invalid
	}
	if in.CommandSet.Migration != nil {
		if err = commandTarget(db, s); err != nil {
			return p, err
		}
		p.Database = s.Database.Name
	}
	old, err := db.Commands(s.ID)
	if err != nil {
		return p, err
	}
	files, err := fileCommandsOf(db, s, old, *in.CommandSet)
	if err != nil {
		return p, folderRefusal(err)
	}
	p.Scope = s.EnvironmentName
	listFileCommands(&p, files)
	listCommands(&p, inventory.SavedCommands{Number: old.Number, Approved: old.Approved}, list, nil)
	p.Plan = planHash("commands/v1", b.Server, b.Inventory, s.ID, s.Revision, s.Database, old, in.CommandSet)
	// Not a part of the plan: it is a hint about another version.
	m.missing(ctx, s, append(files, list...), func(i int) { p.Commands[i].Missing = true })
	return p, nil
}

// fileCommandsOf returns the commands that create files as they are after a set
// is saved. That approves also the ones it does not name.
func fileCommandsOf(db *inventory.Store, s site.Site, old inventory.SavedCommands, set site.CommandSet) ([]site.NumberedCommand, error) {
	if set.Files == nil {
		return old.FileList()
	}
	list, err := set.FileList()
	if err == nil && len(list) > 0 {
		err = db.CanSaveFiles(s)
	}
	return list, err
}

func listFileCommands(p *management.DeploymentPlan, list []site.NumberedCommand) {
	for _, c := range list {
		p.Commands = append(p.Commands, management.PlannedCommand{Position: c.Number, File: true, Text: c.Text, Words: c.Words, Limit: c.Limit, Include: true})
	}
}

// missing reports the commands whose program the version online does not have.
// Nobody waits long for this hint.
func (m SiteManager) missing(ctx context.Context, s site.Site, list []site.NumberedCommand, report func(int)) {
	if s.Revision == 0 || s.Stopped || len(list) == 0 {
		return
	}
	select {
	case inspectionSlots <- struct{}{}:
		defer func() { <-inspectionSlots }()
	default:
		return
	}
	d, runner, err := m.runner()
	if err != nil {
		return
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	s.Candidate = s.Active
	known := map[string]bool{}
	for i, c := range list {
		program := c.Words[0]
		gone, ok := known[program]
		if !ok {
			gone = runner.CheckProgram(ctx, s, c.Words) == inventory.StepMissing
			known[program] = gone
		}
		if gone {
			report(i)
		}
	}
}

func (m SiteManager) saveCommands(ctx context.Context, r agent.Request) error {
	return m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		old, err := db.Commands(s.ID)
		if err != nil {
			return err
		}
		_, err = db.SaveCommands(s, *r.Selection.CommandSet, old.Number)
		return err
	})
}

// CommandSetPlan is what the terminal shows before it saves a set.
type CommandSetPlan struct {
	Domain   string
	Current  int64
	Commands []site.NumberedCommand
	// Files are the commands that create files, also when the set does not name
	// them.
	Files    []site.NumberedCommand
	Database string
	Token    string
}

func planCommandSet(db *inventory.Store, s site.Site, set site.CommandSet) (p CommandSetPlan, err error) {
	if !s.Container() {
		return p, errContainerOnly
	}
	if s.Recovery {
		return p, errors.New("finish the recovery of this site first")
	}
	if ready, e := db.CommandsReady(); e != nil {
		return p, e
	} else if !ready {
		return p, db.TooOld(site.CommandsUpgrade)
	}
	if p.Commands, err = set.List(); err != nil {
		return p, err
	}
	if set.Migration != nil {
		if e := commandTarget(db, s); e != nil {
			return p, fmt.Errorf("this site uses no database that Keelstead manages, so it cannot have a migration (%w)", e)
		}
		p.Database = s.Database.Name
	}
	old, err := db.Commands(s.ID)
	if err != nil {
		return p, err
	}
	if p.Files, err = fileCommandsOf(db, s, old, set); err != nil {
		return p, err
	}
	p.Domain, p.Current = s.Domain, old.Number
	p.Token = planHash("command-set/v1", s.ID, old.Number, set)
	return p, nil
}

// PreviewCommandSet shows a set for the terminal. Nothing is saved.
func (m SiteManager) PreviewCommandSet(domain string, set site.CommandSet) (p CommandSetPlan, err error) {
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		p, e = planCommandSet(db, s, set)
		return e
	})
	return
}

// SaveCommandSet saves the set of a preview. Root in a terminal approves it as
// the owner of the server, as with variables.
func (m SiteManager) SaveCommandSet(ctx context.Context, domain string, set site.CommandSet, token string) (number int64, err error) {
	err = m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		p, e := planCommandSet(db, s, set)
		if e != nil {
			return e
		}
		if p.Token != token {
			return errors.New("the commands changed since the preview; look at them again")
		}
		number, e = db.SaveCommands(s, set, p.Current)
		return e
	})
	return
}

// CommandSet returns the saved commands of a site.
func (m SiteManager) CommandSet(domain string) (set inventory.SavedCommands, err error) {
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		if !s.Container() {
			return errContainerOnly
		}
		if ready, e := db.CommandsReady(); e != nil {
			return e
		} else if !ready {
			return db.TooOld(site.CommandsUpgrade)
		}
		set, e = db.Commands(s.ID)
		return e
	})
	return
}

func (m SiteManager) ManagementCommands(ctx context.Context, id string) (out management.CommandState, err error) {
	out.Commands = []management.CommandLine{}
	var s site.Site
	var list, files []site.NumberedCommand
	takesFiles := false
	err = m.deploymentRead(ctx, id, func(db *inventory.Store, found site.Site) error {
		s = found
		if !s.Container() {
			return agent.Refusal("invalid")
		}
		ready, e := db.CommandsReady()
		if e != nil {
			return e
		}
		if !ready {
			out.Upgrade, e = db.NextStep()
			return e
		}
		set, e := db.Commands(s.ID)
		if e != nil {
			return e
		}
		out.Set, out.Approved, out.Saved = set.Number, set.Approved, utc(set.Saved)
		if commandTarget(db, s) == nil {
			out.Database = s.Database.Name
		}
		if out.CISkipped, e = db.CISkipped(s.Active.ID); e != nil {
			return e
		}
		if list, e = set.List(); e != nil {
			return e
		}
		if files, e = set.FileList(); e != nil {
			return e
		}
		takesFiles, e = db.TakesFiles(s)
		return e
	})
	if err != nil {
		return
	}
	all := append(files, list...)
	lines := make([]management.CommandLine, len(all))
	for i, c := range all {
		lines[i] = management.CommandLine{Text: c.Text, Words: c.Words, Limit: c.Limit}
	}
	m.missing(ctx, s, all, func(i int) { lines[i].Missing = true })
	if takesFiles {
		out.Files = append([]management.CommandLine{}, lines[:len(files)]...)
	}
	lines = lines[len(files):]
	if len(list) > 0 && isMigration(list[0]) {
		out.Migration, lines = &lines[0], lines[1:]
	}
	out.Commands = append(out.Commands, lines...)
	return
}

// utc writes a time of SQLite like every other time of the API.
func utc(text string) string {
	at, err := time.Parse(time.DateTime, text)
	if err != nil {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// maxOutputs bounds the text of all commands in one answer, as JSON.
const maxOutputs = 2 << 20

// ManagementCommandResults reads the commands of a request with their output,
// those that create files first.
func (m SiteManager) ManagementCommandResults(ctx context.Context, request string) (out []management.CommandResult, err error) {
	var v inventory.Version
	var list []site.NumberedCommand
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		runs, e := db.RequestFileRuns(request)
		if e != nil {
			return e
		}
		if out, e = fileResults(runs); e != nil {
			return e
		}
		if v, e = db.RequestVersion(request); e != nil || v.ID == "" {
			return e
		}
		set, e := db.CommandSet(v.SiteID, v.Set)
		if e == nil {
			list, e = set.List()
		}
		return e
	})
	if err != nil || v.ID == "" {
		return out, err
	}
	outputs := map[string]activity.Output{}
	// Without the text the results are still worth reading.
	_ = m.host.withActivity(func(a *activity.Store) error {
		for _, c := range v.Steps {
			if c.Job == "" {
				continue
			}
			if o, found, e := a.Output(c.Job, v.SiteID, time.Now()); e != nil {
				return e
			} else if found {
				outputs[c.Job] = o
			}
		}
		return nil
	})
	room := maxOutputs
	for _, step := range v.Steps {
		i := slices.IndexFunc(list, func(c site.NumberedCommand) bool { return c.Number == step.Number })
		if i < 0 {
			return nil, errors.New("a result has no command")
		}
		r := management.CommandResult{Position: step.Number, Migration: isMigration(list[i]), Text: list[i].Text, Words: list[i].Words,
			State: commandState(step.State), ExitCode: step.Exit, StartedAt: utc(step.Started), Duration: seconds(step.Started, step.Finished)}
		if o, ok := outputs[step.Job]; ok && step.Job != "" {
			r.Output, r.Cut = strings.ToValidUTF8(string(o.Body), "\uFFFD"), o.Cut
			size, _ := json.Marshal(r.Output)
			if len(size) > room {
				r.Output, r.Cut = "", true
			} else {
				room -= len(size)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// fileResults shows one run of a request: the last one that failed or goes on,
// otherwise the first. A request can start two versions, such as the new one and
// then the old one again.
func fileResults(runs []inventory.FileRun) (out []management.CommandResult, err error) {
	job := ""
	for _, r := range runs {
		if job == "" || r.State != inventory.StepOK && r.State != inventory.StepSkipped {
			job = r.Job
		}
	}
	for _, r := range runs {
		if r.Job != job {
			continue
		}
		words, err := site.CommandWords(r.Command)
		if err != nil {
			return nil, err
		}
		out = append(out, management.CommandResult{Position: r.Number, File: true, Text: r.Command, Words: words, State: commandState(r.State),
			ExitCode: r.Exit, StartedAt: utc(r.Started), Duration: seconds(r.Started, r.Finished), Output: r.Output, Cut: r.Cut})
	}
	return out, nil
}

// seconds is how long a command took, or nil before its end.
func seconds(started, finished string) *int64 {
	from, err := time.Parse(time.DateTime, started)
	if err != nil {
		return nil
	}
	to, err := time.Parse(time.DateTime, finished)
	if err != nil {
		return nil
	}
	n := int64(to.Sub(from) / time.Second)
	return &n
}

func commandState(step string) string {
	switch step {
	case inventory.StepPlanned:
		return "waiting"
	case inventory.StepStarted:
		return "running"
	case inventory.StepOK:
		return "done"
	case inventory.StepSkipped:
		return "skipped"
	}
	return inventory.StepCode(step)
}
