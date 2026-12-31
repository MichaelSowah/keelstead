// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStaticRecord(t *testing.T) {
	good := Static{Rule: UploadRule, Index: "index.html", Missing: MissingPage, Clean: true, Origin: "zip", Name: "site.zip", Folder: "dist"}
	with := func(f func(*Static)) Static { v := good; f(&v); return v }
	for name, c := range map[string]struct {
		v  Static
		ok bool
	}{
		"nothing":                {Static{}, false},
		"good":                   {good, true},
		"terminal":               {with(func(s *Static) { s.Rule, s.Origin = TerminalRule, "terminal" }), true},
		"another index":          {with(func(s *Static) { s.Index = "Start_page-2.htm" }), true},
		"single page":            {with(func(s *Static) { s.SPA, s.Missing = true, "" }), true},
		"without the page":       {with(func(s *Static) { s.Missing = NoMissingPage }), true},
		"single page and a page": {with(func(s *Static) { s.SPA = true }), false},
		"unknown rule":           {with(func(s *Static) { s.Rule = "upload-2" }), false},
		"unknown origin":         {with(func(s *Static) { s.Origin = "ftp" }), false},
		"upload in the terminal": {with(func(s *Static) { s.Origin = "terminal" }), false},
		"terminal rule for CI":   {with(func(s *Static) { s.Rule, s.Origin = TerminalRule, "ci" }), false},
		"another missing page":   {with(func(s *Static) { s.Missing = "error.html" }), false},
		"index in a folder":      {with(func(s *Static) { s.Index = "a/index.html" }), false},
		"index with a space":     {with(func(s *Static) { s.Index = "my page.html" }), false},
		"hidden index":           {with(func(s *Static) { s.Index = ".html" }), false},
		"index in braces":        {with(func(s *Static) { s.Index = "{env.HOME}.html" }), false},
		"not a page":             {with(func(s *Static) { s.Index = "app.js" }), false},
		"no index":               {with(func(s *Static) { s.Index = "" }), false},
		"bad folder":             {with(func(s *Static) { s.Folder = "../dist" }), false},
		"long name":              {with(func(s *Static) { s.Name = strings.Repeat("a", 1000) }), false},
	} {
		if (c.v.Validate() == nil) != c.ok {
			t.Error(name, c.v.Validate())
		}
	}
}

// An address must give the same answer for two versions that count as one.
func TestStaticRelease(t *testing.T) {
	a := Candidate{Digest: "x", Static: Static{Rule: UploadRule, Index: "index.html", Clean: true, Origin: "zip"}}
	b := a
	b.Static.Origin, b.Static.Revision, b.Static.Name, b.Static.Folder, b.Static.Rule = "terminal", "1", "2", "dist", TerminalRule
	if !a.SameRelease(b) {
		t.Fatal("the source made another version")
	}
	b.Static.Missing = NoMissingPage
	if !a.SameRelease(b) {
		t.Fatal("a site without the page answers the same")
	}
	for name, f := range map[string]func(*Static){
		"index": func(s *Static) { s.Index = "home.html" }, "single page": func(s *Static) { s.SPA = true },
		"missing": func(s *Static) { s.Missing = MissingPage }, "clean": func(s *Static) { s.Clean = false },
		"earlier": func(s *Static) { *s = Static{} },
	} {
		c := a
		f(&c.Static)
		if a.SameRelease(c) {
			t.Error(name, "is not a change")
		}
	}
	// Plans and backups from before schema 37 keep their hashes.
	data, err := json.Marshal(Candidate{Digest: "x"})
	if err != nil || strings.Contains(string(data), "Static") {
		t.Fatal(string(data), err)
	}
}

func TestSinglePage(t *testing.T) {
	old := Site{Spec: Spec{Type: "static", SPA: true}}
	if !old.SinglePage(Candidate{}) || old.SinglePage(Candidate{Static: Static{Rule: TerminalRule}}) {
		t.Fatal("a version with its own choice does not follow the site")
	}
	if IndexFile(Candidate{}) != "index.html" || IndexFile(Candidate{Static: Static{Index: "a.html"}}) != "a.html" {
		t.Fatal("wrong index file")
	}
}

func TestStaticCodes(t *testing.T) {
	for _, e := range []StaticError{StaticProgram, StaticLink, StaticIndex, StaticPage, StaticUpgrade, StaticRemoved, StaticFolder} {
		if !FolderCode(string(e)) || e.Error() == string(e) {
			t.Error(e)
		}
	}
	if FolderCode("static_other") {
		t.Error("unknown code")
	}
}
