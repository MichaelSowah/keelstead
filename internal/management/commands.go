// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// FieldCommands names the commands of a form in a refusal.
const FieldCommands = "commandSet"

// SaveCommands is the action that approves a new set of commands. It is the
// only one, so it always asks for the password.
const SaveCommands = "commands-save"

// commandsAction reports a body that can hold commands.
func commandsAction(action string) bool {
	action = strings.TrimSuffix(action, "_preview")
	return action == SaveCommands || action == SaveCron || action == SaveWorker || action == SaveFolders
}

// CommandState is the newest set of a site. Approved is false after a restore,
// until somebody saves the set again. Upgrade is the command that makes room
// for commands on an older server, and then nothing else is set.
type CommandState struct {
	Set       int64         `json:"set"`
	Approved  bool          `json:"approved"`
	Saved     string        `json:"saved,omitempty"`
	Migration *CommandLine  `json:"migration"`
	Commands  []CommandLine `json:"commands"`
	// Files are the commands that create files. A site that runs finished images
	// has no such field, and an empty list means that there are none.
	Files     []CommandLine `json:"fileCommands,omitzero"`
	Database  string        `json:"database,omitempty"`
	CISkipped bool          `json:"ci_skipped_commands,omitempty"`
	Upgrade   string        `json:"upgrade,omitempty"`
}

// CommandLine is one saved command. Missing means that the version online has
// no such program, and false also when nobody could look.
type CommandLine struct {
	Text    string   `json:"text"`
	Words   []string `json:"words"`
	Limit   int      `json:"limit"`
	Missing bool     `json:"missing"`
}

// CommandResult is one command of a deployment. State is waiting, running,
// done, skipped, command_failed, command_timeout, command_unknown or
// program_missing. Duration is in seconds. Output is only set in the read of
// one job, and Cut says that its beginning is missing. File marks a command that
// creates files. These come first and count from 1 on their own.
type CommandResult struct {
	Position  int      `json:"position"`
	File      bool     `json:"fileCommand,omitempty"`
	Migration bool     `json:"migration"`
	Text      string   `json:"text"`
	Words     []string `json:"words"`
	State     string   `json:"state"`
	ExitCode  *int     `json:"exitCode,omitempty"`
	StartedAt string   `json:"startedAt,omitempty"`
	Duration  *int64   `json:"duration,omitempty"`
	Output    string   `json:"output,omitempty"`
	Cut       bool     `json:"outputCut,omitempty"`
}

// CISkipped says that a version came from CI, which runs no commands.
const CISkipped = "ci_skipped_commands"

// CommandReview is the part of a review about the saved commands of a site. It
// is empty for a deployment that runs none.
type CommandReview struct {
	// Set is the number of the reviewed set. Approved is false after a restore,
	// until somebody confirms it with the password.
	Set      int64            `json:"set,omitempty"`
	Approved bool             `json:"approved,omitempty"`
	Commands []PlannedCommand `json:"commands,omitempty"`
	// The migration needs a backup that is made first.
	BackupRequired bool `json:"backupRequired,omitempty"`
	// The last migration failed or nobody knows its end.
	RetryMigration bool `json:"retryMigration,omitempty"`
	// Put online runs nothing. The saved commands are others than those that
	// this version ran, and run with the next deployment.
	CommandsChanged bool `json:"commandsChanged,omitempty"`
}

// PlannedCommand is one saved command as a deployment would run it. Position
// is 0 for the migration, and is what omit names. File marks a command that
// creates files, with positions of its own. Nobody can omit one.
type PlannedCommand struct {
	Position  int      `json:"position"`
	File      bool     `json:"fileCommand,omitempty"`
	Migration bool     `json:"migration"`
	Text      string   `json:"text"`
	Words     []string `json:"words"`
	Limit     int      `json:"limit"`
	Include   bool     `json:"include"`
	// It ended well before with the same code and database. It still runs again,
	// unless somebody leaves it out.
	Finished bool `json:"finished,omitempty"`
	// The version online has no such program. Only the review of a save says so.
	Missing bool `json:"missing,omitempty"`
}

// parseCommandSet reads {migration, commands} as strictly as every other body.
// The migration is null when there is none. Without fileCommands the saved ones
// stay as they are. What a line means is checked by site.CommandSet.
func parseCommandSet(raw []byte) (set site.CommandSet, ok bool) {
	var wire struct {
		Migration json.RawMessage   `json:"migration"`
		Commands  []json.RawMessage `json:"commands"`
		Files     []json.RawMessage `json:"fileCommands"`
	}
	f := exactFields(raw, MaxSetup, &wire, "migration")
	files := f["fileCommands"]
	delete(f, "fileCommands")
	if len(f) != 2 || !f["migration"] || !f["commands"] || wire.Commands == nil || files != (wire.Files != nil) {
		return set, false
	}
	line := func(raw []byte) (c site.Command, ok bool) {
		k := exactFields(raw, MaxSetup, &c)
		return c, len(k) == 2 && k["text"] && k["limit"]
	}
	if string(wire.Migration) != "null" {
		c, ok := line(wire.Migration)
		if !ok {
			return set, false
		}
		set.Migration = &c
	}
	lines := func(raws []json.RawMessage) (list []site.Command, ok bool) {
		list = make([]site.Command, 0, len(raws))
		for _, raw := range raws {
			c, ok := line(raw)
			if !ok {
				return nil, false
			}
			list = append(list, c)
		}
		return list, true
	}
	if set.Commands, ok = lines(wire.Commands); !ok {
		return set, false
	}
	if files {
		if set.Files, ok = lines(wire.Files); !ok {
			return set, false
		}
	}
	return set, set.Valid() == nil
}

// validOmit accepts each command once. An empty list means none, and is left
// out of the body instead.
func validOmit(list []int) bool {
	for i, n := range list {
		if n < 0 || n > site.MaxDeployCommands || slices.Contains(list[:i], n) {
			return false
		}
	}
	return len(list) > 0
}

// selectedCommands replaces what encoding/json accepted in a body by what the
// strict reader accepts.
func selectedCommands(raw []byte, in *Selection) bool {
	var wire struct {
		Set json.RawMessage `json:"commandSet"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return false
	}
	set, ok := parseCommandSet(wire.Set)
	in.CommandSet = &set
	return ok
}
