// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io/fs"
	"slices"

	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
	"github.com/keelstead/keelstead/internal/tree"
)

func (o checkOrder) static() bool { return o.site.Type == "static" }

// findPublic looks for finished sites among the files of a static site. Nothing
// is built and nothing runs. The store keeps all files until one folder of them
// is published. CI sends only that folder, so nothing deeper counts.
func (r *checkRun) findPublic(ctx context.Context, files fs.FS, list tree.List) error {
	if err := r.step("packages"); err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, unpackTime)
	defer cancel()
	var only []string
	if r.rec.Origin == "ci" || r.rec.Working {
		only = []string{"."}
	}
	found, err := static.Find(limit, files, list, only...)
	if err != nil {
		return timed(limit, ctx, staticRefusal(err), unpackTime)
	}
	v := &r.rec.View
	for _, f := range found.Folders {
		v.Public = append(v.Public, management.PublicFolder{Path: f.Path, HTML: f.HTML, SPA: f.SPA, Digest: f.Digest})
	}
	r.leftOut(found.LeftOut)
	r.notice("source_maps", found.SourceMaps)
	r.notice("missing_scripts", found.MissingScripts)
	r.notice("possible_secret", found.Secrets)
	r.notice("localhost", found.Localhost)
	return nil
}

// leftOut adds what the published folders leave out to what the archive did.
func (r *checkRun) leftOut(names []string) {
	all := &r.rec.View.Notices
	at := slices.IndexFunc(*all, func(n management.CheckNotice) bool { return n.Code == "left_out" })
	if at < 0 || len(names) == 0 {
		r.notice("left_out", names)
		return
	}
	n := &(*all)[at]
	n.Total += len(names)
	for _, name := range names[:min(len(names), noticeItems-len(n.Items))] {
		n.Items = append(n.Items, archive.Shown(name))
	}
}

// staticRefusal names the file that keeps the files of a static site back.
func staticRefusal(err error) error {
	var code site.StaticError
	if !errors.As(err, &code) {
		return err
	}
	out := &management.CheckRefusal{Code: string(code), Text: err.Error()}
	var bad *static.Refused
	if errors.As(err, &bad) {
		out.Entry = archive.Shown(bad.Path)
	}
	return out
}
