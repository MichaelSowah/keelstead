// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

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
