// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"path"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// ImportedProxy is what a restored reverse proxy had before. On this server the
// same address can lead to another service, so nothing of it is used until
// somebody approves a destination for the copy.
type ImportedProxy struct {
	Origin   site.Origin
	Health   string
	KeepHost bool
	Follows  bool
	// Files is the folder of the archive with the files that the site served
	// before the service, and Folder the part of them that visitors got.
	Files  string
	Folder string
}

func importedProxy(s site.Site) *ImportedProxy {
	if s.Type != "proxy" || s.Revision == 0 {
		return nil
	}
	out := &ImportedProxy{Origin: s.Active.Origin, Health: s.Health, KeepHost: s.Active.Host == site.SendsVisitor, Follows: s.Follows}
	if s.Active.Files != "" {
		out.Files, out.Folder = path.Join("sites", s.ID, "static", s.Active.Files, "public"), s.Active.Folder
	}
	return out
}

// takesProxy refuses a proxy with choices that this inventory cannot save.
func takesProxy(db *inventory.Store, s site.Site) error {
	if s.Type != "proxy" || !s.Private && (s.Revision == 0 || s.Active.Host == "" && !s.Follows && s.Active.Origin.Plain()) {
		return nil
	}
	ready, err := db.AppsReady()
	if err == nil && !ready {
		err = db.TooOld(site.OriginUpgrade)
	}
	return err
}

// probeRecovered asks the service of a proxy on a server that was restored as a
// whole.
func (m SiteManager) probeRecovered(ctx context.Context, db *inventory.Store, s site.Site) error {
	if s.Active.Host == "" {
		return s.Active.Origin.Probe(ctx, s)
	}
	if err := m.checkDestination(ctx, db, s.Active.Origin); err != nil {
		return err
	}
	return m.tools.upstream.Ask(ctx, s.Active, s)
}

// Authorize and Deploy are the two commands that put the copy online again.
func (p ImportedProxy) Authorize(domain string) string {
	out := "keelstead site authorize " + domain + " --upstream=" + p.Origin.URL
	if !p.Origin.Plain() && (p.Origin.Local() || p.Origin.Private()) {
		out += " --allow-private"
	}
	return out
}

func (p ImportedProxy) Deploy(domain string) string {
	out := "keelstead site deploy " + domain + " --upstream=" + p.Origin.URL
	if p.Files != "" {
		out += " --files=" + p.Files
	}
	if p.Folder != "" {
		out += " --root=" + p.Folder
	}
	if p.KeepHost {
		out += " --keep-host=on"
	}
	return out + " --private"
}

// recoveryOrigin keeps the sites of a restored server away from the services
// that the first server uses, until they go online again. A copy of one site has
// only what somebody approved for it here.
func recoveryOrigin(db *inventory.Store, s site.Site, o site.Origin) error {
	if !s.Recovery || o.Local() {
		return nil
	}
	alone, err := db.CopiedAlone(s)
	if err == nil && !alone {
		err = errRecoveryOrigin
	}
	return err
}
