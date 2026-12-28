// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type commandsManager interface {
	CommandSet(string) (inventory.SavedCommands, error)
	PreviewCommandSet(string, site.CommandSet) (host.CommandSetPlan, error)
	SaveCommandSet(context.Context, string, site.CommandSet, string) (int64, error)
}

func commandsCommand(args []string, out, errs io.Writer, m commandsManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		return invalid()
	}
	switch args[0] {
	case "show":
		if len(args) != 2 {
			return invalid()
		}
		saved, err := m.CommandSet(domain)
		if err != nil {
			return operationError(errs, err)
		}
		list, err := saved.List()
		if err != nil {
			return operationError(errs, err)
		}
		files, err := saved.FileList()
		if err != nil {
			return operationError(errs, err)
		}
		if len(list)+len(files) == 0 {
			fmt.Fprintln(out, domain, "runs no commands with a deployment.")
			return 0
		}
		fmt.Fprintf(out, "Commands of %s, version %d\n", domain, saved.Number)
		if !saved.Approved {
			fmt.Fprintln(out, "They came from a backup and do not run before you confirm them. Save them again in the dashboard or with site commands set.")
		}
		showFileCommands(out, files)
		showCommands(out, list)
		return 0
	case "set":
		set, confirm, ok := commandFlags(args[2:])
		if !ok {
			return invalid()
		}
		if !set.Empty() || len(set.Files) > 0 {
			if err := set.Valid(); err != nil {
				fmt.Fprintln(errs, err)
				return 2
			}
		}
		if confirm != "" {
			number, err := m.SaveCommandSet(context.Background(), domain, set, confirm)
			if err != nil {
				return operationError(errs, err)
			}
			fmt.Fprintf(out, "Version %d saved for %s. Nothing ran. It takes effect with the next deployment.\n", number, domain)
			return 0
		}
		p, err := m.PreviewCommandSet(domain, set)
		if err != nil {
			return operationError(errs, err)
		}
		if len(p.Commands) == 0 {
			fmt.Fprintf(out, "Preview only: deployments of %s will run no commands.\n", p.Domain)
		} else {
			fmt.Fprintf(out, "Preview only: every deployment of %s will run\n", p.Domain)
			showCommands(out, p.Commands)
		}
		if len(p.Files) > 0 {
			fmt.Fprintln(out, "Before each new version of its files starts, and after a changed variable, these commands create files:")
			showFileCommands(out, p.Files)
		}
		if p.Database != "" {
			fmt.Fprintf(out, "The migration can change every table of the database %s. A backup is made first.\n", p.Database)
		}
		fmt.Fprintf(out, "\nTo save, repeat the command with --confirm=%s\n", p.Token)
		return 0
	}
	return invalid()
}

// showCommands prints the words of each command, since no shell reads them.
func showCommands(out io.Writer, list []site.NumberedCommand) {
	for _, c := range list {
		name := fmt.Sprintf("Command %d", c.Number)
		if c.Number == 0 {
			name = "Migration"
		}
		fmt.Fprintf(out, "%s (at most %d min): %q\n", name, c.Limit, c.Words)
	}
}

func showFileCommands(out io.Writer, list []site.NumberedCommand) {
	for _, c := range list {
		fmt.Fprintf(out, "Creates files %d (at most %d min): %q\n", c.Number, c.Limit, c.Words)
	}
}

// commandFlags reads the lines in their order. A limit belongs to the line
// before it.
func commandFlags(args []string) (set site.CommandSet, confirm string, ok bool) {
	invalid := errors.New("invalid command")
	set.Commands = []site.Command{}
	var last *site.Command
	flags := flag.NewFlagSet("commands", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	none := flags.Bool("none", false, "run no commands")
	flags.StringVar(&confirm, "confirm", "", "confirmation from the preview")
	flags.Func("migration", "command that changes the tables", func(text string) error {
		if set.Migration != nil {
			return invalid
		}
		set.Migration = &site.Command{Text: text, Limit: 15}
		last = set.Migration
		return nil
	})
	flags.Func("command", "command after the migration", func(text string) error {
		set.Commands = append(set.Commands, site.Command{Text: text, Limit: 5})
		last = &set.Commands[len(set.Commands)-1]
		return nil
	})
	flags.Func("file-command", "command that creates files, of a site from files", func(text string) error {
		set.Files = append(set.Files, site.Command{Text: text, Limit: 5})
		last = &set.Files[len(set.Files)-1]
		return nil
	})
	noFiles := flags.Bool("no-file-commands", false, "run no commands that create files")
	flags.Func("limit", "minutes for the command before it", func(text string) error {
		n, err := strconv.Atoi(text)
		if err != nil || last == nil || n < 1 {
			return invalid
		}
		last.Limit, last = n, nil
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return set, "", false
	}
	if *noFiles {
		if set.Files != nil {
			return set, "", false
		}
		set.Files = []site.Command{}
	}
	return set, confirm, *none == set.Empty()
}
