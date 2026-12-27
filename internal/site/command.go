// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxCommand is the longest command line in bytes.
	MaxCommand = 4 << 10
	maxWords   = 128
)

var (
	errCommandLine  = errors.New("write the command in one line of at most 4 KiB, without control or invisible characters")
	errCommandQuote = errors.New("the command has an open quote or ends with a backslash")
	errCommandWords = errors.New("the command needs a program and at most 128 words")
)

// CommandWords splits a line the way a shell does, and does nothing else that
// a shell does. A pipe or a variable is an ordinary word. The operator writes
// sh -c '…' to use a shell, and the review shows the words. A character that
// is invisible or turns the text around is refused, because the review could
// not show what runs. So is any space but the ordinary one.
func CommandWords(line string) ([]string, error) {
	if len(line) > MaxCommand || !utf8.ValidString(line) || strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && !unicode.IsPrint(r) }) {
		return nil, errCommandLine
	}
	var words []string
	var word strings.Builder
	var quote rune
	open, escaped := false, false
	for _, r := range line {
		switch {
		case escaped:
			// Between double quotes a backslash protects only these four.
			if quote == '"' && !strings.ContainsRune("\"\\$`", r) {
				word.WriteByte('\\')
			}
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			open, escaped = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			open, quote = true, r
		case r == ' ' || r == '\t':
			if open {
				words = append(words, word.String())
				word.Reset()
			}
			open = false
		default:
			open = true
			word.WriteRune(r)
		}
	}
	if quote != 0 || escaped {
		return nil, errCommandQuote
	}
	if open {
		words = append(words, word.String())
	}
	if len(words) == 0 || len(words) > maxWords || strings.TrimSpace(words[0]) == "" {
		return nil, errCommandWords
	}
	return words, nil
}

// CommandLine writes words as a line that CommandWords reads back.
func CommandLine(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		plain := func(r rune) bool {
			return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)) || strings.ContainsRune("-_=:,./@%+", r)
		}
		if w == "" || strings.ContainsFunc(w, func(r rune) bool { return !plain(r) }) {
			w = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
		out[i] = w
	}
	return strings.Join(out, " ")
}
