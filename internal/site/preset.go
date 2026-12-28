// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import "path"

// Preset are values that a form gets for a known kind of project from files.
// All of them can be changed, except the links, which are part of the files.
type Preset struct {
	Root, Health string
	Folders      []PresetFolder
	Files        []Command // The commands that create files.
	Migration    *Command
	Variables    map[string]string
	Links        []PresetLink
}

// PresetFolder is a writable folder with the subfolders that are left out of
// backups and copies.
type PresetFolder struct {
	Folder
	LeaveOut []string
}

// PresetLink is a link in the files. Target is relative to its folder.
type PresetLink struct{ Path, Target string }

// LaravelPreset returns new values with each call.
func LaravelPreset() Preset {
	return Preset{
		Root: "public", Health: "/up",
		Folders: []PresetFolder{
			{Folder{Path: "storage", Kept: true}, []string{"framework/sessions", "framework/cache", "logs"}},
			{Folder{Path: "bootstrap/cache"}, []string{}},
		},
		Files:     []Command{{Text: "php artisan package:discover", Limit: 5}},
		Migration: &Command{Text: "php artisan migrate --force", Limit: 15},
		// The pages that view:cache compiles belong to the version. In storage
		// they would stay after a rollback, and /tmp is empty in each container.
		Variables: map[string]string{"VIEW_COMPILED_PATH": ProjectFolder + "/bootstrap/cache/views"},
		// "php artisan storage:link" cannot write here.
		Links: []PresetLink{{"public/storage", "../storage/app/public"}},
	}
}

// AddLinks adds the links of a preset to files that are not published yet. It
// leaves out one whose name is taken or whose folder is not there.
func (p Preset) AddLinks(has func(name string) bool, add func(name, target string) error) error {
	for _, l := range p.Links {
		if has(l.Path) || !has(path.Dir(l.Path)) {
			continue
		}
		if err := add(l.Path, l.Target); err != nil {
			return err
		}
	}
	return nil
}
