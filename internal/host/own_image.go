// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// openImage is openVersion for a finished image: it gets the kept folders ready
// and saves what the containers of this version get. The folders start empty.
// What the image has at the same place is not copied, as for any folder that is
// mounted in Docker.
func (m SiteManager) openImage(ctx context.Context, db *inventory.Store, s *site.Site, env site.Environment) error {
	c := &s.Candidate
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	contents := site.Contents{Mounts: databaseMounts(env)}
	x := folderMaker{host: m.host, site: *s}
	if err = x.dropUnowned(ctx, db, folders); err != nil {
		return err
	}
	for _, f := range folders {
		dir, err := x.keep(ctx, db, f)
		if err != nil {
			return err
		}
		contents.Mounts = append(contents.Mounts, site.Mount{Source: dir, Target: f.Target(), Writable: true})
	}
	saved := contents.Encode()
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(saved)))
	if c.Step == "creating" {
		// Before the first container, so that a later agent can check each one.
		return db.SaveContents(c, key, saved)
	}
	c.Tree.Key, c.Tree.Contents = key, saved
	return nil
}

// databaseMounts are the sockets and the folder for uploads that a version gets
// like any other container of its site.
func databaseMounts(env site.Environment) (list []site.Mount) {
	for folder, wanted := range map[string]bool{site.Socket: env.Postgres, site.MySQLSocket: env.MySQL} {
		if wanted {
			list = append(list, site.Mount{Source: folder, Target: folder})
		}
	}
	if env.UploadDir != "" {
		list = append(list, site.Mount{Source: env.UploadDir, Target: "/uploads", Writable: true})
	}
	return
}

// versionOf finds the version of an image for a one-off command. On a site with
// kept folders the command must use the ones of that version, and never start a
// second version beside the one online.
func versionOf(s site.Site, image string) (site.Candidate, error) {
	for _, c := range []site.Candidate{s.Active, s.Candidate} {
		if c.Image == image && (c.ID == s.Active.ID || c.Open()) && !(c.ID != s.Active.ID && yields(s)) {
			return c, nil
		}
	}
	if s.Active.ID != "" && s.StopsFirst(s.Active) {
		return site.Candidate{}, errors.Join(errStopsFirst, errors.New("this site has kept folders, so only the image that is online can run a command; leave out --image"))
	}
	return site.Candidate{}, nil
}
