// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Setting is one variable. Visible says that its value may be read again. It
// is never set for a secret, or for a value saved while the dashboard still
// said that nobody can read it.
//
// Link is there instead of a value. It names a variable that Keelstead supplies
// for the main database of the site, and the application gets the value of that
// one as it is when it starts. So it follows a new password, and a copy of the
// site uses its own database. A linked setting is always secret.
type Setting struct {
	Value                  string
	Secret, Unset, Visible bool
	Link                   string
}

// linkMark starts the sealed text of a link. No value can hold it.
const linkMark = "\x00link:"

// Sealed is what to encrypt for a setting.
func (v Setting) Sealed() []byte {
	if v.Link != "" {
		return []byte(linkMark + v.Link)
	}
	return []byte(v.Value)
}

// Unseal takes back what Sealed returned.
func (v Setting) Unseal(data []byte) Setting {
	v.Value, v.Link = string(data), ""
	if name, linked := strings.CutPrefix(v.Value, linkMark); linked {
		v.Value, v.Link = "", name
	}
	return v
}

// Linked reports whether a setting that was read without its value has a link.
func (v Setting) Linked() bool { return v.Secret && v.Visible }

type Environment struct {
	UploadDir    string
	Values, Mask []string
	// Whether the container gets the socket of each database server.
	Postgres, MySQL bool
	// Input is what a one-off command reads. It is nowhere in the record of its
	// container, so it is the place for a secret.
	Input []byte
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
		if v.Link != "" && (v.Value != "" || !v.Secret || v.Unset || !slices.Contains(namesOn(MySQL), v.Link) || slices.Contains(namesOn(MySQL), k) || Reserved(k) || k == AddressVariable) {
			return errors.New("invalid link to a database variable")
		}
		size += len(k) + len(v.Value) + 2
	}
	if size > 128<<10 {
		return ErrSettingsLimit
	}
	return nil
}
