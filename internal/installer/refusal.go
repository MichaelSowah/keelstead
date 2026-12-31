// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package installer has what is the same for Composer and for the packages of
// Python: why nothing was installed. It runs nothing and opens no connection.
package installer

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// The codes of a Refusal that belong to every installer. Each has more of its
// own, for example the one for a run that failed.
const (
	LockMissing    = "lock_missing"
	PackageHarmful = "package_harmful"
	HostBlocked    = "host_blocked"
	ArchiveRefused = "archive_refused"
	TooLarge       = "too_large"
	DiskFull       = "disk_full"
	TimeLimit      = "time_limit"
	NetworkPolicy  = "network_policy"
)

const (
	phpUnsupported   = "php_unsupported"
	extensionMissing = "extension_missing"
	packageAccess    = "package_access"
	needsGit         = "package_needs_git"
	composerFailed   = "composer_failed"

	listMissing    = "package_list_missing"
	wheelMissing   = "wheel_missing"
	outsidePyPI    = "outside_pypi"
	pythonRequired = "python_required"
)

// Refusal says why the packages of a project cannot be installed. Nothing of
// the site has changed. Only fields that belong to the code are set.
type Refusal struct {
	Code string
	// Host is without a scheme, and has its port if that is not 443.
	Host, Package string
	// Version is that of a harmful package. Reason is then what the list says.
	Version string
	// Extension has no ext- in front. Needs is the constraint of the project.
	Extension, Needs string
	// PHP is the version that was tried, Available all of this release.
	PHP       string
	Available []string
	// What is limited: files, bytes, folder, memory, disk, seconds or image,
	// which is the time for the PHP image. The two numbers have the same unit:
	// bytes for all but files, and seconds for the two limits of time.
	What            string
	Limit, Measured int64
	// Last are the last lines of the output and Output is all that is kept of
	// it. Secrets are masked. Cut means that something before it is missing.
	Last, Output string
	Cut          bool
	// Command must be run once as root.
	Command string
	Reason  string
	// Runtime is Python for a site of that type. Otherwise all this is about
	// PHP and Composer.
	Runtime string
	// Packages are those of a refusal that names more than one.
	Packages []Named
}

// Named is a package, and what helps to install it.
type Named struct{ Name, Use string }

func (r *Refusal) Error() string {
	text, program, runtime := r.Reason, "Composer", "PHP"
	if r.Runtime != "" {
		program, runtime = "the installation of packages", r.Runtime
	}
	switch r.Code {
	case phpUnsupported:
		text = fmt.Sprintf("%s needs PHP %s, and this is PHP %s", r.Package, r.Needs, r.PHP)
	case extensionMissing:
		text = fmt.Sprintf("%s needs the PHP extension %s %s, which this PHP image does not have", r.Package, r.Extension, r.Needs)
	case LockMissing:
		text = "composer.lock is missing; add it to the project, or send the vendor folder"
	case packageAccess:
		text = r.Host + " needs an access secret, or refuses the one it got"
	case HostBlocked:
		text = "a package is downloaded from " + r.Host
		if r.Reason != "" {
			text += ": " + r.Reason
		}
	case PackageHarmful:
		text = fmt.Sprintf("%s %s is on the list of harmful packages of Packagist", r.Package, r.Version)
		if r.Reason != "" {
			text += ": " + r.Reason
		}
	case needsGit:
		text = r.Package + " can only be installed with Git"
	case TooLarge, DiskFull, TimeLimit:
		text = fmt.Sprintf("%s reached a limit: %s, %d of %d", program, r.What, r.Measured, r.Limit)
		if r.What == "image" {
			text = fmt.Sprintf("the %s image did not arrive in %d seconds", runtime, r.Limit)
		}
	case NetworkPolicy:
		if text == "" {
			text = program + " has no network rules on this server; run " + r.Command
		}
	case listMissing:
		text = "there is no list of packages; add uv.lock, pylock.toml or requirements.txt"
		if r.Command != "" {
			text += ", for example with: " + r.Command
		}
	case wheelMissing:
		text = "these packages have no finished file for this server: " + r.names() + "; or build them in CI"
	case outsidePyPI:
		text = "these packages do not come from PyPI: " + r.names() + "; send them with CI"
	case pythonRequired:
		text = "this project needs Python " + r.Needs
	case composerFailed:
		if text == "" {
			text = "Composer stopped"
		}
	}
	return r.Code + ": " + text
}

func (r *Refusal) names() string {
	var list []string
	for _, p := range r.Packages {
		if p.Use != "" {
			p.Name += " (use " + p.Use + ")"
		}
		list = append(list, p.Name)
	}
	return strings.Join(list, ", ")
}

// Plain makes text of a project fit for a message.
func Plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	if len(text) > 200 {
		text = strings.ToValidUTF8(text[:200], "") + "…"
	}
	return text
}

var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidHost reports a full name of a host, in lower case.
func ValidHost(name string) bool { return len(name) <= 253 && hostName.MatchString(name) }

// Last returns the last lines that say something. After an error, Composer
// repeats the options of its command.
func Last(out string, count int) string {
	var lines []string
	for line := range strings.Lines(out) {
		if line = strings.TrimRight(line, " \t\r\n"); line != "" && !strings.HasPrefix(line, "install [--") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}
