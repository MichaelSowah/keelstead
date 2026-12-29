// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package composer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The codes of a Refusal, as the dashboard knows them.
const (
	PHPUnsupported   = "php_unsupported"
	ExtensionMissing = "extension_missing"
	LockMissing      = "lock_missing"
	PackageAccess    = "package_access"
	PackageHarmful   = "package_harmful"
	HostBlocked      = "host_blocked"
	NeedsGit         = "package_needs_git"
	Failed           = "composer_failed"
	ArchiveRefused   = "archive_refused"
	TooLarge         = "too_large"
	DiskFull         = "disk_full"
	TimeLimit        = "time_limit"
	NetworkPolicy    = "network_policy"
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
}

func (r *Refusal) Error() string {
	text := r.Reason
	switch r.Code {
	case PHPUnsupported:
		text = fmt.Sprintf("%s needs PHP %s, and this is PHP %s", r.Package, r.Needs, r.PHP)
	case ExtensionMissing:
		text = fmt.Sprintf("%s needs the PHP extension %s %s, which this PHP image does not have", r.Package, r.Extension, r.Needs)
	case LockMissing:
		text = "composer.lock is missing; add it to the project, or send the vendor folder"
	case PackageAccess:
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
	case NeedsGit:
		text = r.Package + " can only be installed with Git"
	case TooLarge, DiskFull, TimeLimit:
		text = fmt.Sprintf("Composer reached a limit: %s, %d of %d", r.What, r.Measured, r.Limit)
		if r.What == "image" {
			text = fmt.Sprintf("the PHP image did not arrive in %d seconds", r.Limit)
		}
	case NetworkPolicy:
		if text == "" {
			text = "Composer has no network rules on this server; run " + r.Command
		}
	case Failed:
		if text == "" {
			text = "Composer stopped"
		}
	}
	return r.Code + ": " + text
}

// plain makes text of a project fit for a message.
func plain(text string) string {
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

// Platform reads the answer of composer check-platform-reqs --format=json. That
// command looks at the real PHP and never at config.platform of the project.
func Platform(out []byte, code int) error {
	var rows []struct {
		Name, Status string
		Failed       *struct{ Source, Constraint string } `json:"failed_requirement"`
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return &Refusal{Code: Failed, Reason: "Composer could not check the PHP version and extensions"}
	}
	var found *Refusal
	for _, r := range rows {
		if r.Status == "success" {
			continue
		}
		next := &Refusal{Code: ExtensionMissing, Extension: plain(strings.TrimPrefix(r.Name, "ext-"))}
		if r.Name == "php" || strings.HasPrefix(r.Name, "php-") {
			next = &Refusal{Code: PHPUnsupported}
		}
		if r.Failed != nil {
			next.Needs, next.Package = plain(r.Failed.Constraint), plain(r.Failed.Source)
		}
		// Another PHP version can have another set of extensions.
		if found == nil || next.Code == PHPUnsupported && found.Code != PHPUnsupported {
			found = next
		}
	}
	if found != nil {
		return found
	}
	if code != 0 {
		return &Refusal{Code: Failed, Reason: "Composer could not check the PHP version and extensions"}
	}
	return nil
}

var (
	unresolved = regexp.MustCompile(`Could not resolve(?: host)?: ([A-Za-z0-9.-]+)`)
	closed     = regexp.MustCompile(`Failed to connect to (\S+) port ([0-9]{1,5})\b`)
	noRight    = regexp.MustCompile(`(?:The '(https://[^']+)' URL (?:required authentication|could not be accessed)|Invalid credentials(?: \(HTTP [0-9]+\))? for '(https://[^']+)')`)
	noLogin    = regexp.MustCompile(`Could not authenticate against ([A-Za-z0-9.-]+)`)
	notFound   = regexp.MustCompile(`"https://api\.github\.com/repos/[^"]+" file could not be downloaded \(HTTP/[0-9.]+ 404`)
	noMemory   = regexp.MustCompile(`Allowed memory size of [0-9]+ bytes exhausted`)
	noSpace    = regexp.MustCompile(`No space left on device|possibly out of free disk space`)
)

// Explain finds the cause in the output of a run that failed. Servers can write
// into that text, so the answer is only a message: whoever opens a host asks
// the operator's list first.
func Explain(out string) *Refusal {
	if noSpace.MatchString(out) {
		return &Refusal{Code: TooLarge, What: "folder"}
	}
	if noMemory.MatchString(out) {
		return &Refusal{Code: TooLarge, What: "memory"}
	}
	for _, m := range unresolved.FindAllStringSubmatch(out, -1) {
		if name := strings.ToLower(strings.TrimSuffix(m[1], ".")); ValidHost(name) {
			return &Refusal{Code: HostBlocked, Host: name}
		}
	}
	for _, m := range closed.FindAllStringSubmatch(out, -1) {
		name := strings.ToLower(m[1])
		a, err := netip.ParseAddr(strings.Trim(name, "[]"))
		switch number := err == nil && a.Zone() == ""; {
		case !number && !ValidHost(name):
			continue // A server can write anything.
		case number && a.Is6():
			name = "[" + a.String() + "]"
		}
		if m[2] != "443" {
			return &Refusal{Code: HostBlocked, Host: name + ":" + m[2], Reason: "only port 443 is open"}
		} else if err == nil {
			return &Refusal{Code: HostBlocked, Host: name, Reason: "a host needs a full name"}
		}
	}
	if m := noRight.FindStringSubmatch(out); m != nil {
		if h, ok := host(m[1] + m[2]); ok {
			return &Refusal{Code: PackageAccess, Host: SecretHost(h)}
		}
	}
	if m := noLogin.FindStringSubmatch(out); m != nil && ValidHost(strings.ToLower(m[1])) {
		return &Refusal{Code: PackageAccess, Host: SecretHost(strings.ToLower(m[1]))}
	}
	if notFound.MatchString(out) {
		return &Refusal{Code: PackageAccess, Host: "github.com"}
	}
	return &Refusal{Code: Failed}
}

// MinSecret is how many characters an access secret needs. A shorter text would
// be found in ordinary files and output.
const MinSecret = 8

// CheckSecret says whether an access secret of Composer can be saved and used.
func CheckSecret(secret []byte) error {
	if utf8.RuneCount(secret) < MinSecret {
		return errors.New("an access secret for Composer needs at least 8 characters")
	}
	return nil
}

// SecretHost is the host whose access secret Composer uses for another one. It
// has one for all of GitHub.
func SecretHost(name string) string {
	if strings.HasSuffix(name, ".github.com") {
		return "github.com"
	}
	return name
}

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
