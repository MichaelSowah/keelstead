// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// transfers has files on their way to or from a browser. No backup has them.
func (l layout) transfers() string { return filepath.Join(l.data, "transfers") }

func (m SiteManager) OpenExport(job string) (*os.File, error) {
	path := filepath.Join(m.host.transfers(), job)
	if !backup.ValidID(job) {
		return nil, os.ErrNotExist
	}
	if err := errors.Join(private(m.host.transfers(), true), private(path, false)); err != nil {
		return nil, err
	}
	return os.Open(path)
}

func (m SiteManager) SweepExports(keep []string) error {
	dir := m.host.transfers()
	if err := private(dir, true); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	list, err := os.ReadDir(dir)
	for _, f := range list {
		if !slices.Contains(keep, f.Name()) {
			err = errors.Join(err, os.Remove(filepath.Join(dir, f.Name())))
		}
	}
	return err
}

func (l layout) createTransfer(job string) (*os.File, error) {
	dir := l.transfers()
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := private(dir, true); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, job), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// errNobody means that the session of an export has ended.
var errNobody = errors.New("nobody can download this copy")

// watchFile ends the copy when the agent deletes its file.
func watchFile(parent context.Context, f *os.File) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if _, err := os.Lstat(f.Name()); errors.Is(err, os.ErrNotExist) {
				cancel(errNobody)
				return
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}

// finishedDatabase finds a database of a site that is ready for use.
func finishedDatabase(s site.Site, name string) (site.Database, error) {
	i := slices.IndexFunc(s.Databases(), func(d site.Database) bool { return d.Name == name })
	if i < 0 {
		return site.Database{}, agent.Refusal("not_found")
	}
	if d := s.Databases()[i]; d.State == "complete" {
		return d, nil
	}
	return site.Database{}, agent.Refusal("database_incomplete")
}

func exportReview(s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() || s.EnvironmentName != "production" || s.Recovery {
		return p, agent.Refusal("invalid")
	}
	d, err := finishedDatabase(s, in.Database)
	if err != nil {
		return p, err
	}
	p.Database = d.Name
	b.Action = ""
	p.Plan = planHash("database-export/v1", b, p, d)
	return p, nil
}

// shown makes a name from a database safe for a terminal and for a record.
func shown(name string) string {
	r := []rune(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, name))
	if len(r) > 200 {
		r = append(r[:199], '…')
	}
	return string(r)
}

// exportRequest makes a copy like a backup does: it reserves the site, other
// sites can change meanwhile, and a rollback of the site stops it.
func (m SiteManager) exportRequest(parent context.Context, db *inventory.Store, r agent.Request) agent.Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 6*time.Hour)
	defer cancel()
	guard := ctx.Value(captureKey{}).(*captureOwner).guard
	failed := agent.Result{State: agent.Failed, Info: "export_failed"}
	s, err := db.Site(r.Domain)
	if err != nil {
		return failed
	}
	d, err := finishedDatabase(s, r.Selection.Database)
	if err != nil {
		return failed
	}
	f, err := m.host.createTransfer(r.ID)
	if err != nil {
		if storageError(err) {
			failed.Info = "storage"
		}
		return failed
	}
	defer f.Close()
	if err = guard.detach(ctx, []site.Site{s}); err == nil {
		copying, stop := watchCapture(ctx)
		copying, forget := watchFile(copying, f)
		err = m.tools.on(d.Engine).Export(copying, d, f, backup.GuardWrites(copying, m.host.transfers(), f))
		if err != nil && errors.Is(context.Cause(copying), errYield) {
			err = errors.Join(errYield, err)
		} else if err != nil && errors.Is(context.Cause(copying), errNobody) {
			err = errors.Join(errNobody, err)
		}
		forget()
		stop()
	}
	if guard.writer == nil {
		// Nobody else can finish this request, so wait as long as it takes.
		if guard.writer, _ = gateLock(context.Background(), m.host.data); guard.writer == nil {
			return interrupted
		}
	}
	var obstacle *database.Obstacle
	switch {
	case err == nil:
		return agent.Result{State: agent.Success, Info: d.Name}
	case errors.As(err, &obstacle):
		failed.Info = obstacle.Code + ": " + shown(obstacle.Object)
	case errors.Is(err, database.ErrDumpCleanup):
		return interrupted
	case errors.Is(err, errYield):
		return agent.Result{State: agent.Cancelled, Info: "export stopped"}
	case errors.Is(err, errNobody):
		return agent.Result{State: agent.Cancelled, Info: "session ended"}
	case storageError(err):
		failed.Info = "storage"
	}
	return failed
}
