// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// wordpressFolders are the writable folders of a site in one mode.
func wordpressFolders(mode string) (rows []management.WritableFolder) {
	kept, made := wordpress.Folders(mode)
	for i, name := range append(kept, made...) {
		rows = append(rows, management.NewFolder(site.Folder{Path: name, Kept: i < len(kept)}, nil))
	}
	return rows
}

// foldersIn gives a list the folders of a mode. Others of the operator stay.
func foldersIn(rows []management.WritableFolder, mode string) []management.WritableFolder {
	all := wordpressFolders(wordpress.Standard)
	rows = slices.DeleteFunc(slices.Clone(rows), func(r management.WritableFolder) bool {
		return slices.ContainsFunc(all, func(w management.WritableFolder) bool { return w.Path == r.Path })
	})
	return append(wordpressFolders(mode), rows...)
}

// hasFoldersOf reports whether a list has exactly the folders that its mode needs.
func hasFoldersOf(rows []management.WritableFolder, mode string) bool {
	want := foldersIn(rows, mode)
	return len(rows) == len(want) && !slices.ContainsFunc(want, func(w management.WritableFolder) bool {
		return !slices.ContainsFunc(rows, func(r management.WritableFolder) bool { return r.Path == w.Path && r.Kind == w.Kind })
	})
}

// wordpressEmpty are all folders that one of the modes writes in, so that a site
// can change its mode with the same files.
var wordpressEmpty = []string{wordpress.UploadFolder, wordpress.PluginFolder, wordpress.ThemeFolder, wordpress.LanguageFolder,
	"wp-content/cache", "wp-content/upgrade", "wp-content/upgrade-temp-backup"}

func (m SiteManager) wordpress() wordpress.Client {
	return wordpress.Client{Transport: m.tools.wordpress}
}

// appsReady refuses WordPress on an inventory that cannot record it.
func appsReady(db *inventory.Store) error {
	if ready, err := db.AppsReady(); err != nil {
		return err
	} else if !ready {
		return folderRefusal(db.TooOld(site.AppsUpgrade))
	}
	return nil
}

// placed is a package of wordpress.org and the folder of the site for it.
type placed struct {
	wordpress.Package
	at   string
	file string
	size int64
	sums wordpress.Sums
	// skip names folders of the package that are checked but not written.
	skip []string
}

// takeWordPress fetches the newest WordPress, compares every file with the
// checksums of wordpress.org and adds the files of Keelstead. Nothing of it runs.
func (r *checkRun) takeWordPress(ctx context.Context) error {
	limit, cancel := context.WithTimeout(ctx, getTime)
	defer cancel()
	list, err := r.fetchWordPress(limit)
	if err != nil {
		return timed(limit, ctx, wordpressRefusal(err), getTime)
	}
	if err = r.step("unpack"); err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	var draft *tree.Draft
	defer func() {
		if draft != nil {
			_ = draft.Discard()
		}
	}()
	if draft, err = tree.Begin(r.m.host.treeRoot()); err == nil {
		for _, p := range list {
			if err = r.place(work, draft, p); err != nil {
				break
			}
		}
	}
	if err != nil {
		return timed(work, ctx, wordpressRefusal(err), unpackTime)
	}
	if err = addWordPress(draft); err != nil {
		return err
	}
	if err = r.foundWordPress(draft); err != nil {
		return err
	}
	r.skip("packages")
	return r.publish(ctx, draft)
}

// fetchWordPress decides what a new site gets and brings it to the disk.
func (r *checkRun) fetchWordPress(ctx context.Context) ([]placed, error) {
	c := r.m.wordpress()
	offers, err := c.Offers(ctx)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(offers, func(o wordpress.Offer) bool { return !older(r.image.PHP, o.PHP) })
	if at < 0 {
		return nil, agent.Refusal("wordpress_php")
	}
	core := wordpress.Package{Kind: wordpress.Core, Version: offers[at].Version}
	list := []placed{{Package: core}}
	if r.language != "" && r.language != wordpress.English {
		all, err := c.Languages(ctx, core.Version)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all, func(t wordpress.Translation) bool { return t.Package.Name == r.language })
		if i < 0 {
			return nil, agent.Refusal("wordpress_language")
		}
		list = append(list, placed{Package: all[i].Package, at: wordpress.LanguageFolder})
	}
	if r.preset == management.WooCommerce {
		shop, err := c.Newest(ctx, wordpress.Plugin, "woocommerce")
		if err != nil {
			return nil, err
		}
		if older(core.Version, shop.Needs) || older(r.image.PHP, shop.PHP) {
			return nil, agent.Refusal("wordpress_php")
		}
		list = append(list, placed{Package: shop.Package, at: path.Join(wordpress.PluginFolder, shop.Name)})
	}
	r.rec.View.File = "WordPress " + core.Version
	if err = r.save(); err != nil {
		return nil, err
	}
	r.tell()
	if err = os.Mkdir(r.project(), 0700); err != nil {
		return nil, err
	}
	for i := range list {
		if err = r.fetch(ctx, c, &list[i], i); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (r *checkRun) fetch(ctx context.Context, c wordpress.Client, p *placed, number int) (err error) {
	if err = roomFor(ctx, filepath.Dir(r.dir), maxArchive); err != nil {
		return err
	}
	var known bool
	if p.sums, known, err = c.Sums(ctx, p.Package); err != nil {
		return err
	}
	if !known {
		p.sums = nil // HTTPS is the only proof.
	}
	p.file = filepath.Join(r.project(), strconv.Itoa(number)+".zip")
	f, err := os.OpenFile(p.file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	p.size, err = c.Download(ctx, p.Package, maxArchive, f)
	return err
}

// place unpacks one package into the draft.
func (r *checkRun) place(ctx context.Context, draft *tree.Draft, p placed) error {
	_, err := r.placeIn(ctx, draft, p, false)
	return err
}

// placeIn also takes the ZIP of a developer, whose folder nobody knows before. It
// returns that folder.
func (r *checkRun) placeIn(ctx context.Context, draft *tree.Draft, p placed, any bool) (folder string, err error) {
	src, err := os.Open(p.file)
	if err != nil {
		return "", err
	}
	defer src.Close()
	open := r.m.tools.archives
	if open == nil {
		open = archive.Connect
	}
	conn, err := open(ctx)
	if err != nil {
		return "", err
	}
	folder = map[string]string{wordpress.Core: "wordpress", wordpress.Language: "."}[p.Kind]
	if folder == "" {
		folder = p.Name
	}
	if any {
		folder = archive.AnyPackage
	}
	to := &packageSink{draft: draft, at: p.at, sums: p.sums, skip: p.skip}
	_, err = archive.Unpack(ctx, conn, src, archive.Options{Format: archive.ZIP, Size: p.size, Package: folder, Begin: func(plan archive.Plan) (archive.Sink, error) {
		if folder = plan.Package; any {
			if to.at = partPath(p.Kind, folder); !wordpress.ValidID(folder) || draft.List().HasFolder(to.at) {
				return nil, &management.CheckRefusal{Code: string(wordpressNoPart), Entry: archive.Shown(folder)}
			}
		}
		return to, roomFor(ctx, filepath.Dir(r.dir), plan.Bytes+int64(plan.Entries())*fileCost)
	}})
	if err != nil {
		return folder, err
	}
	if p.sums != nil && to.files != len(p.sums) {
		return folder, errors.Join(wordpress.WrongFile, fmt.Errorf("%d of %d files are missing", len(p.sums)-to.files, len(p.sums)))
	}
	return folder, nil
}

// packageSink writes a package to its place and compares each file with its
// checksum.
type packageSink struct {
	draft *tree.Draft
	at    string
	sums  wordpress.Sums
	skip  []string
	files int
}

func (s *packageSink) Folder(name string) error {
	if inFolders(name, s.skip) {
		return nil
	}
	return s.draft.Folder(path.Join(s.at, name))
}

func (s *packageSink) Link(name, _ string) error { return wrongFile(name) }

func (s *packageSink) File(name string, _ bool, size int64, src io.Reader) error {
	s.files++
	old, new := md5.New(), sha256.New()
	want, known := s.sums[name]
	if s.sums != nil && !known {
		return wrongFile(name)
	}
	// None of them has to be started as a program.
	from, err := io.TeeReader(src, io.MultiWriter(old, new)), error(nil)
	if inFolders(name, s.skip) {
		_, err = io.Copy(io.Discard, from)
	} else {
		err = s.draft.File(path.Join(s.at, name), false, size, from)
	}
	if err != nil || s.sums == nil {
		return err
	}
	sum, list := new.Sum(nil), want.SHA256
	if len(list) == 0 {
		sum, list = old.Sum(nil), want.MD5
	}
	if !slices.Contains(list, hex.EncodeToString(sum)) {
		return wrongFile(name)
	}
	return nil
}

func wrongFile(name string) error {
	return &management.CheckRefusal{Code: string(wordpress.WrongFile), Entry: archive.Shown(name), Text: wordpress.WrongFile.Error()}
}

// addWordPress adds what Keelstead gives every WordPress of its own.
func addWordPress(draft *tree.Draft) error {
	if err := addOwnFiles(draft); err != nil {
		return err
	}
	for _, name := range wordpressEmpty {
		if err := draft.Folder(name); err != nil {
			return err
		}
	}
	return nil
}

// addOwnFiles writes the settings file and the guard of this Keelstead. Every new
// version of the files gets them, so a correction reaches every site.
func addOwnFiles(draft *tree.Draft) error {
	for _, f := range []struct {
		name string
		text []byte
	}{{wordpress.ConfigPath, wordpress.Config}, {wordpress.GuardPath, wordpress.Guard}} {
		if err := draft.File(f.name, false, int64(len(f.text)), bytes.NewReader(f.text)); err != nil {
			return err
		}
	}
	return nil
}

// foundWordPress describes the files for the form.
func (r *checkRun) foundWordPress(draft *tree.Draft) error {
	root, err := draft.Open()
	if err != nil {
		return err
	}
	defer root.Close()
	c, ok, err := wordpress.Look(root.FS())
	if err != nil {
		return err
	}
	if !ok {
		return wordpress.WrongFile
	}
	r.rec.WordPress, r.rec.Fetched, r.rec.Language = c.In(wordpress.Managed).Encode(), true, cmp.Or(r.language, wordpress.English)
	v, list := &r.rec.View, draft.List()
	v.Bytes, v.Files = list.Bytes, 0
	for _, e := range list.Entries {
		if e.Kind == "" {
			v.Files++
		}
	}
	v.Packages = &management.Packages{State: "none"}
	v.Detected = &management.Detected{Preset: r.preset, Root: ".", Writable: wordpressFolders(wordpress.Standard), Commands: []management.CommandLine{}, Health: wordpressStart}
	return nil
}

// wordpressStart answers 200 on every WordPress, also on one whose start page
// sends visitors on.
const wordpressStart = "/wp-login.php"

// wordpressRefusal keeps the codes of the client.
func wordpressRefusal(err error) error {
	var code wordpress.Error
	if errors.As(err, &code) {
		return errors.Join(agent.Refusal(code), err)
	}
	return err
}

// older compares versions such as 8.4 and 8.10. An empty or odd limit is none.
func older(have, limit string) bool {
	a, b := strings.Split(have, "."), strings.Split(limit, ".")
	for i := range max(len(a), len(b)) {
		var x, y int
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, _ = strconv.Atoi(b[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}
