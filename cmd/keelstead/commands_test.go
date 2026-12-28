// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type fakeCommands struct {
	saved inventory.SavedCommands
	set   site.CommandSet
	token string
	fail  error
}

func (f *fakeCommands) CommandSet(string) (inventory.SavedCommands, error) { return f.saved, f.fail }

func (f *fakeCommands) PreviewCommandSet(domain string, set site.CommandSet) (host.CommandSetPlan, error) {
	list, _ := set.List()
	files, _ := set.FileList()
	p := host.CommandSetPlan{Domain: domain, Commands: list, Files: files, Token: "abc"}
	if set.Migration != nil {
		p.Database = "store"
	}
	return p, f.fail
}

func (f *fakeCommands) SaveCommandSet(_ context.Context, _ string, set site.CommandSet, token string) (int64, error) {
	if f.fail == nil {
		f.set, f.token = set, token
	}
	return 4, f.fail
}

func TestCommandsCommand(t *testing.T) {
	f := &fakeCommands{}
	run := func(want int, args []string, parts ...string) {
		t.Helper()
		var out, errs bytes.Buffer
		if code := commandsCommand(args, &out, &errs, f); code != want {
			t.Fatal(args, code, errs.String())
		}
		for _, part := range parts {
			if text := out.String() + errs.String(); !strings.Contains(text, part) {
				t.Errorf("%q: no %q in %q", args, part, text)
			}
		}
	}
	const domain = "shop.example.com"
	run(0, []string{"show", domain}, "runs no commands")
	set := []string{"set", domain, "--migration=php artisan migrate --force", "--limit=30", "--command=php artisan cache:clear", `--command=php "two words"`, "--limit", "10"}
	run(0, set, "Preview only", `Migration (at most 30 min): ["php" "artisan" "migrate" "--force"]`, `Command 1 (at most 5 min)`, `Command 2 (at most 10 min): ["php" "two words"]`, "database store", "--confirm=abc")
	if f.token != "" {
		t.Fatal("a preview saved")
	}
	run(0, append(set, "--confirm=abc"), "Version 4 saved", "Nothing ran")
	if f.token != "abc" || f.set.Migration.Limit != 30 || len(f.set.Commands) != 2 || f.set.Commands[0].Limit != 5 || f.set.Commands[1].Limit != 10 {
		t.Fatalf("%+v", f)
	}
	run(0, []string{"set", domain, "--none", "--confirm=abc"}, "Version 4 saved")
	if !f.set.Empty() {
		t.Fatal(f.set)
	}
	f.saved = inventory.SavedCommands{Number: 3, CommandSet: site.CommandSet{Commands: []site.Command{{Text: "php a", Limit: 5}}}}
	run(0, []string{"show", domain}, "version 3", "came from a backup", `Command 1 (at most 5 min): ["php" "a"]`)
	run(0, []string{"set", domain, "--none", "--file-command=php artisan package:discover", "--limit=7", "--confirm=abc"}, "Version 4 saved")
	if len(f.set.Files) != 1 || f.set.Files[0].Limit != 7 || !f.set.Empty() {
		t.Fatal(f.set)
	}
	run(0, []string{"set", domain, "--none", "--file-command=php a"}, "these commands create files", `Creates files 1 (at most 5 min): ["php" "a"]`)
	run(0, []string{"set", domain, "--none", "--no-file-commands", "--confirm=abc"}, "Version 4 saved")
	if f.set.Files == nil || len(f.set.Files) != 0 {
		t.Fatal(f.set)
	}
	f.saved = inventory.SavedCommands{Number: 3, Approved: true, CommandSet: site.CommandSet{Files: []site.Command{{Text: "php a", Limit: 5}}}}
	run(0, []string{"show", domain}, `Creates files 1 (at most 5 min): ["php" "a"]`)
	for _, args := range [][]string{{"set", domain, "--none", "--no-file-commands", "--file-command=php a"}, {"set", domain, "--file-command=php a"}, {}, {"show"}, {"show", domain, "x"}, {"set", domain}, {"run", domain}, {"set", domain, "--limit=5", "--none"},
		{"set", domain, "--none", "--command=php a"}, {"set", domain, "--command=php a", "--limit=5", "--limit=6"}, {"set", domain, "--command=php a", "--limit=0"},
		{"set", domain, "--migration=php a", "--migration=php b"}, {"set", domain, "--command=php a", "more"}} {
		run(2, args, "keelstead site commands set DOMAIN --none")
	}
	run(2, []string{"set", domain, "--command=php 'a"})
	run(2, []string{"set", domain, "--command=php a", "--limit=31"})
	f.fail = errors.New("no such site")
	run(1, []string{"show", domain}, "no such site")
	run(1, []string{"set", domain, "--none"}, "no such site")
	run(1, []string{"set", domain, "--none", "--confirm=abc"}, "no such site")
}
