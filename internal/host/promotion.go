// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

type PromotionRequest struct {
	Stage, Production, Baseline, Upstream string
	StageRevision                         int64
	Confirm, Schema, Version              string
	Commands                              [][]string
}

type PromotionPlan struct {
	Production, Stage site.Site
	Target            site.Candidate
	Migrations        inventory.MigrationPlan
	Processes         []site.Process
	Confirmation      string
	// Served counts files that visitors receive without the application.
	Served static.Served `json:",omitzero"`
	// Removed counts the production files that the tested release lacks.
	Removed *management.Served `json:",omitempty"`
	// Commands are the saved ones of production, which run in this promotion.
	Commands management.CommandReview `json:",omitzero"`
	// Files are the saved folders and file commands of production.
	Files nextSettings `json:",omitzero"`
}

// Promote previews when Confirm is empty. Each invocation independently
// reloads the two environments after acquiring the host writer. No lock gap
// separates the final check, backup, migrations and verified traffic switch.
func (m SiteManager) Promote(ctx context.Context, o PromotionRequest, out io.Writer) (plan PromotionPlan, err error) {
	o.Stage, err = site.Domain(o.Stage)
	if err != nil {
		return
	}
	if o.Confirm != "" {
		ctx = withPromotionOwner(ctx)
	}
	err = m.updateSite(targets(ctx, o.Stage), o.Production, false, func(db *inventory.Store, prod site.Site) error {
		e := m.preparePromotion(ctx, db, prod, o, &plan)
		if e != nil {
			return e
		}
		var docker candidateEngine
		if !prod.Direct() {
			if e = m.requireServices(); e != nil {
				return e
			}
			docker, e = m.connect()
			if e != nil {
				return e
			}
			defer docker.Close()
			if e = checkNewRelease(ctx, db, docker, prod); e != nil {
				return e
			}
		}
		if e = m.checkPair(ctx, db, plan, docker); e != nil {
			return e
		}
		if o.Confirm == "" {
			return nil
		}
		return m.applyPromotion(ctx, db, plan, o, docker, out)
	})
	return
}

func (p *PromotionPlan) selectRelease(db *inventory.Store, upstream string) error {
	prod, st := p.Production, p.Stage
	if prod.Type != "proxy" && upstream != "" {
		return errors.New("only proxy promotion accepts an upstream")
	}
	switch prod.Type {
	case "proxy":
		if upstream == "" {
			return errors.New("specify an approved production upstream")
		}
		origin, err := db.Approved(prod, upstream)
		if err != nil {
			return err
		}
		if origin.URL == st.Active.Origin.URL || origin.Address == st.Active.Origin.Address {
			return errors.New("cannot promote a test upstream")
		}
		// Production sends the name that staging tested.
		next := site.Candidate{Host: st.Active.Host}
		if next.Host == "" {
			if next.Host, err = forwardHost(db, prod, origin); err != nil {
				return err
			}
		}
		p.Target = next.Forwards(origin, st.Health)
	case "static":
		p.Target = site.Candidate{Digest: st.Active.Digest, IndexHash: st.Active.IndexHash, Static: st.Active.Static}
	default:
		if !prod.Container() || prod.Repository != st.Repository || prod.Allows(st.Active.Image) != nil {
			return errors.New("unapproved staged release")
		}
		p.Target = site.Candidate{Image: st.Active.Image, ReleaseID: st.Active.ReleaseID, Runtime: st.Active.Runtime}
	}
	// Production receives the folder and files that staging tested.
	p.Target.Folder, p.Target.Files, p.Target.Tree = st.Active.Folder, st.Active.Files, st.Active.Tree.Choice()
	if start := p.Target.Tree.Start; prod.Managed || p.Target.Listed() {
		next, err := db.NextRelease(prod, site.Release{Image: p.Target.Image})
		if err != nil {
			return err
		}
		if !prod.Managed {
			next.Tree.Folders = site.EncodeFolders(nil)
		}
		// Production keeps its own folders, as below.
		p.Target.Tree = next.Tree
		p.Target.Tree.Start = start
		if len(p.Migrations.Pending) > 0 && prod.StopsFirst(p.Target) {
			return errors.Join(errStopsFirst, errors.New("a migration cannot run beside the version online of a site with kept folders; save it as a command of the site instead"))
		}
	} else if p.Target.FromFiles() {
		// The folders and commands are those that production saved.
		var err error
		if p.Files, err = nextFiles(db, prod); err != nil {
			return err
		}
		// The start command goes with the files that staging tested with it.
		start := p.Target.Tree.Start
		p.Target.Tree = p.Files.of(p.Target.Tree)
		p.Target.Tree.Start = start
	}
	// The port and health path that staging tested go with it. The same image
	// on another port is something else to put online.
	if st.Port != prod.Port || st.Health != prod.Health {
		p.Target.Serving = site.Serving{Port: st.Port, Health: st.Health}
	}
	if p.Target.SameRelease(prod.Active) && !prod.Moves(p.Target.Serving) {
		return errSameRelease
	}
	if err := checkServingChoice(db, prod, p.Target.Serving); err != nil {
		return err
	}
	return checkFolderChoice(db, prod, p.Target)
}

func (p PromotionPlan) validateCommands(l layout, o PromotionRequest) error {
	if p.Production.Direct() {
		if o.Schema != "" || len(o.Commands) != 0 {
			return errors.New("direct routes do not accept migrations")
		}
		return nil
	}
	if len(p.Migrations.Pending) == 0 {
		if o.Schema != "unchanged" || len(o.Commands) != 0 {
			return errors.New("no pending migrations; confirm --schema=unchanged without commands")
		}
		return nil
	}
	if o.Schema != "expand" {
		return errors.New("pending migrations require --schema=expand and compatibility with the current release")
	}
	key, err := os.ReadFile(l.key())
	if err != nil {
		return err
	}
	return p.Migrations.MatchCommands(key, o.Commands)
}

// Check both the persisted Caddy targets and live responses. The production
// release has to remain available for rollback after an additive migration.
func (m SiteManager) checkPair(ctx context.Context, db *inventory.Store, p PromotionPlan, d candidateEngine) error {
	routes, _, err := renderChange(db, p.Production)
	if err != nil {
		return err
	}
	for _, s := range []site.Site{p.Stage, p.Production} {
		if err = m.router.Check(ctx, routes, s); err != nil {
			return fmt.Errorf("check %s route: %w", s.Domain, err)
		}
		if s.Direct() {
			err = m.checkArtifact(ctx, db, s, s.Active)
		} else {
			if yields(s) {
				continue // It stopped for the version that is checked below.
			}
			s.Candidate = s.Active
			err = checkReady(ctx, d, s)
		}
		if err != nil {
			return fmt.Errorf("check %s release: %w", s.Domain, err)
		}
		if err = m.router.Verify(ctx, s); err != nil {
			return fmt.Errorf("check %s HTTPS: %w", s.Domain, err)
		}
	}
	if p.Production.Type == "proxy" {
		return m.checkOrigin(ctx, db, p.Production, p.Target)
	}
	return ctx.Err()
}

func (m SiteManager) applyPromotion(ctx context.Context, db *inventory.Store, p PromotionPlan, o PromotionRequest, d candidateEngine, out io.Writer) (err error) {
	prod, stage := p.Production, p.Stage
	h, err := db.Server()
	if err != nil {
		return err
	}
	receipt, err := m.safetyBackup(ctx, db, h, p, o.Version, out)
	if err != nil {
		return err
	}
	if err := agent.Waiting(ctx, "promotion intent committed"); err != nil {
		return err
	}
	if err = m.pauseCron(ctx, db, prod); err != nil {
		return err
	}
	for i, change := range p.Migrations.Pending {
		opt := RunOptions{Migration: true, BackupConfirmed: true, MigrationID: change.Name, Image: stage.Active.Image, Folder: &change.Folder, Args: o.Commands[i], version: &p.Target}
		code, e := m.runLocked(ctx, db, prod, opt, io.Discard)
		if e != nil {
			return fmt.Errorf("migration %s: %w", change.Name, e)
		}
		if code != 0 {
			return fmt.Errorf("migration %s exited with status %d; inspect application state", change.Name, code)
		}
		fmt.Fprintln(out, "Applied migration:", change.Name)
	}
	if len(p.Migrations.Pending) > 0 {
		current, e := db.ReconcileMigrations(prod, stage)
		if e != nil {
			return e
		}
		if len(current.Pending) != 0 {
			return errors.New("migration history incomplete")
		}
	}
	first := prod.StopsFirst(p.Target)
	var commands *versionRun
	if !first {
		if commands, err = m.promoteMigration(ctx, db, p, d); err != nil {
			return err
		}
	}
	if commands != nil {
		// Whatever stops the promotion from here on, no other command of this
		// version ever starts.
		defer func() {
			if err != nil {
				err = errors.Join(err, db.SkipRest(commands.version))
			}
		}()
	}
	unlimited := ctx // Saved commands have their own limits.
	ctx, cancel := context.WithTimeout(ctx, 7*time.Minute+p.Target.Tree.CommandTime()+prod.MoreTime())
	defer cancel()
	if stage.Bundle(stage.Active) != "" {
		if err = m.copySnapshot(ctx, stage, prod); err != nil {
			return err
		}
	}
	binding := inventory.Promotion{Stage: stage, BackupID: receipt.ID, Confirmation: p.Confirmation, Schema: o.Schema}
	prod.Candidate, err = db.BeginPromotion(prod, p.Target, binding)
	if err != nil {
		return savedRefusal(err)
	}
	if !prod.Direct() {
		prod.Candidate, err = m.launch(ctx, db, d, prod, stage.Active.Runtime)
		if err != nil {
			return err
		}
		// Whatever ends the promotion from here on brings the version online back.
		defer func() {
			err = m.settleFirst(db, d, prod, err)
		}()
		if prod.Candidate.ReleaseID != stage.Active.ReleaseID || !prod.Candidate.SameCode(stage.Active) || prod.Candidate.Runtime != stage.Active.Runtime {
			return errors.Join(errors.New("production runtime differs from the staged release"), m.removeCandidate(db, d, prod, "failed"))
		}
	}
	p.Production.Candidate = prod.Candidate
	if err = m.checkPair(ctx, db, p, d); err == nil {
		if prod.Direct() {
			err = m.checkArtifact(ctx, db, prod, prod.Candidate)
		} else {
			err = checkReady(ctx, d, prod)
		}
	}
	if err != nil && commands != nil {
		// Without its deploy commands this release can never go online.
		return errors.Join(err, m.removeCandidate(db, d, prod, "failed"))
	}
	if commands != nil {
		if err = commands.promoted(unlimited, d, prod); err != nil {
			return err
		}
		ctx, cancel = context.WithTimeout(unlimited, 7*time.Minute+prod.MoreTime())
		defer cancel()
	}
	if err == nil && first && p.Commands.Set > 0 {
		// All of them run now: the version online has stopped by itself.
		set, e := db.Commands(prod.ID)
		if e != nil {
			return e
		}
		if err = m.deployCommands(unlimited, db, prod, set, nil, nil); err != nil {
			return err
		}
		ctx, cancel = context.WithTimeout(unlimited, 7*time.Minute+prod.MoreTime())
		defer cancel()
	}
	if err == nil {
		err = m.publish(ctx, db, prod, prod.Mode, "site.promote", d)
	}
	if err != nil {
		return fmt.Errorf("inspect site status and run site reconcile before retrying promotion: %w", err)
	}
	return nil
}

var errSameRelease = errors.New("production already serves this release")

// preparePromotion reads only. The CLI and dashboard share the same
// eligibility rules and commitment to both environments.
func (m SiteManager) preparePromotion(ctx context.Context, db *inventory.Store, prod site.Site, o PromotionRequest, plan *PromotionPlan) error {
	stage, e := db.Site(o.Stage)
	if e != nil {
		return e
	}
	if stage.BaselineID == "" || stage.BaselineID != o.Baseline || stage.Revision <= 0 || stage.Revision != o.StageRevision || stage.Stopped || stage.Mode != "local" || stage.Config != stage.Active.Config {
		return errors.New("expected the reviewed active staging revision, settings and baseline")
	}
	source, e := db.StagingSource(stage)
	if e != nil {
		return e
	}
	expected := prod.Spec
	expected.Domain, expected.Port, expected.Health = stage.Domain, stage.Port, stage.Health
	if source.ID != prod.ID || stage.Spec != expected || stage.Uploads != prod.Uploads || stage.Candidate.Open() || prod.Candidate.Open() {
		return errors.New("production binding, resources or pending candidate changed; inspect both environments")
	}
	plan.Production, plan.Stage = prod, stage
	plan.Processes, e = db.Processes(prod)
	if e != nil {
		return e
	}
	for _, p := range plan.Processes {
		if !p.Enabled || p.Draining {
			return errors.New("unfinished process change; run site reconcile")
		}
	}
	plan.Migrations, e = db.ReconcileMigrationsContext(ctx, prod, stage)
	if e != nil {
		return e
	}
	if e = plan.selectRelease(db, o.Upstream); e != nil {
		return e
	}
	if plan.Target.FromFiles() {
		if e = m.fitsForm(prod.Type, plan.Target.Tree, plan.Files.folders(), plan.Target.Folder); e != nil {
			return e
		}
		if o.Confirm != "" {
			// Before the backup. The review has no time to read every file.
			if e = (newFiles{tree: plan.Target.Tree}).verified(ctx, m); e != nil {
				return e
			}
		}
	}
	if plan.Commands, e = reviewPromotion(db, prod, stage, plan.Target); e != nil {
		return e
	}
	if plan.Target.Files != "" {
		files, e := static.Read(m.host.publicRoot(), stage.ID, plan.Target.Files)
		if e != nil {
			return e
		}
		plan.Served = files.Serves(plan.Target.Folder)
	} else {
		plan.Removed = m.served(prod, prod.Active)
	}
	data, e := json.Marshal(plan)
	if e != nil {
		return e
	}
	plan.Confirmation = fmt.Sprintf("%x", sha256.Sum256(data))
	if o.Confirm != "" {
		if o.Confirm != plan.Confirmation {
			return errors.New("promotion plan changed; review a fresh check")
		}
		if e = plan.validateCommands(m.host, o); e != nil {
			return e
		}
	} else if o.Schema != "" || len(o.Commands) > 0 {
		return errors.New("preview does not accept executable changes")
	}
	return nil
}
