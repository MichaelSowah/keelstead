// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// quoted makes a name an identifier. Without the quotes, a name such as order
// is a word of SQL.
func quoted(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// Free reports site.ErrNameTaken when the server already has a database or a
// login with one of these names, whoever made it.
func Free(ctx context.Context, c site.DatabaseChoice) error {
	c, err := c.Complete()
	if err != nil {
		return err
	}
	out, err := sql(ctx, "postgres", "postgres", "", fmt.Sprintf(`SELECT EXISTS(SELECT FROM pg_database WHERE datname='%s'),EXISTS(SELECT FROM pg_roles WHERE rolname='%s'),EXISTS(SELECT FROM pg_roles WHERE rolname='%s');`, c.Name, c.Owner, c.App))
	if err != nil {
		return err
	}
	taken := strings.Split(out, "|")
	if len(taken) != 3 {
		return errors.New("unexpected answer about database names")
	}
	return c.Taken(taken[0] != "f", taken[1] != "f", taken[2] != "f")
}

// mentions reports whether access rules outside a database's own block name
// it or its logins. A generated name cannot be part of another word. A chosen
// one can, so it is compared whole and only where such a name belongs.
func mentions(data string, d site.Database) bool {
	if strings.Contains(data, d.ID) {
		return true
	}
	if d.Real == "" {
		return strings.Contains(strings.ToLower(data), d.Physical())
	}
	for line := range strings.Lines(strings.ReplaceAll(data, "\\\n", "")) {
		fields := hbaFields(line)
		if len(fields) > 1 && slices.Contains(fields[1], d.Physical()) ||
			len(fields) > 2 && (slices.Contains(fields[2], d.Role(false)) || slices.Contains(fields[2], d.Role(true))) {
			return true
		}
	}
	return false
}

// hbaFields splits one line as PostgreSQL does: fields by spaces, each a list
// by commas, with optional quotes and a comment at the end.
func hbaFields(line string) (fields [][]string) {
	var word strings.Builder
	var list []string
	inside, open := false, false
	next := func() {
		if open {
			list = append(list, strings.TrimPrefix(strings.ToLower(word.String()), "+"))
			word.Reset()
			open = false
		}
	}
	comma := false
	for _, r := range line {
		switch {
		case r == '"':
			inside, open, comma = !inside, true, false
		case inside:
			word.WriteRune(r)
		case r == '#':
			next()
			if list != nil {
				fields = append(fields, list)
			}
			return fields
		case r == ',':
			next()
			comma = true
		case strings.ContainsRune(" \t\r\n", r):
			next()
			if list != nil && !comma {
				fields = append(fields, list)
				list = nil
			}
		default:
			word.WriteRune(r)
			open, comma = true, false
		}
	}
	next()
	if list != nil {
		fields = append(fields, list)
	}
	return fields
}
