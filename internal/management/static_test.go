// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"strings"
	"testing"
)

// An update of a static site names its folder and the single-page choice, or
// neither, and only together with checked files.
func TestStaticUpdateForm(t *testing.T) {
	const id = `"preparedId":"3f9a1c20-0000-4000-8000-000000000001"`
	in, ok := ParseDeployment("update_preview", []byte(`{`+id+`,"folder":"dist","spa":false,"backup":true}`))
	if !ok || *in.Folder != "dist" || in.SPA == nil || *in.SPA || !in.Backup {
		t.Fatalf("%+v", in.Selection)
	}
	if again, ok := ParseDeployment("update_preview", in.Body()); !ok || *again.Folder != "dist" || *again.SPA {
		t.Fatalf("%s", in.Body())
	}
	for _, body := range []string{
		`{` + id + `,"folder":"dist"}`, `{` + id + `,"spa":true}`, `{` + id + `,"folder":null,"spa":true}`, `{` + id + `,"folder":"../a","spa":true}`,
		`{"digest":"sha256:` + strings.Repeat("a", 64) + `","folder":"dist","spa":true}`,
	} {
		if _, ok := ParseDeployment("update_preview", []byte(body)); ok {
			t.Error("took", body)
		}
	}
	// So does a try in the staging copy. Production has no such step.
	for body, want := range map[string]bool{
		`{` + id + `,"folder":"dist","spa":false}`: true, `{` + id + `}`: true, `{` + id + `,"folder":"dist"}`: false, `{` + id + `,"spa":true}`: false,
	} {
		if in, ok := ParseDeployment("stage-launch_preview", []byte(body)); ok != want || ok && len(body) > 70 && (*in.Folder != "dist" || in.SPA == nil) {
			t.Error(body, ok)
		}
	}
	for _, op := range []string{"runtime", "activate", "root", "launch"} {
		if _, ok := ParseDeployment(op+"_preview", []byte(`{"folder":"dist","spa":true}`)); ok {
			t.Error("took it for", op)
		}
	}
}

// All three choices come together, so that none is reset silently.
func TestStaticChoicesForm(t *testing.T) {
	in, ok := ParseDeployment("runtime_preview", []byte(`{"static":{"indexFile":"home.html","spa":false,"notFound":"404.html"}}`))
	if !ok || in.Static == nil || *in.Static != (StaticAnswers{Index: "home.html", NotFound: "404.html"}) {
		t.Fatalf("%+v", in.Selection)
	}
	if again, ok := ParseDeployment("runtime_preview", in.Body()); !ok || *again.Static != *in.Static {
		t.Fatalf("%s", in.Body())
	}
	// The review of the host says what is wrong with these two.
	for _, body := range []string{`{"static":{"indexFile":"index.html","spa":true,"notFound":"404.html"}}`, `{"static":{"indexFile":"my page.html","spa":true,"notFound":""}}`} {
		if in, ok = ParseDeployment("runtime_preview", []byte(body)); !ok || !in.Static.SPA {
			t.Fatalf("%+v", in.Selection)
		}
	}
	for _, body := range []string{
		`{"static":{"indexFile":"index.html","spa":true}}`, `{"static":{"indexFile":"index.html","notFound":""}}`, `{"static":{"spa":true,"notFound":""}}`,
		`{"static":{"indexFile":"","spa":true,"notFound":""}}`,
		`{"static":{"indexFile":"index.html","spa":true,"notFound":"","more":1}}`,
		`{"static":{"indexFile":"index.html","spa":false,"notFound":"lost.html"}}`, `{"static":null}`, `{"static":{"indexFile":"index.html","spa":true,"notFound":null}}`,
		`{"static":{"indexFile":"index.html","spa":true,"notFound":""},"healthPath":"/up"}`, `{"static":{"indexFile":"index.html","spa":true,"notFound":""},"restart":true}`,
	} {
		if _, ok := ParseDeployment("runtime_preview", []byte(body)); ok {
			t.Error("took", body)
		}
	}
}
