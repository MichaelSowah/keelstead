// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/keelstead/keelstead/internal/wordpress"
)

// WordPress is what a site keeps beside its versions. Mode is empty for every
// other site.
type WordPress struct {
	Mode string
	// Network is several sites in folders of one address.
	Network bool `json:",omitzero"`
	// Updates installs security releases of WordPress itself.
	Updates bool `json:",omitzero"`
	// Administrator is the user as whom the dashboard logs in.
	Administrator string `json:",omitzero"`
}

var administrator = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9 _.@-]{0,59}$`)

// ValidAdministrator accepts what WordPress accepts as the name of a user, but no
// name that a command takes for an option or for the number of a user.
func ValidAdministrator(name string) bool {
	return administrator.MatchString(name) && strings.TrimSpace(name) == name && strings.ContainsFunc(name, unicode.IsLetter)
}

func (w WordPress) Validate() error {
	if w.Mode == "" && w == (WordPress{}) || wordpress.Mode(w.Mode) && w.Mode != wordpress.Project && (w.Administrator == "" || ValidAdministrator(w.Administrator)) ||
		w == (WordPress{Mode: wordpress.Project}) {
		return nil
	}
	return errors.New("invalid record of WordPress")
}

const (
	wordpressProgram = "/keelstead/wp-cli"
	wordpressCommand = "/keelstead/bin"
	wordpressLimits  = "/keelstead/cli"
	wordpressScripts = "/keelstead/tasks"
	wordpressServer  = "/keelstead/server"
	// programPath is the PATH of our PHP images.
	programPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

// WordPressTasks runs the scheduled tasks of every site of a network. Each site
// can have its own.
const WordPressTasks = "wp-tasks"

// wordpressCommandText starts WP-CLI. A shop needs more memory for it than for a
// page. WP-CLI starts itself again for some commands, and passes this on.
const wordpressCommandText = `#!/bin/sh
# Written by Keelstead.
export PHP_INI_SCAN_DIR="${PHP_INI_SCAN_DIR-}:` + wordpressLimits + `"
exec php ` + wordpressProgram + `/wp-cli.phar "$@"
`

// wordpressMemory is the least for WP-CLI, in MiB.
const wordpressMemory = 256

const wordpressTasks = `#!/bin/sh
# Written by Keelstead. Runs the scheduled tasks of every site of this WordPress.
set -eu
code=0
if wp core is-installed --network; then
	urls=$(wp site list --field=url --archived=0 --deleted=0 --spam=0)
	for url in $urls; do
		wp cron event run --due-now --url="$url" || code=1
	done
else
	wp cron event run --due-now || code=1
fi
exit $code
`

// WordPressAddition gives a version of WordPress its program, its rules for the
// web server and its limits of PHP. The code of a project gets only the program:
// its own wp-config.php decides the rest.
func (s Site) WordPressAddition(c Candidate, program []byte) (Addition, error) {
	info, err := wordpress.ReadContents(c.Tree.WordPress)
	if err != nil {
		return Addition{}, err
	}
	v, err := c.PHP()
	if err != nil {
		return Addition{}, err
	}
	a, err := v.Addition()
	if err != nil {
		return Addition{}, err
	}
	a.Values = append(a.Values, "PATH="+programPath+":"+wordpressCommand+":"+wordpressScripts, "WP_CLI_CACHE_DIR=/tmp/wp-cli", "WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1")
	a.Files = []AddedFile{{Name: "wp-cli.phar", Folder: wordpressProgram, Text: program},
		{Name: "memory.ini", Folder: wordpressLimits, Text: fmt.Appendf(nil, "memory_limit = %dM\n", max(v.ScriptMemory, wordpressMemory))},
		{Name: "wp", Folder: wordpressCommand, Text: []byte(wordpressCommandText), Program: true},
		{Name: WordPressTasks, Folder: wordpressScripts, Text: []byte(wordpressTasks), Program: true}}
	if info.Mode == wordpress.Project {
		return a, nil
	}
	network := "0"
	if s.WordPress.Network {
		network = "1"
	}
	a.Files = append(a.Files, AddedFile{Name: "wordpress", Folder: wordpressServer, Text: []byte(wordpress.Rules(s.WordPress.Network))})
	a.Values = append(a.Values, wordpress.ModeVariable+"="+info.Mode, wordpress.NetworkVariable+"="+network, wordpress.RulesVariable+"=import "+wordpressServer+"/wordpress")
	return a, nil
}

// WordPressPHP are the limits that a new WordPress starts with. Its editor sends
// long forms, and images from a phone are larger than the default of PHP.
func WordPressPHP() PHPSettings {
	v := DefaultPHP()
	v.ScriptMemory, v.UploadLimit, v.PostLimit, v.InputVars = 128, 64, 70, 3000
	return v
}

// CheckWordPress compares the record of a version with its site.
func (s Site) CheckWordPress(t Tree) error {
	if t.WordPress == "" {
		if s.WordPress.Mode != "" && t.Files != "" {
			return errors.New("this version has no record of its WordPress")
		}
		return nil
	}
	c, err := wordpress.ReadContents(t.WordPress)
	if err != nil || s.Type != "php" || s.WordPress.Mode == "" || (c.Mode == wordpress.Project) != (s.WordPress.Mode == wordpress.Project) {
		return cmp.Or(err, errors.New("this version does not fit the WordPress of its site"))
	}
	return nil
}
