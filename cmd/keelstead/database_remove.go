// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/host"
)

type databaseRemover interface {
	RemoveDatabase(ctx context.Context, domain, name, version string, confirm func(host.DatabaseRemoval) error) (host.DatabaseRemoval, error)
}

func confirmRemoval(p host.DatabaseRemoval, open func() (io.ReadWriteCloser, error)) error {
	tty, err := open()
	if err != nil {
		return errors.New("removing a database requires an interactive terminal")
	}
	defer tty.Close()
	fmt.Fprintf(tty, "Remove database %s (%s) of %s. This cannot be undone.\n", p.Database.Name, p.Database.Physical(), p.Domain)
	if p.Continuing {
		fmt.Fprintln(tty, "An earlier removal stopped halfway. This finishes it. Keelstead first checks its backup, or makes a new one.")
	} else {
		if p.Bytes > 0 {
			fmt.Fprintf(tty, "Size: %.1f MB\n", float64(p.Bytes)/1e6)
		}
		if len(p.Users) > 0 {
			fmt.Fprintln(tty, "Users that lose access:", strings.Join(p.Users, ", "))
		}
		if len(p.Variables) > 0 {
			fmt.Fprintln(tty, "Variables the site loses at its next start:", strings.Join(p.Variables, ", "))
		}
		fmt.Fprintln(tty, "From now on nobody can use this database. Keelstead then makes and checks a backup of the site. If that fails, the database opens again and nothing is removed.")
	}
	fmt.Fprint(tty, "Type the name of the database to remove it: ")
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil || strings.TrimSuffix(line, "\n") != p.Database.Name {
		return errors.New("the name did not match; nothing was removed")
	}
	return nil
}

func removeDatabaseCommand(domain, name string, out, errs io.Writer, m databaseRemover, open func() (io.ReadWriteCloser, error)) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	p, err := m.RemoveDatabase(ctx, domain, name, version, func(p host.DatabaseRemoval) error { return confirmRemoval(p, open) })
	if p.Backup != "" {
		fmt.Fprintln(out, "Backup:", p.Backup)
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Database %s removed. Restart the site so that it stops using the old variables:\nkeelstead site restart %s\n", p.Database.Name, p.Domain)
	return 0
}
