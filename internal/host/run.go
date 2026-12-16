// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type RunOptions struct {
	Image                      string
	Migration, BackupConfirmed bool
	Args                       []string
}

func (m SiteManager) Run(ctx context.Context, domain string, o RunOptions, out io.Writer) (int, error) {
	code := -1
	if len(o.Args) == 0 || o.Args[0] == "" || o.Migration != o.BackupConfirmed {
		return code, errors.New("supply a command and confirm a recoverable backup for migrations")
	}
	err := m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		if s.Direct() {
			return errContainerOnly
		}
		image, revision := s.Active.Image, s.Active.Config
		if o.Image != "" {
			image, revision = o.Image, s.Config
		}
		if image == "" {
			return errors.New("no active deployment; supply an approved --image digest")
		}
		if err := s.Allows(image); err != nil {
			return err
		}
		if o.Migration && (s.Database.State != "complete" || revision < s.Database.Config) {
			return errors.New("migration requires a managed database in the selected configuration")
		}
		env, err := m.commandEnvironment(db, s, revision, o.Migration)
		if err != nil {
			return err
		}
		d, err := m.connect()
		if err != nil {
			return err
		}
		defer d.Close()
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		imageID, err := d.Pull(ctx, image)
		if err != nil {
			return err
		}
		if o.Image == "" && imageID != s.Active.ImageID {
			return errors.New("active image identity changed")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		id, err := db.BeginCommand(s, o.Migration)
		if err != nil {
			return err
		}
		s.Candidate = site.Candidate{ID: id, Image: image, ImageID: imageID}
		code, err = d.Command(ctx, s, env, o.Args, out)
		if code < 0 {
			err = errors.Join(err, fmt.Errorf("job %s outcome uncertain; inspect application state before retrying", id))
		}
		return errors.Join(err, finishCommand(db, d, s, code))
	})
	return code, err
}

func finishCommand(db *inventory.Store, d candidateEngine, s site.Site, code int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.Remove(ctx, s); err != nil {
		return fmt.Errorf("one-off cleanup incomplete; run site reconcile: %w", err)
	}
	return db.FinishCommand(s.Candidate.ID, code)
}
