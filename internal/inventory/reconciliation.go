// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// ReviewMigration appends an operator decision to the job journal. The
// original exit status, command identity and name reservation are immutable.
func (s *Store) ReviewMigration(item site.Site, job, outcome string) error {
	if uuid.Validate(job) != nil {
		return errors.New("expected a migration job UUID")
	}
	history, err := s.Migrations(item.ID)
	if err != nil {
		return err
	}
	for _, m := range history {
		if m.Job != job {
			continue
		}
		if m.Finished == "" {
			return errors.New("finish site reconcile before reviewing a running migration")
		}
		if m.Database == "" {
			if outcome != "historical" {
				return errors.New("legacy job lacks identity; review as historical after checking the application ledger")
			}
		} else if m.Database != item.Database.ID || m.Step == "exit-0" || outcome != "applied" && outcome != "not-applied" {
			return errors.New("only a failed or uncertain migration for this database can be reviewed")
		}
		if m.Review == outcome {
			return nil
		}
		if m.Review != "" {
			return errors.New("migration already reviewed with a different outcome")
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = change(tx, `INSERT INTO jobs(id,operation,target,step,finished_at)
 SELECT ?,'site.migration.review',j.id,?,CURRENT_TIMESTAMP FROM jobs j
 WHERE j.id=? AND j.target=? AND j.operation='site.migrate' AND j.finished_at IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE operation='site.migration.review' AND target=j.id)`, uuid.NewString(), outcome, job, item.ID); err != nil {
			return err
		}
		return tx.Commit()
	}
	return errors.New("migration job not found for this environment")
}

type MigrationPlan struct {
	Production, Staging []Migration
	Pending             []Migration
	Applied, Retained   []string
}

// MatchCommands checks the complete ordered batch before the first command
// can execute. Raw arguments never enter the inventory or review output.
func (p MigrationPlan) MatchCommands(key []byte, commands [][]string) error {
	if len(commands) != len(p.Pending) {
		return errors.New("supply exactly one argument array per pending migration in order")
	}
	for i, m := range p.Pending {
		args := commands[i]
		saved, err := hex.DecodeString(m.command)
		if err != nil || len(key) == 0 || len(args) == 0 || args[0] == "" || !hmac.Equal(saved, fingerprint(key, args)) {
			return fmt.Errorf("command does not match tested migration %s", m.Name)
		}
	}
	return nil
}

func (s *Store) ReconcileMigrations(prod, stage site.Site) (MigrationPlan, error) {
	return s.ReconcileMigrationsContext(context.Background(), prod, stage)
}
func (s *Store) ReconcileMigrationsContext(ctx context.Context, prod, stage site.Site) (MigrationPlan, error) {
	var p MigrationPlan
	if prod.ID == stage.ID || stage.ApplicationID != prod.ID || stage.EnvironmentName != "staging" || prod.EnvironmentName != "production" || stage.ServerID != prod.ServerID {
		return p, errors.New("expected a related production and staging pair")
	}
	if (prod.Database.ID != "") != (stage.Database.ID != "") || prod.Database.ID != "" && (prod.Database.ID == stage.Database.ID || prod.Database.State != "complete" || stage.Database.State != "complete") {
		return p, errors.New("expected matching, independent database assignments")
	}
	var err error
	p.Production, err = s.migrationsContext(ctx, prod.ID)
	if err != nil {
		return p, err
	}
	p.Staging, err = s.migrationsContext(ctx, stage.ID)
	if err != nil {
		return p, err
	}
	slices.Reverse(p.Production)
	slices.Reverse(p.Staging)
	return compareMigrations(p, prod, stage)
}

func (m Migration) applied() bool { return m.Step == "exit-0" || m.Review == "applied" }

func compareMigrations(p MigrationPlan, prod, stage site.Site) (MigrationPlan, error) {
	for _, pair := range []struct {
		s    site.Site
		rows []Migration
	}{{prod, p.Production}, {stage, p.Staging}} {
		for _, m := range pair.rows {
			if m.Finished == "" {
				return p, fmt.Errorf("unfinished migration %s; run site reconcile", m.Job)
			}
			if m.Database == "" && m.Review == "historical" {
				continue
			}
			if m.Database == "" || m.Database != pair.s.Database.ID || len(m.command) != 64 || !m.applied() && m.Review != "not-applied" {
				return p, fmt.Errorf("check application history for %s and review migration job %s before promotion", pair.s.Domain, m.Job)
			}
		}
	}
	byName := map[string]int{}
	for i, m := range p.Production {
		if m.Database != "" {
			byName[m.Name] = i
		}
	}
	matched := map[string]bool{}
	last := -1
	for _, m := range p.Staging {
		if m.Database == "" || !m.applied() {
			continue
		}
		if i, ok := byName[m.Name]; ok {
			prior := p.Production[i]
			if !prior.applied() || prior.Image != m.Image || prior.Files != m.Files || prior.Folder != m.Folder || prior.command != m.command {
				return p, fmt.Errorf("conflicting production migration %s; review both ledgers", m.Name)
			}
			if i <= last || len(p.Pending) > 0 {
				return p, errors.New("production migration order differs from staging")
			}
			matched[m.Name] = true
			last = i
			p.Applied = append(p.Applied, m.Name)
			continue
		}
		if m.Image != stage.Active.Image || m.Files != stage.Active.Tree.Files || m.Config != stage.Active.Config {
			return p, fmt.Errorf("pending migration %s was not tested with the current staging image and settings", m.Name)
		}
		if now := stage.CommandFolder(stage.Active); m.Folder != now {
			return p, fmt.Errorf("pending migration %s was tested in %s, but staging now starts in %s; put the tested folder back on staging and promote, then change the folder as its own release", m.Name, stage.FolderName(m.Folder), stage.FolderName(now))
		}
		p.Pending = append(p.Pending, m)
	}
	for _, m := range p.Production {
		if m.Database != "" && m.applied() && !matched[m.Name] {
			p.Retained = append(p.Retained, m.Name)
		}
	}
	return p, nil
}
