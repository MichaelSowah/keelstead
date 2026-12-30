// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/keelstead/keelstead/internal/site"
)

// A verdict decides about one name in a folder. An error refuses all files, and
// false leaves this one out.
type verdict func(name string, kind fs.FileMode) (bool, error)

// ruleOf returns the rule that a version records. See site.TerminalRule.
func ruleOf(rule string) (verdict, error) {
	switch rule {
	case "", site.TerminalRule:
		return terminalRule, nil
	case site.UploadRule:
		return uploadRule, nil
	}
	return nil, errors.New("unknown rule for static files")
}

func terminalRule(name string, kind fs.FileMode) (bool, error) {
	if !allowed(name) || !kind.IsDir() && !kind.IsRegular() {
		return false, errors.New("unsupported static entry")
	}
	return true, nil
}

// serverProgram matches the text of a program that a server should run, also as
// the copy of an editor. A name such as index.php.html is a page.
var serverProgram = regexp.MustCompile(`(?i)[.](php[0-9]?|phps|pht|phtml|phar|inc|aspx?|jspx?|cfm|cgi)(~|[.](bak|old|orig|save|tmp))*$`)

func uploadRule(name string, kind fs.FileMode) (bool, error) {
	plain := utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return r == '\\' || unicode.IsControl(r) })
	hidden := strings.HasPrefix(name, ".")
	switch {
	case !plain:
		return false, nil
	case kind.IsDir():
		return !hidden && !strings.EqualFold(name, "node_modules") || name == ".well-known", nil
	case hidden:
		return false, nil
	case kind&fs.ModeSymlink != 0:
		return false, site.StaticLink
	case !kind.IsRegular():
		return false, errors.New("unsupported static entry")
	case serverProgram.MatchString(name):
		return false, site.StaticProgram
	}
	return allowed(name), nil
}

func allowed(name string) bool {
	if !utf8.ValidString(name) {
		return false
	}
	name = strings.ToLower(name)
	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, "\\\r\n\t") {
		return false
	}
	switch name {
	case "dockerfile", "compose.yaml", "docker-compose.yml", "id_rsa", "id_ed25519", "credentials", "wp-config.php", "node_modules", "web.config", "composer.json", "composer.lock":
		return false
	}
	switch filepath.Ext(name) {
	case ".pem", ".key", ".p12", ".pfx", ".env", ".sql", ".sqlite", ".db", ".php", ".bak", ".age":
		return false
	}
	return true
}
