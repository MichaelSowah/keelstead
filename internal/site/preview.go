// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
)

const (
	// PreviewPort is the dashboard's own listener. It accepts connections
	// from the server itself only, so a browser needs the SSH tunnel.
	PreviewPort = "9443"
	// PreviewPath belongs to Keelstead on every private site. A browser gets
	// its own secret there. No request to it reaches the site.
	PreviewPath = "/.well-known/keelstead-preview"
)

var (
	previewHost     = regexp.MustCompile(`\Asite-[0-9a-f]{8}\.localhost\z`)
	previewReserved = regexp.MustCompile(`(?i)\Asite-.*\.localhost\.?\z`)
)

// PreviewHost reports whether name is the temporary address of a private
// site. Only a private site may have one, and it may have nothing else.
func PreviewHost(name string) bool { return previewHost.MatchString(name) }

// AddressVariable tells a Laravel application its own address.
const AddressVariable = "APP_URL"

// PreviewURL is where a browser opens a private site.
func PreviewURL(host string) string { return "https://" + host + ":" + PreviewPort }

// TemporaryHost returns the name in a value written by PreviewURL, or nothing.
// The value alone does not tell which site it belongs to, or who wrote it.
func TemporaryHost(value string) string {
	host := strings.TrimSuffix(strings.TrimPrefix(value, "https://"), ":"+PreviewPort)
	if !PreviewHost(host) || PreviewURL(host) != value {
		return ""
	}
	return host
}

func NewPreviewHost() string {
	var b [4]byte
	rand.Read(b[:])
	return "site-" + hex.EncodeToString(b[:]) + ".localhost"
}
