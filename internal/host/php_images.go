// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// imageTime is for a slow connection. A deployment brings a missing image too.
const imageTime = 20 * time.Minute

type imageStore interface {
	HasImage(context.Context, string) (bool, error)
	Pull(context.Context, string) (string, error)
	Close() error
}

func (m SiteManager) imageStore() (imageStore, error) {
	d, err := m.connect()
	if err != nil {
		return nil, errors.Join(agent.Refusal("unavailable"), err)
	}
	s, ok := d.(imageStore)
	if !ok {
		return nil, errors.Join(agent.Refusal("unavailable"), d.Close())
	}
	return s, nil
}

// Images lists the versions of this release for one type of site, php or node,
// the sites that run them, and whether the newest image of each is on the
// server.
func (m SiteManager) Images(ctx context.Context, kind string) ([]management.PHPImage, error) {
	out, newest := []management.PHPImage{}, []string{}
	all := m.images(kind)
	rows := map[string]int{} // By image.
	for _, p := range all {
		at := slices.IndexFunc(out, func(o management.PHPImage) bool { return o.PHP+o.Node == p.Release() })
		if at < 0 {
			at = len(out)
			out = append(out, imageView(p, "unknown"))
			newest = append(newest, p.Image)
		}
		rows[p.Image] = at
	}
	if len(all) == 0 {
		return out, nil
	}
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		sites, e := db.Sites()
		for _, s := range sites {
			if at, ok := rows[s.Active.Image]; ok && s.ServerID == h.ID && s.Active.FromFiles() {
				out[at].Sites = append(out[at].Sites, management.PHPSite{ID: s.ID, Domain: s.Domain, Newer: s.Active.Image != newest[at]})
			}
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	d, err := m.imageStore()
	if err == nil {
		defer d.Close()
	}
	for i := range out {
		if err == nil {
			if there, e := d.HasImage(ctx, newest[i]); e == nil {
				out[i].State = map[bool]string{true: "installed", false: "available"}[there]
			}
		}
		m.work().installing(&out[i])
	}
	return out, ctx.Err()
}

func imageView(p engine.OwnImage, state string) management.PHPImage {
	return management.PHPImage{PHP: p.PHP, Node: p.Node, Version: p.Version, SupportUntil: p.Support, ImageDate: p.Built, State: state, Sites: []management.PHPSite{}}
}

// chosen is the newest image of a version. Only one of PHP has a dot.
func (m SiteManager) chosen(version string) (engine.OwnImage, error) {
	if strings.Contains(version, ".") {
		return m.image("php", version)
	}
	return m.image("node", version)
}

// installing adds what the agent does at the moment, or could not do.
func (w *fileWork) installing(p *management.PHPImage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch now := w.php[p.PHP+p.Node]; {
	case now == "installing":
		p.State = now
	case p.State == "available":
		p.Reason = now
	}
}

// ManagementPHPInstall brings the newest image of a version to the server
// ahead of time. It goes on when the page is closed. No site changes.
func (m SiteManager) ManagementPHPInstall(ctx context.Context, version string) (out management.PHPImage, err error) {
	image, err := m.chosen(version)
	if err != nil {
		return out, err
	}
	d, err := m.imageStore()
	if err != nil {
		return out, err
	}
	there, err := d.HasImage(ctx, image.Image)
	if err != nil {
		return out, errors.Join(agent.Refusal("unavailable"), err, d.Close())
	}
	w := m.work()
	w.mu.Lock()
	defer w.mu.Unlock()
	if !there && w.php[version] != "installing" {
		w.php[version] = "installing"
		w.pending.Add(1)
		base := w.base
		if base == nil {
			base = context.Background()
		}
		go func() {
			defer w.pending.Done()
			defer d.Close()
			ctx, stop := context.WithTimeout(base, imageTime)
			defer stop()
			_, err := d.Pull(ctx, image.Image)
			w.mu.Lock()
			defer w.mu.Unlock()
			if delete(w.php, version); err != nil {
				w.php[version] = "install_failed"
			}
		}()
	} else {
		err = d.Close()
	}
	out = imageView(image, "installing")
	if there {
		out.State = "installed"
	}
	return out, err
}

// InstallImage does the same in a terminal and waits.
func (m SiteManager) InstallImage(ctx context.Context, version string) error {
	image, err := m.chosen(version)
	if err != nil {
		return err
	}
	d, err := m.imageStore()
	if err != nil {
		return err
	}
	defer d.Close()
	ctx, stop := context.WithTimeout(ctx, imageTime)
	defer stop()
	_, err = d.Pull(ctx, image.Image)
	return err
}
