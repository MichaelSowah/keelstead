// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/database"
)

// A procedure, trigger or view can name the database it is in. mysqldump keeps
// that name, so in a copy under another name it would ask for the original.

var (
	originalName = regexp.MustCompile(`^-- Host: .* Database: ([a-z][a-z0-9_]*)\n$`)
	sqlMode      = regexp.MustCompile(`^/\*!50003 SET sql_mode += '([A-Z_,]*)' \*/ ;\n$`)
	tableLine    = regexp.MustCompile("^(?:CREATE TABLE|/\\*!50001 CREATE VIEW) `((?:[^`]|``)+)` ")
)

// bodyLimit is more than MySQL accepts as one statement by default.
const bodyLimit = 128 << 20

type renaming struct {
	// Without a new name the old one is left out. Then the copy works in a
	// database with any name.
	from, to string
	// builtIn reports whether MySQL has a function of its own with this name,
	// which it would then use.
	builtIn             func(name string) (bool, error)
	functions           map[string]bool
	ansi, noBackslashes bool
	// tables of the copy, and the tables that a statement names in a way that
	// can also mean a column. Only the end of the copy tells which it is.
	tables  map[string]bool
	unclear []unclear
	// Whether some statement runs a text, or looks into information_schema.
	prepares, schemas bool
	// The first statement that can give another one a text with the name, and
	// one with the name of a database or table that is only known later.
	handed, supplied string
	// Texts that are a part of the name, with the statement they are in.
	parts map[string]string
	// The last statement uses variables of the session.
	variables bool
	// The name in a text, with something of the database after it or in any way
	// that can mean the database.
	reference, mention *regexp.Regexp
}

type unclear struct{ table, statement string }

// rename copies a dump and gives the database its new name wherever a
// statement calls it by the old one. Rows, texts and comments stay.
func rename(to io.Writer, from io.Reader, name string) error {
	return (&renaming{to: name}).copy(to, from)
}

// unname copies a dump like rename does, and leaves the name out.
func unname(to io.Writer, from io.Reader, builtIn func(name string) (bool, error)) error {
	return (&renaming{builtIn: builtIn, functions: map[string]bool{}}).copy(to, from)
}

func (r *renaming) copy(to io.Writer, from io.Reader) error {
	in := bufio.NewReaderSize(from, 64<<10)
	r.tables, r.parts = map[string]bool{}, map[string]string{}
	var body []byte
	start, inBody, inView := true, false, false
	for {
		part, err := in.ReadSlice('\n')
		if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
			return err
		}
		whole := err == nil
		line := string(part[:min(len(part), 512)])
		if r.from == "" && start {
			if m := originalName.FindStringSubmatch(line); m != nil {
				r.from = m[1]
				before, name := "(^|[^A-Za-z0-9_$.])", "[`\"]?"+r.from+"[`\"]?\\s*"
				r.reference = regexp.MustCompile(before + name + `\.`)
				r.mention = regexp.MustCompile(before + "(" + name + `(\.|$)|["']` + r.from + `["'])|(?is:\bshow\s.*\s(?:from|in)|\bdatabase|\bschema)\s+` + "[`\"]?" + r.from + `([^A-Za-z0-9_$]|$)`)
			}
		}
		same := r.from == "" || r.from == r.to
		if start && !same && !inBody && !inView {
			if m := sqlMode.FindStringSubmatch(line); m != nil {
				modes := strings.Split(m[1], ",")
				r.ansi, r.noBackslashes = slices.Contains(modes, "ANSI_QUOTES"), slices.Contains(modes, "NO_BACKSLASH_ESCAPES")
			}
			if m := tableLine.FindStringSubmatch(line); m != nil {
				r.tables[strings.ReplaceAll(m[1], "``", "`")] = true
			}
			inView = strings.HasPrefix(line, "/*!50001 VIEW ")
		}
		ends := inBody && start && line == "DELIMITER ;\n"
		if (inBody || inView) && !ends {
			if body = append(body, part...); len(body) > bodyLimit {
				return errors.New("a statement in the MySQL dump is too long")
			}
			ends = inView && whole && bytes.HasSuffix(part, []byte("*/;\n"))
			part = nil
		}
		if ends {
			text, e := r.statement(string(body), inView)
			if e != nil {
				return e
			}
			if _, e = io.WriteString(to, text); e != nil {
				return e
			}
			body, inBody, inView = nil, false, false
		}
		if _, e := to.Write(part); e != nil {
			return e
		}
		if start && !same && line == "DELIMITER ;;\n" {
			inBody = true
		}
		start = whole
		if err == io.EOF {
			break
		}
	}
	if inBody || inView || r.from == "" && r.to == "" {
		return errors.New("unreadable MySQL dump")
	}
	for _, u := range r.unclear {
		if r.tables[u.table] {
			return r.refuse(u.statement)
		}
	}
	if r.prepares && r.handed != "" {
		return r.refuse(r.handed)
	}
	if r.prepares && r.supplied != "" {
		return r.unknown(r.supplied)
	}
	if r.prepares || r.schemas {
		if statement := r.assembled(); statement != "" {
			return r.refuse(statement)
		}
	}
	return nil
}

// assembled is a statement with a part of the name, when all of the name can be
// put together from the parts.
func (r *renaming) assembled() string {
	// The statement with the last part that leads to each place in the name.
	reached := make([]string, len(r.from)+1)
	for i := range r.from {
		for part, statement := range r.parts {
			if (i == 0 || reached[i] != "") && strings.HasPrefix(r.from[i:], part) {
				reached[i+len(part)] = statement
			}
		}
	}
	return reached[len(r.from)]
}

func (r *renaming) refuse(statement string) error {
	if r.to == "" {
		return &database.Obstacle{Code: database.OwnName, Object: statement}
	}
	return fmt.Errorf("%s names its own database, %s, in a way that cannot be changed safely, so this database cannot be copied under another name; leave out the name of the database there", statement, r.from)
}

// continued is a text that goes on after the name of a database or a table. A number or
// three dots do not.
var continued = regexp.MustCompile("^\\s*[`\"]?\\s*\\.\\s*([^0-9.]|[0-9]+[A-Za-z_$]|$)")

// command is a text that MySQL can run.
var command = regexp.MustCompile(`(?i)^\s*\(?\s*(select|with|insert|replace|update|delete|call|table|create|alter|drop|truncate|rename|show|analyze|optimize|check|repair)\b`)

type token struct {
	start, end int
	// name of an identifier or keyword. A sign has only its text.
	name         string
	word, quoted bool
	text         bool
}

func letter(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// value is what a text means, without its quotes and escapes.
func (r *renaming) value(s string) string {
	q := s[0]
	s = strings.TrimSuffix(s[1:], string(q))
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && !r.noBackslashes && i+1 < len(s) {
			i++
			if n := strings.IndexByte("0bnrtZ", s[i]); n >= 0 {
				b.WriteByte("\x00\b\n\r\t\x1a"[n])
				continue
			}
		} else if s[i] == q {
			i++
		}
		if i < len(s) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// tokens leaves out comments and the values of variables.
func (r *renaming) tokens(s string) (list []token) {
	quoted := func(i int) int {
		q, escapes := s[i], (s[i] == '\'' || s[i] == '"' && !r.ansi) && !r.noBackslashes
		for i++; i < len(s); i++ {
			switch {
			case escapes && s[i] == '\\':
				i++
			case s[i] == q && i+1 < len(s) && s[i+1] == q:
				i++
			case s[i] == q:
				return i + 1
			}
		}
		return len(s)
	}
	until := func(i int, end string) int {
		if n := strings.Index(s[i:], end); n >= 0 {
			return i + n + len(end)
		}
		return len(s)
	}
	for i := 0; i < len(s); {
		c, rest := s[i], s[i:]
		switch {
		case c == '#', strings.HasPrefix(rest, "--") && (len(rest) == 2 || rest[2] <= ' '):
			i = until(i, "\n")
		case strings.HasPrefix(rest, "/*!"):
			// MySQL runs what is inside.
			for i += 3; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			}
		case strings.HasPrefix(rest, "*/"):
			i += 2
		case strings.HasPrefix(rest, "/*"):
			i = until(i+2, "*/")
		case c <= ' ':
			i++
		case c == '@':
			r.variables = true
			for i++; i < len(s) && (letter(s[i]) || s[i] == '.' || s[i] == '@'); i++ {
			}
			if i < len(s) && strings.IndexByte("'\"`", s[i]) >= 0 {
				i = quoted(i)
			}
		case c == '`' || c == '"' && r.ansi:
			end := quoted(i)
			name := s[i+1 : max(i+1, end-1)]
			list = append(list, token{start: i, end: end, name: strings.ReplaceAll(name, string([]byte{c, c}), string(c)), word: true, quoted: true})
			i = end
		case c == '\'' || c == '"':
			end := quoted(i)
			list = append(list, token{start: i, end: end, text: true})
			i = end
		case letter(c):
			end := i
			for end < len(s) && letter(s[end]) {
				end++
			}
			list = append(list, token{start: i, end: end, name: s[i:end], word: true})
			i = end
		default:
			list = append(list, token{start: i, end: i + 1, name: string(c)})
			i++
		}
	}
	return list
}

// statement gives one procedure, trigger or view the new name.
func (r *renaming) statement(s string, view bool) (string, error) {
	if view {
		// mysqldump itself writes these, always in the same way.
		r.ansi, r.noBackslashes = false, false
	}
	r.variables = false
	list := r.tokens(s)
	at := func(i int) token {
		if i < 0 || i >= len(list) {
			return token{}
		}
		return list[i]
	}
	is := func(i int, names ...string) bool {
		t := at(i)
		return t.word && !t.quoted && slices.Contains(names, strings.ToUpper(t.name))
	}
	sign := func(i int, c string) bool { t := at(i); return !t.word && !t.text && t.name == c }
	// The name can also be the one of a table, a column or an alias. Then it
	// is somewhere without anything after it.
	what, alone, prepares, shows, schemas := "the copy", false, false, false, false
	// Whether another statement can get a value from this one.
	gives := r.variables
	for i, t := range list {
		if what == "the copy" && is(i-1, "PROCEDURE", "FUNCTION", "TRIGGER", "VIEW") {
			what = strings.ToLower(at(i-1).name) + " " + t.name
		}
		alone = alone || t.word && t.name == r.from && !sign(i+1, ".")
		prepares = prepares || is(i, "PREPARE")
		shows = shows || is(i, "SHOW")
		gives = gives || is(i, "CALL", "OUT", "INOUT")
		schemas = schemas || t.word && strings.EqualFold(t.name, "information_schema")
	}
	// In a trigger these are the row before and after the change.
	alone = alone || strings.HasPrefix(what, "trigger ") && (r.from == "new" || r.from == "old")
	r.prepares, r.schemas = r.prepares || prepares, r.schemas || schemas
	gives = gives || strings.HasPrefix(what, "function ")
	if err := r.texts(s, list, what, prepares, schemas, gives); err != nil {
		return "", err
	}
	var out strings.Builder
	done := 0
	// Whether FROM introduces tables here, and not a part of a function.
	queries := []bool{true}
	for i, t := range list {
		switch {
		case sign(i, "("):
			queries = append(queries, false)
		case sign(i, ")") && len(queries) > 1:
			queries = queries[:len(queries)-1]
		case is(i, "SELECT", "DELETE"):
			queries[len(queries)-1] = true
		case t.word && t.name == r.from && !sign(i+1, ".") && (is(i-1, "DATABASE", "SCHEMA") || shows && is(i-1, "FROM", "IN")):
			return "", r.refuse(what)
		}
		if !t.word || t.name != r.from || !sign(i+1, ".") || !at(i+2).word || sign(i-1, ".") {
			continue
		}
		switch {
		case !alone:
		case sign(i+3, "."), sign(i+3, "("):
		case is(i-1, "FROM") && queries[len(queries)-1]:
		case is(i-1, "JOIN", "INTO", "CALL", "TABLE"):
		case is(i-1, "UPDATE") && !is(i-2, "KEY"):
		default:
			if !view {
				r.unclear = append(r.unclear, unclear{at(i + 2).name, what})
			}
			continue
		}
		if r.to == "" {
			// A quoted name is never a word of MySQL.
			dot, next := at(i+1), at(i+2)
			called := sign(i+3, "(") && !is(i-1, "INTO", "TABLE", "JOIN", "UPDATE", "INSERT", "REPLACE", "IGNORE", "REFERENCES") &&
				!(is(i-1, "FROM") && queries[len(queries)-1])
			same := false
			if called && !is(i-1, "CALL", "PROCEDURE", "FUNCTION") {
				var err error
				if same, err = r.isBuiltIn(next.name); err != nil {
					return "", err
				}
			} else if !called && !is(i-1, "CALL") {
				same = strings.HasPrefix(what, "trigger ") && sign(i+3, ".") && (strings.EqualFold(next.name, "new") || strings.EqualFold(next.name, "old")) ||
					r.shadowed(list, i)
			}
			if same {
				return "", &database.Obstacle{Code: database.SameName, Object: what}
			}
			out.WriteString(s[done:t.start] + s[t.end:dot.start] + s[dot.end:next.start])
			done = next.start
			if !next.quoted {
				out.WriteString("`" + next.name + "`")
				done = next.end
			}
			continue
		}
		name := r.to
		if t.quoted {
			q := s[t.start : t.start+1]
			name = q + r.to + q
		}
		out.WriteString(s[done:t.start] + name)
		done = t.end
	}
	return out.String() + s[done:], nil
}

func (r *renaming) isBuiltIn(name string) (bool, error) {
	name = strings.ToLower(name)
	known, ok := r.functions[name]
	if !ok {
		var err error
		if known, err = r.builtIn(name); err != nil {
			return false, err
		}
		r.functions[name] = known
	}
	return known, nil
}

// systems are the databases that every server has.
var systems = []string{"information_schema", "performance_schema", "mysql", "sys"}

// shadowed reports whether the table after the name of the database at i has
// the name of something else in the same statement: a list from WITH, an alias
// or a table of the server. Without the database, MySQL could take that.
func (r *renaming) shadowed(list []token, i int) bool {
	table := list[i+2].name
	end := func(t token) bool { return !t.word && !t.text && t.name == ";" }
	first, last := i, i
	for first > 0 && !end(list[first-1]) {
		first--
	}
	for last < len(list) && !end(list[last]) {
		last++
	}
	list, i = list[first:last], i-first
	at := func(j int) token {
		if j < 0 || j >= len(list) {
			return token{}
		}
		return list[j]
	}
	is := func(j int, names ...string) bool {
		t := at(j)
		return t.word && !t.quoted && slices.Contains(names, strings.ToUpper(t.name))
	}
	sign := func(j int, c string) bool { t := at(j); return !t.word && !t.text && t.name == c }
	// Whether a list of columns is read. An alias there is one of a column.
	columns := []bool{false}
	for j, t := range list {
		top := len(columns) - 1
		switch {
		case sign(j, "("):
			columns = append(columns, false)
		case sign(j, ")") && top > 0:
			columns = columns[:top]
		case is(j, "SELECT"):
			columns[top] = true
		case is(j, "FROM"):
			columns[top] = false
		}
		if !t.word || !strings.EqualFold(t.name, table) {
			continue
		}
		if sign(j-1, ".") {
			if sign(i+3, ".") && at(j-2).word && slices.Contains(systems, strings.ToLower(at(j-2).name)) {
				return true
			}
			continue
		}
		// WITH name AS (, or WITH name (columns) AS (
		after := j + 1
		if sign(after, "(") {
			for depth := 0; after < len(list); after++ {
				if sign(after, "(") {
					depth++
				} else if sign(after, ")") {
					if depth--; depth == 0 {
						after++
						break
					}
				}
			}
		}
		if is(after, "AS") && sign(after+1, "(") && !is(j-1, "TABLE", "EXISTS") {
			return true
		}
		if columns[top] {
			continue
		}
		of := j - 1
		if is(of, "AS") {
			of--
		} else if !sign(of, ")") && !(at(of).word && !is(of, "LOW_PRIORITY", "IGNORE", "QUICK") &&
			(sign(of-1, ".") || sign(of-1, ",") || sign(of-1, "(") || is(of-1, "FROM", "JOIN", "UPDATE"))) {
			continue
		}
		// An alias. The table itself can have it.
		if !at(of).word || at(of).name != t.name {
			return true
		}
	}
	return false
}

func (r *renaming) unknown(statement string) error {
	if r.to == "" {
		return &database.Obstacle{Code: database.BuiltName, Object: statement}
	}
	return fmt.Errorf("%s puts together a text for PREPARE that gets the name of a database or table from somewhere else, so it is not known whether that is %s, and this database cannot be copied under another name; leave out the name there or use DATABASE()", statement, r.from)
}

// texts looks for the name of the database in a text that MySQL runs or
// compares. A text can be put together from parts, by several statements, and
// from values that are only known when it runs.
func (r *renaming) texts(s string, list []token, what string, prepares, schemas, gives bool) error {
	at := func(i int) token {
		if i < 0 || i >= len(list) {
			return token{}
		}
		return list[i]
	}
	runs, later := false, false
	for i := 0; i < len(list); i++ {
		if !list[i].text {
			continue
		}
		before := i - 1
		values := []string{""}
		var whole strings.Builder
		for {
			v := r.value(s[list[i].start:list[i].end])
			values[len(values)-1] += v
			whole.WriteString(v)
			next := i + 1
			if at(next).name == "," {
				next++
			} else if at(next).name == "|" && at(next+1).name == "|" {
				next += 2
			}
			if !at(next).text {
				break
			}
			if next > i+1 {
				values = append(values, "")
			}
			i = next
		}
		for _, v := range append(values, whole.String()) {
			runs = runs || command.MatchString(v)
			if prepares && r.mention.MatchString(v) {
				return r.refuse(what)
			}
			if r.handed == "" && (r.reference.MatchString(v) || gives && r.mention.MatchString(v)) {
				r.handed = what
			}
			if (prepares || schemas || gives) && v != "" && strings.Contains(r.from, v) {
				r.parts[v] = what
			}
		}
		// Only DATABASE() is always the copy itself.
		for before >= 0 && (at(before).name == "," || at(before).name == "|") {
			before--
		}
		own := strings.ToUpper(at(before - 2).name)
		later = later || continued.MatchString(whole.String()) &&
			(at(before).name != ")" || at(before-1).name != "(" || own != "DATABASE" && own != "SCHEMA")
	}
	if later && prepares {
		return r.unknown(what)
	}
	if later && runs && r.supplied == "" {
		r.supplied = what
	}
	return nil
}
