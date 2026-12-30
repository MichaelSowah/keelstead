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
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/keelstead/keelstead/internal/dotenv"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

// maxImport is as much as the variables of one site can hold.
const maxImport = 128 << 10

// importEnv reads a .env file the way PHP applications do. It saves nothing
// when a line would be left out, and prints names and lines but no value.
func importEnv(in io.Reader, errs io.Writer) (map[string]site.Setting, error) {
	data, err := io.ReadAll(io.LimitReader(in, maxImport+1))
	if err != nil || len(data) > maxImport || !utf8.Valid(data) {
		return nil, errors.New("invalid input or import too large")
	}
	entries, notes := dotenv.Parse(string(data))
	batch := map[string]site.Setting{}
	for _, v := range entries {
		batch[v.Name] = site.Setting{Value: v.Value, Secret: true}
	}
	incomplete := false
	for _, n := range notes {
		about := ""
		switch n.Kind {
		case dotenv.Unreadable:
			about = "this is not a line of a .env file."
		case dotenv.BadName:
			about = "a name needs letters, numbers and underscores, and starts with a letter or an underscore."
		case dotenv.Large:
			about = "the names that this line refers to make its value too long."
		case dotenv.Multiline:
			about = n.Name + " has more than one line, which a variable cannot hold."
		case dotenv.Repeated:
			about = n.Name + " was set before. This value counts."
		case dotenv.Cut:
			about = "the value of " + n.Name + " ends at the #. Put it in quotes to keep the rest."
		case dotenv.Unresolved:
			about = n.Name + " refers to a name that is not set above it."
		}
		incomplete = incomplete || n.Kind == dotenv.Unreadable || n.Kind == dotenv.BadName || n.Kind == dotenv.Large || n.Kind == dotenv.Multiline
		fmt.Fprintf(errs, "Line %d: %s\n", n.Line, about)
	}
	if incomplete {
		fmt.Fprintln(errs, "Nothing was saved. Correct these lines, or use --literal to take every line as it is.")
		return nil, errIncomplete
	}
	for _, v := range entries {
		if dotenv.Own(v.Value) {
			fmt.Fprintf(errs, "Line %d: %s names the computer itself. Inside a site that is its own container.\n", v.Line, v.Name)
		}
	}
	return batch, site.ValidateChanges(batch)
}

var errIncomplete = errors.New("some lines cannot be saved")

// importLiteral takes everything after the = as it is.
func importLiteral(in io.Reader) (map[string]site.Setting, error) {
	r := &io.LimitedReader{R: in, N: maxImport + 1}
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
		if len(args) == 4 && args[2] == "--stdin" && args[3] == "--literal" {
			batch, err = importLiteral(in)
		} else if len(args) == 3 && args[2] == "--stdin" {
			batch, err = importEnv(in, errs)
		} else {
			return invalid()
		}
		if errors.Is(err, errIncomplete) {
			return 2
		}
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
	if args[0] == "import" {
		fmt.Fprintf(out, "Saved %d variables.\n", len(batch))
		if s, _, e := m.Settings(domain); e == nil && s.Database.ID != "" && s.ConnectionNames(s.Database.Engine, nil) != nil && s.ConnectionNames(s.Database.Engine, batch) == nil {
			fmt.Fprintln(errs, "The imported database variables replace the connection that Keelstead supplies.")
		}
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
