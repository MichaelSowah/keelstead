// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type RunOptions struct {
	MigrationID     string
	HistoryReviewed bool
	Image           string
	// Folder needs an image. Nil leaves the choice open, an empty value
	// selects the image's own working directory.
	Folder                     *string
	Migration, BackupConfirmed bool
	// Names supplies the standard database variables before a release does.
	Names bool
	Args  []string
	// probe asks a question as the migration user without recording a
	// migration. Its output is not redacted, so it must never be shown or kept.
	probe bool
	// version is the version that Image belongs to. Its code can be beside the
	// image, so one that comes from files must be named here.
	version *site.Candidate
	// plain leaves the output as it is. Like that of a probe, it must never be
	// shown or kept.
	plain bool
	// input is a secret line that the command reads.
	input []byte
}

func (m SiteManager) Run(ctx context.Context, domain string, o RunOptions, out io.Writer) (int, error) {
	code := -1
	if len(o.Args) == 0 || o.Args[0] == "" || o.Migration != o.BackupConfirmed || o.Migration != (o.MigrationID != "") || o.HistoryReviewed && !o.Migration {
		return code, errors.New("supply a command, --migration-id and confirmed backup for migrations")
	}
	err := m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		var e error
		code, e = m.runLocked(ctx, db, s, o, out)
		return e
	})
	return code, err
}

// runLocked shares one-off journaling with promotion without releasing the writer.
func (m SiteManager) runLocked(ctx context.Context, db *inventory.Store, s site.Site, o RunOptions, out io.Writer) (int, error) {
	code := -1
	if s.Direct() {
		return code, errContainerOnly
	}
	image, revision := s.Active.Image, s.Active.Config
	if o.Image != "" {
		image, revision = o.Image, s.Config
	}
	if image == "" {
		return code, errors.New("no active deployment; supply an approved --image digest")
	}
	if err := s.Allows(image); err != nil {
		return code, err
	}
	folder, err := runFolder(db, s, o)
	if err != nil {
		return code, folderRefusal(err)
	}
	version := s.Active
	if o.Image != "" {
		version = site.Candidate{}
		if o.version != nil {
			version = *o.version
		} else if s.Managed {
			if version, err = versionOf(s, image); err != nil {
				return code, err
			}
		} else if s.Active.FromFiles() || s.Candidate.FromFiles() {
			return code, folderRefusal(site.FilesOnly)
		}
	}
	if o.Migration && (s.Database.State != "complete" || revision < s.Database.Config) {
		return code, errors.New("migration requires a managed database in the selected configuration")
	}
	names, err := db.UsesNames(s)
	if err != nil {
		return code, err
	}
	env, err := m.commandEnvironment(db, s, site.Candidate{Config: revision, Names: o.Names || names}, o.Migration || o.probe)
	if err != nil {
		return code, err
	}
	if o.probe || o.plain {
		env.Mask = nil
	}
	env.Input = o.input
	d, err := m.connect()
	if err != nil {
		return code, err
	}
	defer d.Close()
	// The command has its own limit, and ends when that is over.
	pull, cancel := context.WithTimeout(ctx, 15*time.Minute+version.Tree.CommandTime())
	defer cancel()
	known := engine.Keeping(pull, s, version)
	imageID, err := d.Pull(withLogins(known, db, nil), image)
	if err != nil && image == s.Active.Image {
		imageID, err = recordedImage(known, d, image, err, s.Active.ImageID)
	}
	if err != nil {
		return code, err
	}
	// Pull has verified the pinned repository digest and platform. The
	// one-off must match this pull, independent of the active Docker store.
	if err = pull.Err(); err != nil {
		return code, err
	}
	s.Candidate = site.Candidate{Image: image, ImageID: imageID, Folder: folder, Config: revision, Names: o.Names || names, Tree: version.Tree}
	if version.HasContents() {
		s.Candidate.Folder = version.Folder
		if version.Tree.Contents == "" {
			done, e := m.openCommands(pull, db, d, &s)
			defer done()
			if e != nil {
				return code, folderRefusal(e)
			}
		}
	} else if folder != "" {
		if _, err = d.CheckFolder(pull, s); err != nil {
			return code, folderRefusal(err)
		}
	}
	// What a command writes there is data, also if its version never starts.
	if err = db.OwnFolders(s); err != nil {
		return code, err
	}
	var id string
	if o.Migration {
		if err = m.pauseCron(ctx, db, s); err != nil {
			return code, err
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return code, e
		}
		id, err = db.BeginMigration(s, o.MigrationID, site.Candidate{Image: image, Folder: folder, Tree: version.Tree.Choice()}, revision, key, o.Args, o.HistoryReviewed)
		if errors.Is(err, inventory.ErrApplied) {
			code = 0
			fmt.Fprintln(out, "Migration already applied in job", id)
			return code, nil
		}
	} else {
		id, err = db.BeginCommand(s, false)
	}
	if err != nil {
		return code, err
	}
	s.Candidate.ID = id
	code, err = d.Command(ctx, s, env, o.Args, out)
	var cleanupErr error
	code, cleanupErr = finishCommand(db, d, s, code)
	return code, errors.Join(err, cleanupErr)
}

// runFolder decides where a command starts. An image alone is ambiguous once
// any kept release or the open candidate uses a folder, so never guess.
func runFolder(db *inventory.Store, s site.Site, o RunOptions) (string, error) {
	if o.Image == "" {
		if o.Folder != nil {
			return "", errors.New("a command of the active release starts in its own folder; use --root or --default-root together with --image")
		}
		return s.CommandFolder(s.Active), nil
	}
	if s.Type == "php" {
		if o.Folder != nil && *o.Folder != "" {
			return "", errors.New("PHP commands always start in the application directory; remove --root")
		}
		return "", nil
	}
	if o.Folder == nil {
		used, err := db.UsesFolder(s)
		if err == nil && used {
			err = site.FolderAmbiguous
		}
		return "", err
	}
	folder := s.PlainFolder(*o.Folder)
	return folder, db.CheckFolder(s, site.Candidate{Folder: folder})
}

func finishCommand(db *inventory.Store, d candidateEngine, s site.Site, code int) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := s.Candidate.ID
	s.Candidate.Step = "command"
	if code < 0 {
		var err error
		code, err = d.CommandExit(ctx, s)
		if err != nil {
			return -1, fmt.Errorf("job %s remains pending: %w", id, err)
		}
	}
	if code >= 0 {
		if err := db.RecordExit(id, code); err != nil {
			return code, err
		}
	}
	if err := d.Remove(ctx, s); err != nil {
		return code, fmt.Errorf("one-off cleanup incomplete; run site reconcile: %w", err)
	}
	if err := db.FinishCommand(id, code); err != nil {
		return code, err
	}
	if code < 0 {
		return code, fmt.Errorf("job %s outcome uncertain; inspect application state before retrying", id)
	}
	return code, nil
}

func resumeCommand(db *inventory.Store, d candidateEngine, s site.Site, p inventory.CommandJob) error {
	code := -1
	if p.Step != "running" {
		n, err := strconv.Atoi(strings.TrimPrefix(p.Step, "exit-"))
		if err != nil || n < 0 || n > 255 || p.Step != fmt.Sprintf("exit-%d", n) {
			return errors.New("unexpected command journal state")
		}
		code = n
	}
	code, err := finishCommand(db, d, s, code)
	if err == nil && code != 0 {
		return fmt.Errorf("job %s exited with status %d", p.ID, code)
	}
	return err
}

func (m SiteManager) Migrations(domain string) (history []inventory.Migration, err error) {
	s, err := m.recorded(domain)
	if err != nil {
		return nil, err
	}
	err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		history, e = db.Migrations(s.ID)
		return e
	})
	return
}

func (m SiteManager) ReviewMigration(domain, job, outcome string) error {
	return m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		return db.ReviewMigration(s, job, outcome)
	})
}

func (m SiteManager) CompareMigrations(stage, production string) (plan inventory.MigrationPlan, err error) {
	production, err = site.Domain(production)
	if err != nil {
		return
	}
	err = m.writeSite(stage, func(db *inventory.Store, st site.Site) error {
		prod, e := db.StagingSource(st)
		if e != nil {
			return e
		}
		if prod.Domain != production || st.Revision == 0 || st.Stopped || st.Active.Config != st.Config {
			return errors.New("expected the active staging deployment for this production baseline")
		}
		plan, e = db.ReconcileMigrations(prod, st)
		return e
	})
	return
}
