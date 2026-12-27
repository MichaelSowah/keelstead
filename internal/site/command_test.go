// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strings"
	"testing"
)

func TestCommandWords(t *testing.T) {
	for line, want := range map[string][]string{
		"php glueful migrate:run --force":   {"php", "glueful", "migrate:run", "--force"},
		"  a \t b  ":                        {"a", "b"},
		`sh -c 'a | b && c > "$D"'`:         {"sh", "-c", `a | b && c > "$D"`},
		`a "b c" d"e f"g ''`:                {"a", "b c", "de fg", ""},
		`a "x\"y\\z\n\$H" b\ c 'd\e' f\\g`:  {"a", `x"y\z\n$H`, "b c", `d\e`, `f\g`},
		"a | b $HOME `id` $(id) ; # c * ~":  {"a", "|", "b", "$HOME", "`id`", "$(id)", ";", "#", "c", "*", "~"},
		"php app.php --name=Čačak":          {"php", "app.php", "--name=Čačak"},
		strings.Repeat("a ", 127) + "b":     append(slices.Repeat([]string{"a"}, 127), "b"),
		"a " + strings.Repeat("b", 4<<10-2): {"a", strings.Repeat("b", 4<<10-2)},
	} {
		got, err := CommandWords(line)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v", line, got, err)
		}
		again, err := CommandWords(CommandLine(got))
		if len(CommandLine(got)) <= MaxCommand && (err != nil || !slices.Equal(again, want)) {
			t.Errorf("%q does not come back: %q %v", line, again, err)
		}
	}
	for _, line := range []string{"", "  ", "''", "' '", `"a`, "'a", `a\`, "a\nb", "a\rb", "a\x00b", "a\x1b[1m", "a\u0085b", "a\xffb",
		// What a person cannot see, or sees in another order than it runs.
		"php migrate \u202e--force", "php a\u2028b", "php\u00a0artisan", "php x\u200by", "php \ufeffx", "php \u2066x\u2069", "php x\u00ad", "'\u200b'", "php\u3000x",
		strings.Repeat("a", 4<<10+1), strings.Repeat("a ", 129)} {
		if got, err := CommandWords(line); err == nil {
			t.Errorf("accepted %.20q: %q", line, got)
		}
	}
	if got := CommandLine([]string{"php", "a b", "it's", ""}); got != `php 'a b' 'it'\''s' ''` {
		t.Error(got)
	}
}
