// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Setting is one variable. Visible says that its value may be read again. It
// is never set for a secret, or for a value saved while the dashboard still
// said that nobody can read it.
type Setting struct {
	Value                  string
	Secret, Unset, Visible bool
}
type Environment struct {
	UploadDir    string
	Values, Mask []string
	// Whether the container gets the socket of each database server.
	Postgres, MySQL bool
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

var ErrSettingsLimit = errors.New("environment exceeds 128 KiB")

func ValidateChanges(batch map[string]Setting) error {
	if len(batch) == 0 || len(batch) > 512 {
		return errors.New("expected 1 to 512 settings")
	}
	size := 0
	for k, v := range batch {
		if !variableName.MatchString(k) || !utf8.ValidString(v.Value) || strings.ContainsAny(v.Value, "\x00\r\n") || len(v.Value) > 65535 {
			return errors.New("invalid setting name or value")
		}
		size += len(k) + len(v.Value) + 2
	}
	if size > 128<<10 {
		return ErrSettingsLimit
	}
	return nil
}
