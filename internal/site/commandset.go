// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"time"
)

// LaravelMigration is what the Laravel preset fills in.
const LaravelMigration = "php artisan migrate --force"

const (
	// MaxDeployCommands does not count the migration.
	MaxDeployCommands = 10

	migrationMinutes = 60
	commandMinutes   = 30
)

var (
	CommandsUpgrade = errors.New("saved commands require inventory schema 32; run keelstead inventory upgrade --to=32 first")

	errCommandLimit  = errors.New("a migration may take 1 to 60 minutes and a deploy command 1 to 30")
	errCommandNumber = errors.New("save at most 10 deploy commands")
)

// Command is one saved line. Only the line is kept, never its words: what a
// person approved is what they read, and the words always follow from it.
type Command struct {
	Text string `json:"text"`
	// Limit is in minutes.
	Limit int `json:"limit"`
}

// CommandSet is what runs once with every new version of a site.
type CommandSet struct {
	Migration *Command  `json:"migration"`
	Commands  []Command `json:"commands"`
}

// NumberedCommand has the number under which its result is recorded. The
// migration is 0 and the deploy commands start at 1.
type NumberedCommand struct {
	Number int
	Words  []string
	Command
}

func (c Command) Duration() time.Duration { return time.Duration(c.Limit) * time.Minute }

func (c CommandSet) Empty() bool { return c.Migration == nil && len(c.Commands) == 0 }

func (c CommandSet) Valid() error {
	_, err := c.List()
	return err
}

// List returns the commands in the order in which they run.
func (c CommandSet) List() ([]NumberedCommand, error) {
	if len(c.Commands) > MaxDeployCommands {
		return nil, errCommandNumber
	}
	var out []NumberedCommand
	add := func(number, limit int, v Command) error {
		if v.Limit < 1 || v.Limit > limit {
			return errCommandLimit
		}
		words, err := CommandWords(v.Text)
		if err == nil {
			out = append(out, NumberedCommand{number, words, v})
		}
		return err
	}
	if c.Migration != nil {
		if err := add(0, migrationMinutes, *c.Migration); err != nil {
			return nil, err
		}
	}
	for i, v := range c.Commands {
		if err := add(i+1, commandMinutes, v); err != nil {
			return nil, err
		}
	}
	return out, nil
}
