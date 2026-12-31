// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"fmt"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// filePaths and fileTypes together say what an image, a style, a script or a
// font is. The path alone is not enough: an application with one page answers a
// file that is gone with that page, and the browser would keep it as the script.
const (
	filePaths = "*.avif *.bmp *.gif *.ico *.jpeg *.jpg *.png *.svg *.webp *.css *.js *.mjs *.eot *.otf *.ttf *.woff *.woff2"
	fileTypes = "image/* font/* text/css* text/javascript* application/javascript* application/x-javascript* application/font* application/x-font* application/vnd.ms-fontobject*"
)

var lifetimes = map[string]int{"hour": 3600, "day": 86400, "week": 7 * 86400, "month": 30 * 86400, "year": 365 * 86400}

// keepHeader marks an answer that nobody may store, only until the header below
// it is written.
const keepHeader = "X-Keelstead-No-Store"

// askLines makes a browser ask for every file of a static site before it shows
// it again. Without a rule it guesses from the age of a page and can show the
// old one for days, with scripts that the new version no longer has. The answer
// to an unchanged file is empty. The line stands outside every other one about
// this header, so it only counts where nothing else does. An answer that a file
// is unchanged stays without it, or the browser would forget a longer lifetime.
// Versions from before the choices keep the rules that are loaded.
func askLines(s site.Site) []string {
	if s.Type != "static" || !s.HasChoices() || s.Isolated() {
		return nil
	}
	return []string{"header {", `    ?Cache-Control "no-cache"`, "    match status 200", "}"}
}

// cacheLines tells browsers and Cloudflare how long to keep an answer. Files get
// a lifetime only if the application says nothing itself, sends no cookie and
// the answer is complete. On a site with a login only the visitor's own browser
// may keep them. The rule for all other answers replaces the application's own,
// but never one that forbids to store. A staging copy is never stored, see
// previewOptions.
func cacheLines(s site.Site) (out []string) {
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if s.Isolated() || s.Route == nil || s.Route.Rules == nil {
		return nil
	}
	r := *s.Route.Rules
	if a := r.Assets; a != nil {
		value := fmt.Sprintf("max-age=%d", lifetimes[a.Lifetime])
		if r.Login != nil {
			value = "private, " + value
		}
		add("@ks_files {")
		add("    method GET HEAD")
		add("    path %s", filePaths)
		if len(a.Except) > 0 {
			paths := ""
			for _, path := range a.Except {
				paths += " " + site.OpenPattern(path)
			}
			add("    not path%s", paths)
		}
		add("}")
		add("header @ks_files {")
		add(`    ?Cache-Control "%s"`, value)
		add("    match {")
		add("        status 200")
		add("        header !Set-Cookie")
		add("        header !Expires")
		for _, kind := range strings.Fields(fileTypes) {
			add("        header Content-Type %s", kind)
		}
		add("    }")
		add("}")
	}
	if r.CachePolicy == "" {
		return out
	}
	add("@ks_pages not path %s", filePaths)
	if r.CachePolicy == "no-store" {
		add("header @ks_pages {")
		add(`    Cache-Control "no-store"`)
		add("    defer")
		return append(out, "}")
	}
	// The last one of these runs first.
	add("header @ks_pages {")
	add("    -%s", keepHeader)
	add("    defer")
	add("}")
	add("header @ks_pages {")
	if r.CachePolicy == "private" {
		add(`    Cache-Control "private, max-age=300"`)
	} else {
		add(`    Cache-Control "no-cache"`)
	}
	add("    match {")
	add("        header !%s", keepHeader)
	if r.CachePolicy == "private" {
		add("        status 200")
		add("        header !Set-Cookie")
	}
	add("    }")
	add("}")
	add("header @ks_pages {")
	add("    %s 1", keepHeader)
	add("    match {")
	add("        header Cache-Control *no-store*")
	add("    }")
	return append(out, "}")
}
