// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

// FieldCommands names the commands of a form in a refusal.
const FieldCommands = "commands"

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
// is 0 for the migration, and is what omit names.
type PlannedCommand struct {
	Position  int      `json:"position"`
	Migration bool     `json:"migration"`
	Text      string   `json:"text"`
	Words     []string `json:"words"`
	Limit     int      `json:"limit"`
	Include   bool     `json:"include"`
}

// parseCommandSet reads {migration, commands} as strictly as every other body.
// The migration is null when there is none. What a line means is checked by
// site.CommandSet.
func parseCommandSet(raw []byte) (set site.CommandSet, ok bool) {
	var wire struct {
		Migration json.RawMessage   `json:"migration"`
		Commands  []json.RawMessage `json:"commands"`
	}
	f := exactFields(raw, MaxSetup, &wire, "migration")
	if len(f) != 2 || !f["migration"] || !f["commands"] || wire.Commands == nil {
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
	for _, raw := range wire.Commands {
		c, ok := line(raw)
		if !ok {
			return set, false
		}
		set.Commands = append(set.Commands, c)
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
