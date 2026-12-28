// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

var (
	ciKeyName     = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	ciFingerprint = regexp.MustCompile(`^[0-9a-f]{64}$`)
	onlyNumbers   = regexp.MustCompile(`^[0-9.]+$`)
)

// Fingerprint reports the SHA-256 of a CI key, as Keelstead writes it.
func Fingerprint(v string) bool { return ciFingerprint.MatchString(v) }

// CIKeyName reports a short name for a key: letters a to z, numbers and hyphens.
func CIKeyName(v string) bool { return ciKeyName.MatchString(v) }

// CIAddress checks the name or IPv4 address that GitHub uses to reach the
// server. GitHub's own computers have no IPv6. The result goes into a shell
// script and a known_hosts line, so nothing else may be in it.
func CIAddress(host string, port int) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	bad := errors.New("use a host name or an IPv4 address, and a port from 1 to 65535")
	if port < 1 || port > 65535 || len(host) > 253 {
		return "", bad
	}
	if onlyNumbers.MatchString(host) {
		if a, err := netip.ParseAddr(host); err != nil || !a.Is4() || a.IsUnspecified() {
			return "", bad
		}
		return host, nil
	}
	parts := strings.Split(host, ".")
	for _, part := range parts {
		if !label.MatchString(part) {
			return "", bad
		}
	}
	return host, nil
}
