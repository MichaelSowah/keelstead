// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
)

const inventoryUsage = "keelstead inventory upgrade --to=26 [--backup=UUID]"

type inventoryUpgrader interface {
	UpgradeInventory(context.Context, string, func() (string, error), func(host.Receipt) error) (bool, error)
}

func inventoryTTY() (io.ReadWriteCloser, error) {
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}

func inventoryCommand(args []string, out, errs io.Writer, m inventoryUpgrader, openTTY func() (io.ReadWriteCloser, error)) int {
	flags := flag.NewFlagSet("inventory upgrade", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var target, id string
	// Never silently replace an earlier backup ID or target.
	flags.Func("to", "target schema", func(v string) error {
		if target != "" || v != "26" {
			return errors.New("expected --to=26")
		}
		target = v
		return nil
	})
	flags.Func("backup", "host backup UUID", func(v string) error {
		if id != "" || !backup.ValidID(v) {
			return errors.New("expected one backup UUID")
		}
		id = v
		return nil
	})
	if len(args) < 1 || args[0] != "upgrade" || flags.Parse(args[1:]) != nil || flags.NArg() != 0 || target == "" {
		fmt.Fprintln(errs, "usage:", inventoryUsage)
		return 2
	}
	// Open lazily so a completed upgrade can be checked without a terminal.
	// Always read confirmation from the controlling terminal, never a pipe.
	var tty io.ReadWriteCloser
	var reader *bufio.Reader
	defer func() {
		if tty != nil {
			tty.Close()
		}
	}()
	prompt := func(message string) (string, error) {
		if tty == nil {
			var e error
			tty, e = openTTY()
			if e != nil {
				return "", errors.New("inventory upgrade requires an interactive terminal")
			}
			reader = bufio.NewReader(tty)
		}
		if _, e := fmt.Fprint(tty, message); e != nil {
			return "", e
		}
		line, e := reader.ReadString('\n')
		if e != nil {
			return "", errors.New("inventory upgrade cancelled")
		}
		return strings.TrimSpace(line), nil
	}
	changed, err := m.UpgradeInventory(context.Background(), id, func() (string, error) {
		return prompt("Full host backup UUID: ")
	}, func(r host.Receipt) error {
		text := fmt.Sprintf("Server %s\nVerified full backup %s from %s\nUpgrade inventory from schema 25 to 26?\nOlder binaries cannot read schema 26. Downgrade requires restoring the pre-upgrade backup and matching rollback set.\nContinue? [y/N] ", r.ServerID, r.ID, r.Completed.UTC().Format(time.RFC3339))
		reply, e := prompt(text)
		if e != nil {
			return e
		}
		if !strings.EqualFold(reply, "y") && !strings.EqualFold(reply, "yes") {
			return errors.New("inventory upgrade cancelled")
		}
		return nil
	})
	if err != nil {
		return operationError(errs, err)
	}
	if changed {
		fmt.Fprintln(out, "Inventory upgraded from schema 25 to 26.")
	} else {
		fmt.Fprintln(out, "Inventory already at schema 26.")
	}
	return 0
}
