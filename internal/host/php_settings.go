// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ownAddition gives a version its PHP settings. Without saved settings the
// image decides, and its containers are the same as before.
func (m SiteManager) ownAddition(s site.Site, c site.Candidate) (site.Addition, error) {
	if c.Tree.Start != "" {
		return s.As(c).StartAddition(), nil
	}
	if c.Tree.WordPress != "" {
		read := m.tools.program
		if read == nil {
			read = func() ([]byte, error) { return wordpressProgram(wordpressProgramPath) }
		}
		program, err := read()
		if err != nil {
			return site.Addition{}, errors.Join(agent.Refusal("wordpress_program_missing"), err)
		}
		return s.WordPressAddition(c, program)
	}
	if c.Tree.PHP == "" {
		return site.Addition{}, nil
	}
	v, err := c.PHP()
	if err != nil {
		return site.Addition{}, err
	}
	return v.Addition()
}

// ChangePHP puts the same files online again with other settings of PHP. Only a
// version that answers its check goes online, and nothing is saved otherwise.
// Its folders are made again. The migration and the deploy commands do not run,
// because the code is the same.
func (m SiteManager) ChangePHP(ctx context.Context, domain string, v site.PHPSettings, expected int64) error {
	return m.changeRuntime(ctx, domain, site.Serving{}, ownSettings{php: &v}, true, expected)
}

// checkPHP refuses settings that this site cannot have, before anything starts.
func (m SiteManager) checkPHP(ctx context.Context, db *inventory.Store, s site.Site, v site.PHPSettings) error {
	if s.Type != "php" || !s.Active.FromFiles() {
		return site.PHPImage
	}
	if ready, err := db.CIReady(); err != nil {
		return err
	} else if !ready {
		return site.PHPUpgrade
	}
	if err := v.Valid(); err != nil {
		return err
	}
	next := s.Active
	next.Tree.PHP = v.Encode()
	return m.checkUploadRoom(ctx, s, next)
}

// checkUploadRoom refuses a version whose uploads can need more of the disk
// than those of the version online, if that is not free. Without settings a
// version has no folder on the disk.
func (m SiteManager) checkUploadRoom(ctx context.Context, s site.Site, next site.Candidate) error {
	if next.Tree.PHP == "" {
		return nil
	}
	v, err := next.PHP()
	if err != nil {
		return err
	}
	now, err := s.Active.PHP()
	if err != nil || v.UploadSpace() <= now.UploadSpace() {
		return err
	}
	return backup.CheckSpace(ctx, backup.SpaceNeed{Path: m.host.sites, Bytes: v.UploadSpace()})
}

// phpReview compares the version online with the next one, on a site with this
// memory limit. It is nil for a finished image.
func phpReview(s site.Site, next site.Candidate, limit int64) (*management.PHPReview, error) {
	if s.Type != "php" || !next.FromFiles() {
		return nil, nil
	}
	v, err := next.PHP()
	if err != nil {
		return nil, err
	}
	now, err := s.Active.PHP()
	return &management.PHPReview{Current: now, Next: v, Memory: v.MemoryMiB(), Limit: limit}, err
}

func phpModel(db *inventory.Store, s site.Site) (*management.PHPModel, error) {
	if s.Type != "php" {
		return nil, nil
	}
	ready, err := db.CIReady()
	if err != nil {
		return nil, err
	}
	return management.PHPFor(s, ready)
}
