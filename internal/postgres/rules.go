// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/keelstead/keelstead/internal/database"
)

// What the application may see depends on rules for rows (policies) and on
// rights, and both name accounts. A copy has accounts of its own. With the
// rules of the original, its application would see rows that are hidden there,
// so they are written again for the accounts of the copy. A rule that cannot
// mean the same in the copy refuses it: it is never left out or changed.

const ident = `(?:"(?:[^"]|"")+"|[a-z_][a-z0-9_]*)`

var (
	entryKind   = regexp.MustCompile(`^\d+; \d+ \d+ (POLICY|COMMENT|DEFAULT ACL|ACL|FUNCTION|PROCEDURE|OPERATOR|MATERIALIZED VIEW|VIEW|AGGREGATE) `)
	ruleText    = regexp.MustCompile(`^CREATE POLICY (` + ident + `) ON ((?:` + ident + `\.)?` + ident + `)((?: AS RESTRICTIVE)?(?: FOR [A-Z]+)?)(?: TO (` + ident + `(?:, ` + ident + `)*))?((?: USING \(| WITH CHECK \()[\s\S]*|;)$`)
	rightText   = regexp.MustCompile(`^((?:GRANT|REVOKE) [\s\S]+ ON [\s\S]+ (?:TO|FROM) )(PUBLIC|` + ident + `)((?: WITH GRANT OPTION)?);$`)
	defaultText = regexp.MustCompile(`^(ALTER DEFAULT PRIVILEGES FOR ROLE )(` + ident + `)((?: IN SCHEMA ` + ident + `)? (?:GRANT|REVOKE) [A-Z, ]+ ON [A-Z]+ (?:TO|FROM) )(PUBLIC|` + ident + `)((?: WITH GRANT OPTION)?);$`)
	codeText    = regexp.MustCompile(`(?m)^CREATE (?:OR REPLACE )?(FUNCTION|PROCEDURE|OPERATOR|MATERIALIZED VIEW|VIEW|AGGREGATE) (` + ident + `)\.(` + ident + `|\S+)`)
	codeRole    = regexp.MustCompile(`(?m)^\s+SET "?role"? TO '((?:[^']|'')*)'`)
	identifier  = regexp.MustCompile(ident)
	whoAsks     = regexp.MustCompile(`(?i)\b(current_user|session_user|current_role|system_user|pg_has_role|getpgusername|regrole|to_regrole)\b|\bcurrent_setting\(\s*'(role|session_authorization|is_superuser)'`)
	justUser    = regexp.MustCompile(`(?i)\buser\b`)
	notCode     = regexp.MustCompile(`'(?:[^']|'')*'|"(?:[^"]|"")*"|--[^\n]*|/\*[\s\S]*?\*/`)
)

var errRules = errors.New("unreadable access rules in the PostgreSQL dump")

// archive is the list of what a dump has. Everything but the rules is in rest.
// Code is what a rule can call. The rights of the schema public are not among
// the rights, because every database gets the same.
type archive struct{ rest, rules, rights, code string }

func splitArchive(list string) archive {
	var rest, rules, rights, code strings.Builder
	for line := range strings.Lines(list) {
		kind := ""
		if m := entryKind.FindStringSubmatch(line); m != nil {
			kind = m[1]
		}
		if kind == "POLICY" || kind == "COMMENT" && strings.Contains(line, " POLICY ") {
			rules.WriteString(line)
			continue
		}
		rest.WriteString(line)
		switch kind {
		case "", "COMMENT":
		case "ACL", "DEFAULT ACL":
			if !strings.Contains(line, " ACL - SCHEMA public ") {
				rights.WriteString(line)
			}
		default:
			code.WriteString(line)
		}
	}
	return archive{rest.String(), rules.String(), rights.String(), code.String()}
}

func plain(name string) string {
	if strings.HasPrefix(name, `"`) {
		return strings.ReplaceAll(name[1:len(name)-1], `""`, `"`)
	}
	return name
}

func plainAll(names string) string {
	var out []string
	for _, part := range identifier.FindAllString(names, -1) {
		out = append(out, plain(part))
	}
	return strings.Join(out, ".")
}

// accounts knows the login in a copy for each one of the original.
type accounts struct {
	database.Copy
	// here are the roles of this server. Only a Copy with Keep needs them.
	here map[string]bool
}

func (a accounts) find(name string) (string, bool) {
	if to := a.Names[name]; to != "" {
		return quoted(to), true
	}
	return quoted(name), name == "postgres" || strings.HasPrefix(name, "pg_") || a.Keep && a.here[name]
}

func obstacle(object string, why ...string) error {
	text := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, object+" ("+strings.Join(why, ", ")+")")
	return &database.Obstacle{Code: database.CopyNeedsAccount, Object: text}
}

// asks says whether the answer of a text depends on who is connected.
func asks(text string) bool {
	return whoAsks.MatchString(text) || justUser.MatchString(notCode.ReplaceAllString(text, " "))
}

// rules returns the statements that make the rules, for the accounts of the
// copy. Both texts are what pg_restore makes of an archive. code has the
// functions and views.
func (a accounts) rules(text, code string) ([]string, error) {
	list, err := statements(text)
	if err != nil {
		return nil, err
	}
	var parts []part
	if !a.Keep {
		if parts, err = a.code(code); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, s := range list {
		if strings.HasPrefix(s, "COMMENT ON ") {
			out = append(out, s)
			continue
		}
		m := ruleText.FindStringSubmatch(s)
		if m == nil {
			return nil, errRules
		}
		name, table, kind, roles, condition := m[1], m[2], m[3], m[4], m[5]
		about := "policy " + plain(name) + " on " + plainAll(table)
		var known, missing []string
		for _, role := range identifier.FindAllString(roles, -1) {
			if to, ok := a.find(plain(role)); ok {
				known = append(known, to)
			} else {
				missing = append(missing, plain(role))
			}
		}
		if missing != nil {
			return nil, obstacle(about, missing...)
		}
		if !a.Keep && (asks(condition) || slices.ContainsFunc(reached(condition, parts), func(p part) bool { return asks(p.text) })) {
			return nil, obstacle(about, "who is connected")
		}
		if known != nil {
			kind += " TO " + strings.Join(known, ", ")
		}
		out = append(out, "CREATE POLICY "+name+" ON "+table+kind+condition)
	}
	return out, nil
}

// part is a function, a view or an operator.
type part struct {
	text     string
	name     *regexp.Regexp
	operator bool
}

// code divides the functions and views. One that acts as an account of the
// original, or asks for it by name, is an obstacle.
func (a accounts) code(text string) (parts []part, err error) {
	for _, s := range strings.Split(text, "\n-- Name: ") {
		m := codeText.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		about := strings.ToLower(m[1]) + " " + plain(m[2]) + "." + plain(m[3])
		if r := codeRole.FindStringSubmatch(s); r != nil && r[1] != "none" {
			return nil, obstacle(about, strings.ReplaceAll(r[1], "''", "'"))
		}
		if asks(s) {
			for name, to := range a.Names {
				if name != to && strings.Contains(s, "'"+name+"'") {
					return nil, obstacle(about, name)
				}
			}
		}
		parts = append(parts, part{s, regexp.MustCompile(`(?i)(^|\W)` + regexp.QuoteMeta(plain(m[3])) + `($|\W)`), m[1] == "OPERATOR"})
	}
	return parts, nil
}

// reached returns what a condition can call, directly or not. A name decides,
// so it can be more than in truth. Operators always count.
func reached(condition string, parts []part) (out []part) {
	texts, seen := []string{condition}, make([]bool, len(parts))
	for len(texts) > 0 {
		text := texts[0]
		texts = texts[1:]
		for i, p := range parts {
			if !seen[i] && (p.operator || p.name.MatchString(text)) {
				seen[i] = true
				out, texts = append(out, p), append(texts, p.text)
			}
		}
	}
	return out
}

// rights returns the statements that give the accounts of a copy the rights
// of the original's. One that the copy does not have gets none.
func (a accounts) rights(text string) ([]string, error) {
	list, err := statements(text)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range list {
		// Rights given on by another account come from the owner here.
		if s == "RESET SESSION AUTHORIZATION;" || strings.HasPrefix(s, "SET SESSION AUTHORIZATION ") {
			continue
		}
		m := defaultText.FindStringSubmatch(s)
		if m != nil {
			owner := a.Names[plain(m[2])]
			if owner == "" {
				continue
			}
			m = []string{s, m[1] + quoted(owner) + m[3], m[4], m[5]}
		} else if m = rightText.FindStringSubmatch(s); m == nil {
			return nil, errRules
		}
		to := m[2]
		if to != "PUBLIC" {
			name := a.Names[plain(to)]
			if name == "" {
				continue
			}
			to = quoted(name)
		}
		out = append(out, m[1]+to+m[3])
	}
	return out, nil
}

// Every text of pg_restore begins with settings for its own session.
var settings = regexp.MustCompile(`^(?:SET [a-z_]+ = [^;]*;$|SELECT pg_catalog\.set_config\()`)

// statements divides the text of pg_restore. Settings are left out, and so are
// commands of psql, which are allowed only where pg_dump writes them.
func statements(text string) (list []string, err error) {
	for {
		text = strings.TrimLeft(text, " \t\r\n")
		if text == "" {
			return list, nil
		}
		if strings.HasPrefix(text, "--") || strings.HasPrefix(text, `\restrict `) || strings.HasPrefix(text, `\unrestrict `) {
			_, text, _ = strings.Cut(text, "\n")
			continue
		}
		end := -1
		for i := 0; i < len(text) && end < 0; i++ {
			switch c := text[i]; c {
			case ';':
				end = i + 1
			case '\\':
				return nil, errRules
			case '"', '\'':
				// Only a text that begins with E has backslashes.
				escapes := c == '\'' && i > 0 && text[i-1] == 'E' && (i == 1 || !word(text[i-2]))
				for i++; i < len(text); i++ {
					if escapes && text[i] == '\\' {
						i++
					} else if text[i] == c {
						if i+1 == len(text) || text[i+1] != c {
							break
						}
						i++ // A doubled quote is part of the text.
					}
				}
			}
		}
		if end < 0 {
			return nil, errRules
		}
		if s := text[:end]; !settings.MatchString(s) {
			list = append(list, s)
		}
		text = text[end:]
	}
}

func word(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
