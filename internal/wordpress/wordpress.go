// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package wordpress knows WordPress: the program that manages it, the files that
// Keelstead adds to it, and which of its folders are kept or closed. It starts
// nothing itself.
package wordpress

import (
	"bytes"
	_ "embed"
	"encoding/json"
)

// The modes of a site. A project brings its own code, see Mode.
const (
	Standard = "standard"
	Managed  = "managed"
	Project  = "project"
)

// Mode reports a mode that a site can have.
func Mode(s string) bool { return s == Standard || s == Managed || s == Project }

//go:embed program.json
var programFile []byte

// Program is the one WP-CLI of this release.
var Program = func() (p struct {
	Version string `json:"version"`
	Address string `json:"address"`
	SHA256  string `json:"sha256"`
}) {
	if err := json.Unmarshal(programFile, &p); err != nil {
		panic(err)
	}
	return p
}()

// Config is wp-config.php of a site whose WordPress comes from Keelstead.
//
//go:embed config.php
var Config []byte

// Moves reports whether a private site with this wp-config.php also opens below the
// public address of the dashboard. The files of v0.7.1 know only one address.
func Moves(config []byte) bool {
	return bytes.Contains(config, []byte("\n// A private site opens below the panel domain too"))
}

// Guard is the one plugin that Keelstead adds, in the locked part.
//
//go:embed guard.php
var Guard []byte

// Where these two are in the folder of a site.
const (
	ConfigPath = "wp-config.php"
	GuardPath  = "wp-content/mu-plugins/keelstead.php"
)

// Names of the variables that Config reads beside those of the database.
const (
	KeyVariable     = "WORDPRESS_KEY"
	PrefixVariable  = "WORDPRESS_PREFIX"
	ModeVariable    = "KEELSTEAD_WORDPRESS"
	NetworkVariable = "KEELSTEAD_WORDPRESS_NETWORK"
	// RulesVariable is read by the web server of our PHP images.
	RulesVariable = "CADDY_SERVER_EXTRA_DIRECTIVES"
)

// Some plugins put files into the visible folder of uploads that only they may
// hand out, and protect them with .htaccess. Our web server does not read that
// file. The path that is compared has no doubled slash and no %20 any more.
const closedRule = `@ksclosed path_regexp (?i)/wp-content/uploads/([^/]+/)*(woocommerce_uploads|wc-logs|edd)(/|$)
rewrite @ksclosed /.keelstead-none
`

// A network in folders asks for /shop/wp-admin/, which is the wp-admin of all. The
// folders of WordPress itself are no site of the network.
const networkRules = `@ksadmin path_regexp ^/([_0-9a-zA-Z-]+/)?wp-admin$
redir @ksadmin {uri}/ 301
@ksnetwork {
not path /wp-admin/* /wp-includes/* /wp-content/*
path_regexp ksnetwork ^/[_0-9a-zA-Z-]+/(wp-(?:admin|includes|content)(?:/.*)?|[^/]+\.php(?:/.*)?)$
}
rewrite @ksnetwork /{re.ksnetwork.1}
`

// Rules are the additions to the web server of a site.
func Rules(network bool) string {
	if network {
		return closedRule + networkRules
	}
	return closedRule
}
