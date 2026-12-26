// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"github.com/keelstead/keelstead/internal/database"
)

// What the application may see depends on rules for rows (policies) and on
// rights, and both name accounts. A copy has accounts of its own. With the
// rules of the original, its application would see rows that are hidden there,
// so they are written again for the accounts of the copy. A rule that is not
// known to mean the same in the copy refuses it: it is never left out or changed.

const (
	ident  = `(?:"(?:[^"]|"")+"|[a-z_][a-z0-9_]*)`
	quote  = `(?:[eE]'(?:[^'\\]|''|\\[\s\S])*'|'(?:[^']|'')*')`
	anyone = `(PUBLIC|` + ident + `)`
)

var (
	entryKind   = regexp.MustCompile(`^\d+; \d+ \d+ (POLICY|COMMENT|DEFAULT ACL|ACL|FUNCTION|PROCEDURE|MATERIALIZED VIEW|VIEW|CAST|OPERATOR) `)
	ruleComment = regexp.MustCompile(`^\d+; \d+ \d+ COMMENT .+ POLICY .+ ON `)
	publicEntry = regexp.MustCompile(`^\d+; \d+ \d+ ACL - SCHEMA public \S+\s*$`)
	ruleText    = regexp.MustCompile(`^CREATE POLICY (` + ident + `) ON ((?:` + ident + `\.)?` + ident + `)((?: AS RESTRICTIVE)?(?: FOR [A-Z]+)?)(?: TO (` + ident + `(?:, ` + ident + `)*))?((?: USING \(| WITH CHECK \()[\s\S]*)?;$`)
	commentText = regexp.MustCompile(`^COMMENT ON POLICY ` + ident + ` ON (?:` + ident + `\.)?` + ident + ` IS (?:` + quote + `|NULL);$`)
	rightText   = regexp.MustCompile(`^((?:GRANT|REVOKE) [\s\S]+ ON [\s\S]+) (TO|FROM) ` + anyone + `((?: WITH GRANT OPTION)?);$`)
	defaultText = regexp.MustCompile(`^ALTER DEFAULT PRIVILEGES FOR ROLE (` + ident + `)((?: IN SCHEMA ` + ident + `)? (?:GRANT|REVOKE) [A-Z, ]+ ON [A-Z]+) (TO|FROM) ` + anyone + `((?: WITH GRANT OPTION)?);$`)
	codeText    = regexp.MustCompile(`^CREATE (?:OR REPLACE )?(FUNCTION|PROCEDURE|MATERIALIZED VIEW|VIEW) (` + ident + `)\.(` + ident + `)`)
	codeRole    = regexp.MustCompile(`(?m)^\s+SET "?role"? TO '((?:[^']|'')*)'`)
	identifier  = regexp.MustCompile(ident)
	whoAsks     = regexp.MustCompile(`(?i)\b(current_user|session_user|current_role|system_user|user|current_setting|usename|rolname|regrole|pg_has_role)\b`)
	dollarTag   = regexp.MustCompile(`^\$(?:[A-Za-z_\x{80}-\x{10ffff}][A-Za-z0-9_\x{80}-\x{10ffff}]*)?\$`)
)

var errRules = errors.New("unreadable access rules in the PostgreSQL dump")

// archive is the list of what a dump has. Everything but the rules is in rest.
// Code can name an account. The rights of the schema public are not among the
// rights, because every database gets the same.
type archive struct {
	rest, rules, rights, code string
	// own says that the site has casts or operators of its own.
	own bool
}

func splitArchive(list string) (a archive) {
	var rest, rules, rights, code strings.Builder
	for line := range strings.Lines(list) {
		kind := ""
		if m := entryKind.FindStringSubmatch(line); m != nil {
			kind = m[1]
		}
		if kind == "POLICY" || ruleComment.MatchString(line) {
			rules.WriteString(line)
			continue
		}
		rest.WriteString(line)
		switch kind {
		case "", "COMMENT":
		case "CAST", "OPERATOR":
			a.own = true
		case "ACL", "DEFAULT ACL":
			if !publicEntry.MatchString(line) {
				rights.WriteString(line)
			}
		default:
			code.WriteString(line)
		}
	}
	a.rest, a.rules, a.rights, a.code = rest.String(), rules.String(), rights.String(), code.String()
	return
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
	// here are the roles of this server.
	here map[string]bool
}

func (a accounts) find(name string) (string, bool) {
	if to := a.Names[name]; to != "" {
		return quoted(to), true
	}
	return quoted(name), a.here[name] && (a.Keep || name == "postgres" || strings.HasPrefix(name, "pg_"))
}

func obstacle(object string, why ...string) error {
	return &database.Obstacle{Object: strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, object+" ("+strings.Join(why, ", ")+")")}
}

// rules returns the statements that make the rules, for the accounts of the
// copy. The text is what pg_restore makes of an archive. own says that the site
// has casts or operators of its own.
func (a accounts) rules(text string, own bool) ([]string, error) {
	list, err := statements(text)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range list {
		if commentText.MatchString(s) {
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
		if !a.Keep {
			if what := unknown(condition); what != "" {
				return nil, obstacle(about, what)
			}
			// PostgreSQL does not write down everywhere that it uses one.
			if own {
				return nil, obstacle(about, "own casts or operators")
			}
		}
		if known != nil {
			kind += " TO " + strings.Join(known, ", ")
		}
		out = append(out, "CREATE POLICY "+name+" ON "+table+kind+condition+";")
	}
	return out, nil
}

// What a condition in a copy may consist of: columns, fixed values, and these.
// None of them can tell who is connected. PostgreSQL wrote the condition, with
// its keywords in capitals, and with the schema of each thing that it did not
// bring itself.
var (
	fixedPart = regexp.MustCompile(`^(?:\s+|` + quote + `|[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?|[(),\[\]]|[-+*/<>=~!@#%^&|?` + "`" + `]+)`)
	castPart  = regexp.MustCompile(`^::(?:text|name|character varying|character|bpchar|boolean|smallint|integer|bigint|numeric|real|double precision|` +
		`date|interval|time(?:stamp)?(?:\([0-6]\))? with(?:out)? time zone|uuid|jsonb|jsonpath|json|bytea|inet|cidr)\b(?:\([0-9]+(?:,[0-9]+)?\))?(?:\[\])*`)
	anyName  = `(?:"(?:[^"]|"")+"|[A-Za-z_\x{80}-\x{10ffff}][A-Za-z0-9_$\x{80}-\x{10ffff}]*)`
	namePart = regexp.MustCompile(`^(?:::)?(` + anyName + `(?:\.` + anyName + `)*)`)
	oneName  = regexp.MustCompile(anyName)
	// PostgreSQL writes an operator, a sign or a word in capitals after a
	// column, and no names with escapes. In a changed backup, other text could
	// be a call or a type.
	notAfterColumn = regexp.MustCompile(`^[a-z_"'(\x{80}-\x{10ffff}]`)
	escapedName    = regexp.MustCompile(`^[uU]&["']`)
	appSetting     = regexp.MustCompile(`^\('[A-Za-z_][A-Za-z0-9_$]*(?:\.[A-Za-z_][A-Za-z0-9_$]*)+'::text[,)]`)

	keywords = words(`USING WITH CHECK AND OR NOT NULL IS TRUE FALSE UNKNOWN ANY ALL ARRAY COALESCE GREATEST LEAST
		EXTRACT FROM AT TIME ZONE CURRENT_DATE CURRENT_TIME CURRENT_TIMESTAMP LOCALTIME LOCALTIMESTAMP`)
	functions = words(`lower upper initcap btrim ltrim rtrim lpad rpad replace translate left right substr substring position strpos
		split_part starts_with length char_length character_length octet_length concat concat_ws md5 reverse regexp_replace regexp_like
		abs mod div floor ceil ceiling round trunc sign power sqrt
		now statement_timestamp transaction_timestamp clock_timestamp date_trunc date_part age timezone make_date make_interval
		to_timestamp to_date to_char date
		cardinality array_length array_position string_to_array array_to_string num_nulls num_nonnulls
		json_typeof jsonb_typeof json_array_length jsonb_array_length
		json_extract_path json_extract_path_text jsonb_extract_path jsonb_extract_path_text`)
	// Without quotes, these are not columns that somebody made.
	notColumns = words(`tableoid ctid xmin xmax cmin cmax
		current_user session_user current_role system_user user current_catalog current_schema select table operator`)
)

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// unknown returns the first part of a condition that could decide differently
// in a copy, or that Keelstead does not know. It is empty when there is none.
func unknown(condition string) string {
	for rest := condition; rest != ""; {
		if part := fixedPart.FindString(rest); part != "" {
			rest = rest[len(part):]
			continue
		}
		if part := castPart.FindString(rest); part != "" {
			rest = rest[len(part):]
			continue
		}
		m := namePart.FindStringSubmatch(rest)
		if m == nil || escapedName.MatchString(rest) {
			return "unknown sign"
		}
		rest = rest[len(m[0]):]
		var names []string
		for _, n := range oneName.FindAllString(m[1], -1) {
			names = append(names, plain(n))
		}
		after := strings.TrimLeft(rest, " \t\r\n\f\v")
		name, call := strings.Join(names, "."), strings.HasPrefix(after, "(")
		var ok bool
		switch {
		case len(names) > 1 || m[0] != m[1]: // Of a schema, or an unknown type.
		case m[1] == "NULLIF":
			// It compares, and does not say with what.
			ok = strings.HasPrefix(rest, "(current_setting(")
		case keywords[m[1]]:
			ok = true
		case call && name == "current_setting":
			ok = appSetting.MatchString(after)
		case call:
			ok = functions[name]
		case notAfterColumn.MatchString(after):
		case m[1][0] == '"':
			ok = true
		default:
			ok = !notColumns[m[1]] && strings.ToLower(m[1]) == m[1]
		}
		if !ok {
			return name
		}
	}
	return ""
}

// code finds a function or view that acts as an account of the original, or
// that asks who is connected and has the name of one as a text. It cannot find
// every way to do that. See docs/BACKUP-RECOVERY.md.
func (a accounts) code(text string) error {
	list, err := statements(text)
	if err != nil {
		return err
	}
	about := ""
	for _, s := range list {
		// The body of a function can have statements of its own.
		if m := codeText.FindStringSubmatch(s); m != nil {
			about = strings.ToLower(m[1]) + " " + plain(m[2]) + "." + plain(m[3])
		} else if about == "" {
			return errRules
		}
		if r := codeRole.FindStringSubmatch(s); r != nil && r[1] != "none" {
			return obstacle(about, strings.ReplaceAll(r[1], "''", "'"))
		}
		if whoAsks.MatchString(s) {
			for name, to := range a.Names {
				if name != to && strings.Contains(s, "'"+name+"'") {
					return obstacle(about, name)
				}
			}
		}
	}
	return nil
}

// rights returns the statements that give the accounts of a copy the rights of
// the original's. Those for later objects are apart: they can be of any role.
// An account that is left out on purpose gets none. On a new server in place of
// the old one, every other one must be there.
func (a accounts) rights(text string) (now, later []string, err error) {
	list, err := statements(text)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range list {
		// Rights given on by another account come from the owner here.
		if s == "RESET SESSION AUTHORIZATION;" || strings.HasPrefix(s, "SET SESSION AUTHORIZATION ") {
			continue
		}
		var what, to, option, about string
		names, kind := []string{}, &now
		if m := defaultText.FindStringSubmatch(s); m != nil {
			owner, _ := a.find(plain(m[1]))
			names, kind = append(names, plain(m[1])), &later
			about = "default right" + m[2]
			what, to, option = "ALTER DEFAULT PRIVILEGES FOR ROLE "+owner+m[2]+" "+m[3]+" ", m[4], m[5]
		} else if m = rightText.FindStringSubmatch(s); m != nil {
			about, what, to, option = "right "+m[1], m[1]+" "+m[2]+" ", m[3], m[4]
		} else {
			return nil, nil, errRules
		}
		if to != "PUBLIC" {
			names = append(names, plain(to))
			to, _ = a.find(plain(to))
		}
		skip := false
		for _, name := range names {
			if _, ok := a.find(name); ok {
				continue
			}
			if _, left := a.Names[name]; a.Keep && !left {
				return nil, nil, obstacle(about, name)
			}
			skip = true
		}
		if !skip {
			*kind = append(*kind, what+to+option)
		}
	}
	return now, later, nil
}

// Every text of pg_restore begins with settings for its own session.
var settings = regexp.MustCompile(`^(?:SET [a-z_]+ = [^;]*;$|SELECT pg_catalog\.set_config\()`)

// statements divides the text of pg_restore. Settings are left out, and so are
// commands of psql and comments, which are allowed only where pg_dump writes
// them: between two statements.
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
		i := 0
		for ; i < len(text) && text[i] != ';'; i++ {
			switch c := text[i]; {
			case c == '\\' || strings.HasPrefix(text[i:], "--") || strings.HasPrefix(text[i:], "/*"):
				return nil, errRules
			case c == '"' || c == '\'' || c == '$' && (i == 0 || !word(text[i-1])):
				n := quotedLength(text, i)
				if n == 0 {
					return nil, errRules
				}
				i += n - 1
			}
		}
		if i == len(text) {
			return nil, errRules
		}
		if s := text[:i+1]; !settings.MatchString(s) {
			list = append(list, s)
		}
		text = text[i+1:]
	}
}

// quotedLength is how long the quoted part is that begins at i, or 0 when it
// has no end.
func quotedLength(text string, i int) int {
	c, rest := text[i], text[i:]
	if c == '$' {
		tag := dollarTag.FindString(rest)
		if tag == "" {
			return 1 // Such as $1.
		}
		end := strings.Index(rest[len(tag):], tag)
		if end < 0 {
			return 0
		}
		return end + 2*len(tag)
	}
	// Only a text that begins with E has backslashes.
	escapes := c == '\'' && i > 0 && (text[i-1] == 'E' || text[i-1] == 'e') && (i == 1 || !word(text[i-2]))
	for n := 1; n < len(rest); n++ {
		if escapes && rest[n] == '\\' {
			n++
		} else if rest[n] == c {
			if n+1 == len(rest) || rest[n+1] != c {
				return n + 1
			}
			n++ // A doubled quote is part of the text.
		}
	}
	return 0
}

func word(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
