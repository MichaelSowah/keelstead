// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const savedSet = `{"migration":{"text":"php artisan migrate --force","limit":15},"commands":[{"text":"php artisan cache:clear","limit":5}]}`

func TestParseCommandSet(t *testing.T) {
	big := fmt.Sprintf(`{"text":"php %s","limit":5}`, strings.Repeat("a", 4000))
	full := `{"migration":null,"commands":[` + strings.TrimSuffix(strings.Repeat(big+",", 10), ",") + `]}`
	for _, set := range []string{savedSet, full, `{"migration":null,"commands":[]}`, `{"migration":null,"commands":[],"fileCommands":[]}`,
		`{"migration":null,"commands":[{"text":"php a","limit":5}],"fileCommands":[{"text":"php artisan package:discover","limit":30}]}`} {
		body := []byte(`{"commandSet":` + set + `}`)
		in, ok := ParseDeployment(SaveCommands+"_preview", body)
		if !ok || in.CommandSet == nil {
			t.Fatal(set[:20])
		}
		// The queue reads the sealed request with the same rules.
		again, ok := ParseDeployment(SaveCommands+"_preview", in.Selection.Body())
		a, _ := json.Marshal(in.CommandSet)
		b, _ := json.Marshal(again.CommandSet)
		if !ok || string(a) != string(b) || string(a) != set {
			t.Fatal(string(a), string(b))
		}
	}
	line := func(text string) string { return `{"migration":null,"commands":[` + text + `]}` }
	file := func(text string) string { return `{"migration":null,"commands":[],"fileCommands":` + text + `}` }
	for name, set := range map[string]string{
		"null":        `null`,
		"no list":     `{"migration":null}`,
		"null list":   `{"migration":null,"commands":null}`,
		"no field":    `{"commands":[]}`,
		"unknown":     `{"migration":null,"commands":[],"approved":true}`,
		"twice":       `{"migration":null,"commands":[],"commands":[]}`,
		"other case":  `{"Migration":null,"commands":[]}`,
		"no limit":    line(`{"text":"php a"}`),
		"zero":        line(`{"text":"php a","limit":0}`),
		"too long":    line(`{"text":"php a","limit":31}`),
		"words":       line(`{"text":"php a","limit":5,"words":["sh"]}`),
		"text twice":  line(`{"text":"php a","text":"php b","limit":5}`),
		"open quote":  line(`{"text":"php 'a","limit":5}`),
		"two lines":   line(`{"text":"php a\nphp b","limit":5}`),
		"empty":       line(`{"text":" ","limit":5}`),
		"eleven":      line(strings.TrimSuffix(strings.Repeat(`{"text":"php a","limit":5},`, 11), ",")),
		"big line":    line(`{"text":"` + strings.Repeat("a", 4097) + `","limit":5}`),
		"null files":  file(`null`),
		"file limit":  file(`[{"text":"php a","limit":31}]`),
		"file words":  file(`[{"text":"php a","limit":5,"words":["sh"]}]`),
		"file eleven": file(`[` + strings.TrimSuffix(strings.Repeat(`{"text":"php a","limit":5},`, 11), ",") + `]`),
		"long migrat": `{"migration":{"text":"php a","limit":61},"commands":[]}`,
	} {
		if _, ok := ParseDeployment(SaveCommands+"_preview", []byte(`{"commandSet":`+set+`}`)); ok {
			t.Error("accepted", name)
		}
	}
	if _, ok := ParseDeployment(SaveCommands+"_preview", []byte(`{}`)); ok {
		t.Error("accepted nothing")
	}
	// No other action can carry commands.
	if _, ok := ParseDeployment("update_preview", []byte(`{"digest":"sha256:`+strings.Repeat("a", 64)+`","commandSet":`+savedSet+`}`)); ok {
		t.Error("a deployment brought its own commands")
	}
}

func TestParseOmit(t *testing.T) {
	for list, want := range map[string]bool{"[0]": true, "[0,10]": true, "[]": false, "[1,1]": false, "[-1]": false, "[11]": false, `["1"]`: false, "[1.5]": false} {
		body := `{"digest":"sha256:` + strings.Repeat("a", 64) + `","omit":` + list + `}`
		if _, ok := ParseDeployment("update_preview", []byte(body)); ok != want {
			t.Error("update", list, ok)
		}
		body = `{"candidateId":"11111111-1111-4111-8111-111111111111","visibility":"local","omit":` + list + `}`
		if _, ok := ParseDeployment("stage-activate_preview", []byte(body)); ok != want {
			t.Error("stage-activate", list, ok)
		}
	}
}

// Saving always needs the password. Running what was approved does not, except
// after a migration with a bad or an unknown end.
func TestCommandPasswords(t *testing.T) {
	review := CommandReview{Set: 1, Approved: true, Commands: make([]PlannedCommand, 2)}
	for _, tc := range []struct {
		op            string
		migrate, asks bool
	}{
		{SaveCommands, false, true}, {"setup", false, true}, {"update", false, false}, {"update", true, true},
		{"activate", false, false}, {"stage-activate", false, false}, {"stage-promote", false, false}, {"stage-promote", true, true},
		{"setup-continue", false, false}, {"setup-continue", true, true},
	} {
		p := DeploymentPlan{Action: tc.op, Migrate: tc.migrate, CommandReview: review}
		if slices.Contains(Requires(p), "password") != tc.asks {
			t.Error(tc.op, tc.migrate, Requires(p))
		}
		v := Verification{Environment: "11111111-1111-4111-8111-111111111111", Operation: tc.op, Plan: strings.Repeat("a", 64)}
		if tc.asks && !v.Valid() {
			t.Error("cannot confirm", tc.op)
		}
	}
	if len(Requires(DeploymentPlan{Action: "setup"})) != 0 {
		t.Error("a setup without commands asks for the password")
	}
}

func TestSetupCommands(t *testing.T) {
	set := site.CommandSet{Migration: &site.Command{Text: "php glueful migrate:run", Limit: 15}, Commands: []site.Command{}}
	form := func() Setup {
		return Setup{Type: "php", Preset: GenericPHP, Access: "public", Domain: "store.test", Image: "ghcr.io/team/shop:1", Digest: "sha256:" + strings.Repeat("a", 64),
			Port: 8080, Health: "/", Folder: new(string), Memory: 512, Database: true, Commands: &set}
	}
	if bad := form().Valid(); bad.Code != "" {
		t.Fatal(bad)
	}
	for name, tc := range map[string]struct {
		change      func(*Setup)
		code, field string
	}{
		"no database":    {func(f *Setup) { f.Database = false }, "migration_target", FieldCommands},
		"own connection": {func(f *Setup) { f.Variables = []SetupVariable{{Name: "DB_HOST", Value: "x"}} }, "migration_target", ""},
		"empty":          {func(f *Setup) { f.Commands = &site.CommandSet{} }, "invalid", FieldCommands},
		"files": {func(f *Setup) {
			f.Commands = &site.CommandSet{Commands: set.Commands, Migration: set.Migration, Files: []site.Command{}}
		}, "invalid", FieldCommands},
		"broken": {func(f *Setup) { f.Commands = &site.CommandSet{Commands: []site.Command{{Text: "'", Limit: 5}}} }, "invalid", FieldCommands},
	} {
		f := form()
		tc.change(&f)
		if bad := f.Valid(); bad.Code != tc.code || bad.Field != tc.field {
			t.Errorf("%s: %+v", name, bad)
		}
	}
	f := form()
	f.Database, f.Commands = false, &site.CommandSet{Commands: []site.Command{{Text: "php glueful cache:clear", Limit: 5}}}
	if bad := f.Valid(); bad.Code != "" {
		t.Fatal("deploy commands need no database", bad)
	}
}
