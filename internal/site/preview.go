// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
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
	copyHost        = regexp.MustCompile(`\Acopy-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.localhost\z`)
	previewReserved = regexp.MustCompile(`(?i)\A(site|copy)-.*\.localhost\.?\z`)
)

// PreviewHost reports whether name is the temporary address of a private
// site. Only a private site may have one, and it may have nothing else.
func PreviewHost(name string) bool { return previewHost.MatchString(name) }

// GuardedHost reports whether only a signed-in operator can open name: that of
// a private site, or of a staging copy or a restored one.
func GuardedHost(name string) bool { return PreviewHost(name) || copyHost.MatchString(name) }

// GuardedHost is where a signed-in operator opens this site. A site that
// visitors can reach has none. A copy keeps its local name beside it.
func (s Site) GuardedHost() string {
	switch {
	case s.Private:
		return s.Domain
	case s.Isolated():
		return "copy-" + s.ID + ".localhost"
	}
	return ""
}

// CopyAddress is the saved address of an application as its restored copy gets
// it. Any other site's address would send a browser there, and mostly to the
// live site. An address of the copy itself stays.
func (s Site) CopyAddress(value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return value
	}
	own := s.GuardedHost()
	if name := u.Hostname(); name == s.Domain || name == own {
		return value
	}
	u.Scheme, u.User, u.Host = "https", nil, own+":"+PreviewPort
	return u.String()
}

// AddressVariable tells a Laravel application its own address.
const AddressVariable = "APP_URL"

// URL is where a browser opens a site that is online. A name for this computer
// answers on the port of local sites only.
func URL(name string) string {
	if strings.HasSuffix(name, ".test") {
		return "https://" + name + LocalPort
	}
	return "https://" + name
}

// LocalPort follows the names of local sites.
const LocalPort = ":8443"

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
