// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// Facts are what the database of a WordPress says about it. The site writes all of
// it, so every text is only one to show.
type Facts struct {
	Title, Email string
	Stylesheet   string
	Template     string
	// Plugins are the main files of those that are switched on, such as
	// woocommerce/woocommerce.php.
	Plugins []string
	// Administrators are the login names of up to 50 people, the oldest first.
	Administrators []string
}

// The names of the values that a Facts is made from.
const (
	FactTitle   = "blogname"
	FactPlugins = "active_plugins"
	FactNetwork = "active_sitewide_plugins"
	FactEmail   = "user_email"
	FactTheme   = "stylesheet"
	FactParent  = "template"
	// FactAdministrator stands before each name, so there are many.
	FactAdministrator = "administrator"
)

// ReadFacts takes the values as they are in the database.
func ReadFacts(values map[string]string) Facts {
	f := Facts{Title: line(html.UnescapeString(values[FactTitle]), 200), Email: line(values[FactEmail], 100), Stylesheet: line(values[FactTheme], 200), Template: line(values[FactParent], 200)}
	f.Plugins = append(phpStrings(values[FactPlugins]), phpStrings(values[FactNetwork])...)
	return f
}

// LoginName reports whether a name can be shown and sent back as it is.
func LoginName(s string) bool { return s != "" && line(s, 60) == s }

// Active says whether a plugin is switched on, or a theme in use.
func (f Facts) Active(p Part) bool {
	if p.Kind == Theme {
		return p.ID == f.Stylesheet || p.ID == f.Template
	}
	for _, file := range f.Plugins {
		if file == p.ID || strings.HasPrefix(file, p.ID+"/") {
			return true
		}
	}
	return false
}

// TablePrefix is what config.php makes of the variable WORDPRESS_PREFIX.
func TablePrefix(value string) string {
	if value = notWord.ReplaceAllString(value, ""); value != "" {
		return value
	}
	return "wp_"
}

var notWord = regexp.MustCompile(`[^A-Za-z0-9_]`)

// phpStrings finds the strings of a list that PHP has written with serialize. It
// stops at anything else than strings, numbers and lists.
func phpStrings(text string) (out []string) {
	for text != "" && len(out) < 5000 {
		switch {
		case text[0] == '}':
			text = text[1:]
		case strings.HasPrefix(text, "s:"):
			size, rest, ok := strings.Cut(text[2:], `:"`)
			n, err := strconv.Atoi(size)
			if !ok || err != nil || n < 0 || n > len(rest)-2 || rest[n:n+2] != `";` {
				return out
			}
			out, text = append(out, rest[:n]), rest[n+2:]
		default:
			at := phpOther.FindStringIndex(text)
			if at == nil {
				return out
			}
			text = text[at[1]:]
		}
	}
	return out
}

var phpOther = regexp.MustCompile(`^(?:a:[0-9]{1,9}:\{|[ib]:-?[0-9]{1,20};|N;)`)
