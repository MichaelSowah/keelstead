// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/mysql"
	"github.com/keelstead/keelstead/internal/postgres"
)

type PurgePreview struct {
	inventory.RetirementPreview
	Resources      []string
	Bytes          int64
	Incomplete     bool
	timer, service string
}

func (p *PurgePreview) addSize(name string, n int64) {
	p.Bytes += n
	p.Resources = append(p.Resources, fmt.Sprintf("%s (%d bytes)", name, n))
}

func (p *PurgePreview) check(category string, err error) {
	if err != nil {
		p.Incomplete = true
		p.Blockers = append(p.Blockers, category+": "+err.Error())
	}
}

func (m SiteManager) Retired(ctx context.Context) ([]inventory.RetiredSite, error) {
	if err := m.supported(); err != nil {
		return nil, err
	}
	return inventory.ListRetired(ctx, m.host.database())
}

type retirementReaders struct {
	etc       string
	uploadUID int
	docker    func(context.Context, string, []string, []string) ([]string, error)
	stopped   func(context.Context, string, bool) error
}

func (m SiteManager) PreviewPurge(ctx context.Context, id string) (PurgePreview, error) {
	if err := m.supported(); err != nil {
		return PurgePreview{}, err
	}
	return m.host.previewPurge(ctx, id, retirementReaders{"/etc", 65532, engine.InspectRetired, stoppedUnit})
}

// Advisory snapshots only. Even checking admission through the normal
// coordinator would create tickets and remove stale ones.
func (l layout) previewPurge(ctx context.Context, id string, r retirementReaders) (p PurgePreview, err error) {
	p.RetirementPreview, err = inventory.PreviewRetired(ctx, l.database(), id)
	if err != nil {
		return p, err
	}
	count, waiting, e := agent.InspectRetirementWithKey(ctx, filepath.Join(l.data, "queue.db"), id, l.key())
	p.check("queue", e)
	if e == nil {
		p.History = append(p.History, fmt.Sprintf("queue jobs=%d", count))
		p.Blockers = append(p.Blockers, waiting...)
	}
	if f, e := inspect.Open(l.restoreMarker()); !errors.Is(e, os.ErrNotExist) {
		if f != nil {
			f.Close()
		}
		p.Blockers = append(p.Blockers, "restore pending or marker unreadable")
	}
	p.check("work or reservations", emptyIfPresent(filepath.Join(l.data, ".admission")))
	what := "uploads "
	if p.FromFiles {
		what = "site folders "
	}
	p.check(what+l.sites, p.inspectUploads(ctx, l.sites, r.uploadUID, false))
	p.check("static "+l.publicRoot(), p.inspectStatic(ctx, l.publicRoot()))
	p.check("local receipts", p.receipts(l.backups()))
	if err = ctx.Err(); err != nil {
		return p, err
	}
	for _, d := range p.Databases() {
		if d.MySQL() {
			label := fmt.Sprintf("MySQL %s, users %s and %s", d.Physical(), d.Role(false), d.Role(true))
			objects, e := mysql.InspectRemoval(ctx, d)
			if e == nil && !objects.Schema {
				e = errors.New("missing retired database")
			}
			var size int64
			if e == nil {
				size, e = mysql.Size(ctx, d)
			}
			if e == nil {
				p.addSize(label, size)
			}
			p.check(label, e)
			continue
		}
		label := fmt.Sprintf("PostgreSQL %s, roles %s and %s, block %s in %s", d.Physical(), d.Role(false), d.Role(true), d.ID, postgres.HBAPath)
		info, e := postgres.InspectRetired(ctx, d)
		if e == nil {
			p.addSize(fmt.Sprintf("%s (OIDs %d/%d/%d)", label, info.Database, info.App, info.DDL), info.Bytes)
		}
		p.check(label, e)
	}
	p.check("Caddy", p.routes(r.etc))
	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	p.check("backup schedule", p.schedule(bounded, r))
	paths := []string{filepath.Join(l.sites, p.Application, id), filepath.Join(l.publicRoot(), id)}
	blockers, e := r.docker(bounded, id, p.Candidates, paths)
	if e != nil {
		p.check("Docker", errors.New("cannot inspect containers and networks"))
	}
	p.Blockers = append(p.Blockers, blockers...)
	slices.Sort(p.Blockers)
	return p, ctx.Err()
}

func emptyIfPresent(path string) error {
	f, err := inspect.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return onlyEntries(f)
}

func (p *PurgePreview) routes(etc string) error {
	path := filepath.Join(etc, "caddy")
	b, err := inspect.Read(filepath.Join(path, "Caddyfile"), 16<<20)
	if err != nil {
		return err
	}
	if bytes.Contains(b, []byte(p.ID)) {
		return errors.New("retired UUID still in Caddyfile")
	}
	// Only a deployed replacement can own the hostname and its marker.
	if p.ReplacementRouted {
		return nil
	}
	for field := range strings.FieldsSeq(string(b)) {
		if field == p.Domain || field == p.Domain+":8443" || field == "http://"+p.Domain || field == "https://"+p.Domain || field == "https://"+p.Domain+":9443" {
			return errors.New("hostname still routed")
		}
	}
	if err = emptyIfPresent(filepath.Join(path, "keelstead", p.Domain)); err != nil {
		return errors.New("route marker present or unreadable")
	}
	return nil
}

func stoppedUnit(ctx context.Context, path string, present bool) error {
	cmd := helper.Command(ctx, "/usr/bin/systemctl", "show", "--all", "--no-pager", "--property=ActiveState,LoadState,FragmentPath,DropInPaths", filepath.Base(path))
	data, err := cmd.Output()
	if err != nil {
		return errors.New("cannot query systemd")
	}
	fields := map[string]string{}
	for line := range strings.Lines(string(data)) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		fields[k] = v
	}
	if fields["ActiveState"] != "inactive" || fields["DropInPaths"] != "" {
		return errors.New("unit active, failed or customized")
	}
	if present && fields["LoadState"] == "loaded" && fields["FragmentPath"] == path || !present && fields["LoadState"] == "not-found" && fields["FragmentPath"] == "" {
		return nil
	}
	return errors.New("unrecognized systemd unit")
}

func (p *PurgePreview) schedule(ctx context.Context, r retirementReaders) error {
	stem := filepath.Join(r.etc, "systemd/system", "keelstead-backup-"+p.ID)
	files := 0
	for _, ext := range []string{".timer", ".service"} {
		path := stem + ext
		f, e := inspect.Open(path)
		exists := !errors.Is(e, os.ErrNotExist)
		if exists {
			if e != nil {
				return e
			}
			defer f.Close()
			if e = ownedObject(f, os.Geteuid(), 0644); e != nil {
				return e
			}
			data, e := inspect.ReadFile(f, 2048)
			if e != nil {
				return e
			}
			match := bytes.Equal(data, serviceFile(p.Server, p.ID, true)) || bytes.Equal(data, serviceFile(p.Server, p.ID, false))
			if ext == ".timer" {
				daily := clockTimeInUnit.Find(data)
				p.timer = string(data)
				match = clockTime.Match(daily) && bytes.Equal(data, timerFile(string(daily)))
			}
			if ext == ".service" {
				p.service = string(data)
			}
			if !match {
				return fmt.Errorf("edited unit %s", path)
			}
			p.addSize(path, int64(len(data)))
			files++
		}
		if e = r.stopped(ctx, path, exists); e != nil {
			return fmt.Errorf("%s: %w", path, e)
		}
	}
	if files == 1 {
		return errors.New("incomplete schedule")
	}
	return nil
}

// A receipt describes scope only. It cannot prove encrypted archive membership.
func (p *PurgePreview) receipts(path string) error {
	f, err := inspect.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if !backup.ValidID(name) {
			continue
		}
		dir, e := inspect.Child(f, name)
		if e != nil {
			return e
		}
		file, e := inspect.Child(dir, "receipt.json")
		dir.Close()
		if e != nil {
			return e
		}
		raw, e := inspect.ReadFile(file, 8192)
		file.Close()
		var receipt Receipt
		if e != nil || json.Unmarshal(raw, &receipt) != nil || receipt.ID != name || receipt.Scope != "host" && !backup.ValidID(receipt.Scope) {
			return errors.New("unrecognized receipt")
		}
		if receipt.Scope == "host" || receipt.Scope == p.ID {
			p.History = append(p.History, "receipt "+name+" scope="+receipt.Scope)
		}
	}
	return nil
}

func (m SiteManager) ExportPurgeAudit(ctx context.Context, w io.Writer) error {
	if err := m.supported(); err != nil {
		return err
	}
	return inventory.ExportPurgeAudit(ctx, m.host.database(), w)
}
