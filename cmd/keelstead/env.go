// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func importEnv(in io.Reader) (map[string]site.Setting, error) {
	r := &io.LimitedReader{R: in, N: 131073}
	scan := bufio.NewScanner(r)
	batch := map[string]site.Setting{}
	for scan.Scan() {
		line := scan.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		_, dup := batch[k]
		if !ok || dup {
			return nil, errors.New("invalid or duplicate entry")
		}
		batch[k] = site.Setting{Value: v, Secret: true}
	}
	if r.N == 0 || scan.Err() != nil {
		return nil, errors.New("invalid input or import too large")
	}
	return batch, site.ValidateChanges(batch)
}

func envCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int {
		fmt.Fprintln(errs, "Invalid environment arguments or input. See keelstead help.")
		return 2
	}
	if len(args) < 2 {
		return invalid()
	}
	domain, err := site.Domain(args[1])
	if err != nil {
		return invalid()
	}
	batch := map[string]site.Setting{}
	switch args[0] {
	case "list":
		if len(args) != 2 {
			return invalid()
		}
		s, values, e := m.Settings(domain)
		if e != nil {
			return operationError(errs, e)
		}
		fmt.Fprintf(out, "Active: %d  Latest: %d  Pending: %t\n", s.Active.Config, s.Config, s.Config != s.Active.Config)
		controls := s.StagingControls()
		for _, k := range slices.Sorted(maps.Keys(controls)) {
			if _, stored := values[k]; stored {
				fmt.Fprintf(out, "%s=%s (managed, stored value masked)\n", k, controls[k])
				delete(values, k)
				continue
			}
			fmt.Fprintf(out, "%s=%s (managed)\n", k, controls[k])
		}
		for _, k := range slices.Sorted(maps.Keys(values)) {
			fmt.Fprintf(out, "%s=********\n", k)
		}
		return 0
	case "set":
		if len(args) == 3 {
			k, v, ok := strings.Cut(args[2], "=")
			if !ok {
				return invalid()
			}
			batch[k] = site.Setting{Value: v, Visible: true}
		} else if len(args) == 4 && args[3] == "--secret" {
			f, ok := in.(*os.File)
			if !ok || !term.IsTerminal(int(f.Fd())) {
				fmt.Fprintln(errs, "A terminal is required. Use env import --stdin for automation.")
				return 2
			}
			fmt.Fprint(errs, "Secret: ")
			data, e := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(errs)
			if e != nil {
				return invalid()
			}
			batch[args[2]] = site.Setting{Value: string(data), Secret: true}
		} else {
			return invalid()
		}
	case "unset":
		if len(args) != 3 {
			return invalid()
		}
		batch[args[2]] = site.Setting{Unset: true}
	case "import":
		if len(args) != 3 || args[2] != "--stdin" {
			return invalid()
		}
		batch, err = importEnv(in)
		if err != nil {
			return invalid()
		}
	default:
		return invalid()
	}
	if site.ValidateChanges(batch) != nil {
		return invalid()
	}
	rev, err := m.ChangeSettings(domain, batch)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Pending configuration %d. Deploy or restart to apply.\n", rev)
	return 0
}

func operationError(w io.Writer, err error) int {
	fmt.Fprintln(w, err)
	if errors.Is(err, host.ErrPending) {
		return 3
	}
	return 1
}
