// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package dotenv reads a .env file the way PHP applications read it, with the
// rules of vlucas/phpdotenv 5. Unlike that library it goes on after a line it
// cannot read, and says which line that was. A quote that is never closed ends
// with its line here, where PHP would take the rest of the file with it.
// web/dashboard/dotenv.js follows the same rules. The tests of both read
// web/test/fixtures/dotenv.json.
package dotenv

import (
	"net"
	"regexp"
	"slices"
	"strings"
)

// Entry is one variable that can be saved.
type Entry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Line  int    `json:"line"`
}

// Why a line needs attention.
const (
	Unreadable = "unreadable" // Not a line of a .env file. It is left out.
	BadName    = "name"       // A name that cannot be saved. It is left out.
	Multiline  = "multiline"  // A value with a line break. It is left out.
	Repeated   = "repeated"   // The name was set before. This value counts.
	Cut        = "cut"        // An unquoted value ends at a # inside it.
	Unresolved = "unresolved" // The value refers to a name that is not set above.
	Large      = "large"      // References add too much text. It is left out.
)

// Note says what to look at. It holds a line and a name, never a value.
type Note struct {
	Line int    `json:"line"`
	Last int    `json:"last"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

const blank = " \n\r\t\x00\x0b"

// maxAdded is how many bytes all references of a file may add together. A few
// short lines that refer to each other could otherwise fill the memory.
const maxAdded = 256 << 10

var (
	lineEnd  = regexp.MustCompile(`\r\n|\n|\r`)
	readable = regexp.MustCompile(`^(?:[a-zA-Z0-9_.]+|[\p{Ll}\p{Lu}\p{M}\p{N}_.]+)$`)
	storable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	refers   = regexp.MustCompile(`^\$\{([a-zA-Z0-9_.]+)\}`)
)

// Parse returns the variables of a file, each name once, and what to look at.
func Parse(text string) ([]Entry, []Note) {
	lines := lineEnd.Split(strings.TrimPrefix(text, "\ufeff"), -1)
	entries, notes, known := []Entry{}, []Note{}, map[string]string{}
	added := 0
	for i := 0; i < len(lines); i++ {
		if ignored(lines[i]) {
			continue
		}
		last := i
		if opens(lines[i]) {
			for last++; last < len(lines) && quotes(lines[last]) == 0; last++ {
			}
		}
		// A quote that is never closed spoils its own line only.
		if last == len(lines) {
			last = i
		}
		note := func(name, kind string) {
			notes = append(notes, Note{Line: i + 1, Last: last + 1, Name: name, Kind: kind})
		}
		name, value, cut, missing, kind := entry(strings.Join(lines[i:last+1], "\n"), known, &added)
		if kind != "" {
			last = i
			note("", kind)
			continue
		}
		known[name] = value
		if !storable.MatchString(name) {
			note("", BadName)
			i = last
			continue
		}
		if at := slices.IndexFunc(entries, func(e Entry) bool { return e.Name == name }); at >= 0 {
			entries = slices.Delete(entries, at, at+1)
			note(name, Repeated)
		}
		if strings.ContainsAny(value, "\r\n") {
			note(name, Multiline)
		} else {
			entries = append(entries, Entry{name, value, i + 1})
			if cut {
				note(name, Cut)
			}
			if missing {
				note(name, Unresolved)
			}
		}
		i = last
	}
	return entries, notes
}

func ignored(line string) bool {
	line = strings.Trim(line, blank)
	return line == "" || line[0] == '#'
}

// opens says that a double quoted value starts here and goes on below.
func opens(line string) bool {
	at, hash := strings.Index(line, `="`), strings.IndexByte(line, '#')
	return at >= 0 && (hash < 0 || hash > at) && quotes(line) <= 1
}

// quotes counts the double quotes without a backslash before them.
func quotes(line string) int {
	line, n := strings.ReplaceAll(line, `\\`, ""), 0
	for i := range len(line) {
		if line[i] == '"' && (i == 0 || line[i-1] != '\\') {
			n++
		}
	}
	return n
}

func entry(text string, known map[string]string, added *int) (name, value string, cut, missing bool, kind string) {
	left, right, ok := strings.Cut(text, "=")
	name = strings.Trim(left, blank)
	if !ok || name == "" {
		return "", "", false, false, Unreadable
	}
	if len(name) > 6 && name[:6] == "export" && space(name[6]) {
		name = strings.TrimLeft(name[6:], " \t\n\r\v\f")
	}
	if n := len(name); n > 2 && name[0] == name[n-1] && (name[0] == '"' || name[0] == '\'') {
		name = name[1 : n-1]
	}
	if !readable.MatchString(name) {
		return "", "", false, false, BadName
	}
	value, marks, cut, ok := scan(strings.Trim(right, blank))
	if !ok || strings.ContainsRune(value, 0) {
		return "", "", false, false, Unreadable
	}
	cut = cut && (value != "" || right[0] == '#')
	// From the right, so that a reference may hold another one.
	for _, at := range slices.Backward(marks) {
		found := refers.FindStringSubmatch(value[at:])
		if found == nil {
			continue
		}
		if v, set := known[found[1]]; set {
			if *added += len(v); *added > maxAdded {
				return "", "", false, false, Large
			}
			value = value[:at] + v + value[at+len(found[0]):]
		} else {
			missing = true
		}
	}
	return name, value, cut, missing, ""
}

func space(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

// scan reads quotes, escapes and comments. marks are the places of a $ that
// may start a reference. cut says that a # ended text without a space before.
func scan(in string) (value string, marks []int, cut, ok bool) {
	const (
		start = iota
		plain
		single
		double
		escape
		after
	)
	out, state := []byte{}, start
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch state {
		case start, plain:
			switch {
			case c == '#':
				return string(out), marks, true, true
			case state == start && c == '\'':
				state = single
			case state == start && c == '"':
				state = double
			case state == start && space(c):
				for ; i < len(in) && space(in[i]); i++ {
					out = append(out, in[i])
				}
				i--
				state = plain
			case space(c):
				state = after
			default:
				if c == '$' {
					marks = append(marks, len(out))
				}
				out = append(out, c)
				state = plain
			}
		case single:
			if c == '\'' {
				state = after
			} else {
				out = append(out, c)
			}
		case double:
			switch c {
			case '"':
				state = after
			case '\\':
				state = escape
			default:
				if c == '$' {
					marks = append(marks, len(out))
				}
				out = append(out, c)
			}
		case escape:
			at := strings.IndexByte(`"\$fnrtv`, c)
			if at < 0 {
				return "", nil, false, false
			}
			out = append(out, "\"\\$\f\n\r\t\v"[at])
			state = double
		case after:
			if c == '#' {
				return string(out), marks, false, true
			}
			if !space(c) {
				return "", nil, false, false
			}
		}
	}
	return string(out), marks, false, state == start || state == plain || state == after
}

// Own says that a value names the computer it was written on, or a name that
// only works there: "localhost", http://app.test, a database on 127.0.0.1.
func Own(value string) bool {
	return slices.ContainsFunc(strings.Split(value, ","), func(v string) bool {
		v = strings.TrimSpace(v)
		if _, rest, ok := strings.Cut(v, "://"); ok {
			v = rest
			if i := strings.IndexAny(v, "/?#"); i >= 0 {
				v = v[:i]
			}
			v = v[strings.LastIndexByte(v, '@')+1:]
		}
		if h, _, err := net.SplitHostPort(v); err == nil {
			v = h
		}
		v = strings.ToLower(strings.Trim(v, "[]"))
		if v == "" || strings.ContainsAny(v, " \t@/:") && v != "::1" {
			return false
		}
		ip := net.ParseIP(v)
		return ip != nil && ip.IsLoopback() || v == "localhost" || v == "host.docker.internal" ||
			strings.HasSuffix(v, ".test") || strings.HasSuffix(v, ".local") || strings.HasSuffix(v, ".localhost")
	})
}
