// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func dockerForm(change map[string]any) []byte {
	form := map[string]any{"type": "docker", "preset": nil, "encryptionKey": nil, "migrate": false, "workers": 0, "scheduler": false, "folder": nil,
		"image": "docker.io/louislam/uptime-kuma:2", "port": 3001, "healthPath": "/dashboard",
		"writableFolders": []map[string]any{{"path": "/app/data", "kind": "kept", "leaveOut": []string{}}}, "startCommand": "node server/server.js"}
	maps.Copy(form, change)
	return []byte(strings.Replace(string(setupForm(form)), `{"access"`, `{"folder":null,"access"`, 1))
}

func TestDockerForm(t *testing.T) {
	in, ok := ParseDeployment("setup_preview", dockerForm(nil))
	if !ok || in.Setup == nil {
		t.Fatal(SetupRefusal("setup_preview", dockerForm(nil)))
	}
	f := *in.Setup
	if len(f.Writable) != 1 || f.Writable[0].Path != "/app/data" || f.Start != "node server/server.js" || *f.Folder != "" {
		t.Fatalf("%+v", f)
	}
	// The usual names of an application, on both engines.
	names := f.ConnectionNames(nil)
	if !slices.Contains(names, "DATABASE_URL") || slices.Contains(names, "PGHOST") {
		t.Error(names)
	}
	f.Environment = "0a43bd69-1111-4111-8111-111111111111"
	if !f.Sealed(true, f.Domain) {
		t.Error("the queue refuses it")
	}
	for name, change := range map[string]map[string]any{
		"plain":           {"writableFolders": nil, "startCommand": nil},
		"image's command": {"startCommand": ""},
		"PORT":            {"variables": []map[string]any{{"name": "PORT", "value": "3001", "secret": false}}},
		"no database":     {"database": false},
	} {
		if e := SetupRefusal("setup_preview", dockerForm(change)); e.Code != "" {
			t.Error(name, e)
		}
	}
	for _, c := range []struct {
		name   string
		change map[string]any
		want   SetupError
	}{
		{"system folder", map[string]any{"writableFolders": []map[string]any{{"path": "/etc", "kind": "kept"}}}, SetupError{Code: string(site.FoldersInvalid), Field: FieldWritable}},
		{"relative folder", map[string]any{"writableFolders": []map[string]any{{"path": "data", "kind": "kept"}}}, SetupError{Code: string(site.FoldersInvalid), Field: FieldWritable}},
		{"folder of a version", map[string]any{"writableFolders": []map[string]any{{"path": "/data", "kind": "version"}}}, SetupError{Code: string(site.FoldersInvalid), Field: FieldWritable}},
		{"nested", map[string]any{"writableFolders": []map[string]any{{"path": "/data", "kind": "kept"}, {"path": "/data/x", "kind": "kept"}}}, SetupError{Code: string(site.FoldersNested), Field: FieldWritable}},
		{"shell", map[string]any{"startCommand": "sh -c 'node x'"}, SetupError{Code: string(site.StartShell), Field: FieldStart}},
		{"preset", map[string]any{"preset": "laravel"}, badSetup},
		{"workers", map[string]any{"workers": 1}, badSetup},
	} {
		if e := SetupRefusal("setup_preview", dockerForm(c.change)); e != c.want {
			t.Error(c.name, e, "expected", c.want)
		}
	}
	// Any other type keeps its rules for an image.
	for _, kind := range []string{"node", "python", "go"} {
		if e := SetupRefusal("setup_preview", dockerForm(map[string]any{"type": kind})); e != badSetup {
			t.Error(kind, "took folders for an image", e)
		}
	}
}

func TestDockerContinues(t *testing.T) {
	in, ok := ParseDeployment("setup-continue_preview", []byte(`{"writableFolders":[{"path":"/data","kind":"kept"}],"startCommand":"/start --http"}`))
	if !ok || in.Setup == nil || !in.Setup.Sealed(false, "") {
		t.Fatal(in.Setup, ok)
	}
	if _, ok = ParseDeployment("setup-continue_preview", []byte(`{"writableFolders":[{"path":"/usr/data","kind":"kept"}]}`)); ok {
		t.Error("accepted a system folder")
	}
}

func TestDockerSettings(t *testing.T) {
	in, ok := ParseDeployment("runtime_preview", []byte(`{"startCommand":"","restart":true}`))
	if !ok || in.Start == nil || *in.Start != "" {
		t.Fatal(in, ok)
	}
	if in, ok = ParseDeployment("overlap-save_preview", []byte(`{"overlap":false}`)); !ok || in.Overlap == nil || *in.Overlap {
		t.Fatal(in, ok)
	}
	for action, body := range map[string]string{
		"runtime_preview": `{"startCommand":"node a.js"}`, "stage-runtime_preview": `{"startCommand":"node a.js","restart":true,"port":80}`,
		"overlap-save_preview": `{}`,
	} {
		if _, ok = ParseDeployment(action, []byte(body)); ok {
			t.Error("accepted", action, body)
		}
	}
}
