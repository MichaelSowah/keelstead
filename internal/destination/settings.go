// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// The kinds of a destination.
const (
	S3     = "s3"
	SFTP   = "sftp"
	WebDAV = "webdav"
)

// Settings are everything about a destination that is no secret.
type Settings struct {
	Kind string `json:"-"`
	// Provider is only the choice in the form. Any endpoint works with any.
	Provider string `json:"provider,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Folder   string `json:"folder,omitempty"`
	Server   string `json:"server,omitempty"`
	Port     int    `json:"port,omitempty"`
	User     string `json:"user,omitempty"`
	// OwnKey signs in with the key of Keelstead instead of a password.
	OwnKey bool `json:"ownKey,omitempty"`
	// HostKey is the only key that is accepted from an SFTP server, as a line of
	// authorized_keys.
	HostKey string `json:"hostKey,omitempty"`
	Address string `json:"address,omitempty"`
}

// Secret is what gives access. Signer is the key of Keelstead and is never saved.
type Secret struct {
	AccessKey string     `json:"accessKey,omitempty"`
	SecretKey string     `json:"secretKey,omitempty"`
	Password  string     `json:"password,omitempty"`
	Signer    ssh.Signer `json:"-"`
}

// Invalid names the field of the form that is wrong.
type Invalid string

func (f Invalid) Error() string { return "check the field " + string(f) + " of the destination" }

var (
	bucketName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$`)
	regionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	hostName   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
)

// plain is text in one line without control characters.
func plain(s string, most int) bool {
	return len(s) <= most && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validHost(s string) bool { return net.ParseIP(s) != nil || hostName.MatchString(s) }

func validFolder(s string) bool {
	if s == "" {
		return true
	}
	clean := strings.Trim(s, "/")
	if !plain(s, 512) || clean == "" || strings.Contains(s, `\`) || path.Clean(clean) != clean {
		return false
	}
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

// endpoint reads HOST, HOST:PORT or the same with https:// in front.
func endpoint(text string) (string, bool) {
	text = strings.TrimSuffix(strings.TrimPrefix(text, "https://"), "/")
	u, err := url.Parse("https://" + text)
	if err != nil || u.Host != text || !validHost(u.Hostname()) {
		return "", false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", false
		}
		if p == "443" {
			return strings.TrimSuffix(u.Host, ":443"), true
		}
	}
	return u.Host, !strings.HasSuffix(u.Host, ":")
}

// validAddress has the rules of offsite.json.
func validAddress(text string) bool {
	u, err := url.Parse(text)
	if err != nil || len(text) > 1024 || u.Scheme != "https" || !validHost(u.Hostname()) || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(text, "#") || u.RawPath != "" {
		return false
	}
	return u.Path == "" || u.Path == "/" || path.Clean(u.Path) == strings.TrimSuffix(u.Path, "/")
}

// Validate checks the form. The error is Invalid with the name of the field.
func (s Settings) Validate() error {
	field := ""
	_, endpointOK := endpoint(s.Endpoint)
	switch {
	case s.Kind != S3 && s.Kind != SFTP && s.Kind != WebDAV:
		field = "Type"
	case s.Kind == S3 && !plain(s.Provider, 64):
		field = "Provider"
	case s.Kind == S3 && !endpointOK:
		field = "Endpoint"
	case s.Kind == S3 && !regionName.MatchString(s.Region):
		field = "Region"
	case s.Kind == S3 && !bucketName.MatchString(s.Bucket):
		field = "Bucket"
	case s.Kind != WebDAV && !validFolder(s.Folder):
		field = "Folder"
	case s.Kind == SFTP && !validHost(s.Server):
		field = "Server"
	case s.Kind == SFTP && (s.Port < 1 || s.Port > 65535):
		field = "Port"
	case s.Kind != S3 && (s.User == "" || !plain(s.User, 256) || s.Kind == WebDAV && strings.Contains(s.User, ":")):
		field = "User"
	case s.Kind == WebDAV && !validAddress(s.Address):
		field = "Address"
	}
	if field != "" {
		return Invalid(field)
	}
	return nil
}

// Complete says what is missing to sign in.
func (s Settings) Complete(c Secret) error {
	switch {
	case s.Kind == S3 && (c.AccessKey == "" || !plain(c.AccessKey, 256) || strings.ContainsAny(c.AccessKey, " /,")):
		return Invalid("Access key")
	case s.Kind == S3 && (c.SecretKey == "" || !plain(c.SecretKey, 1024)):
		return Invalid("Secret key")
	case s.Kind == SFTP && s.OwnKey && c.Signer == nil:
		return Denied
	case s.Kind != S3 && !(s.Kind == SFTP && s.OwnKey) && (c.Password == "" || !plain(c.Password, 1024)):
		return Invalid("Password")
	}
	return nil
}

// SameAccess says whether saved credentials of s may go to another form of the
// destination: only to the same place and the same user.
func (s Settings) SameAccess(to Settings) bool {
	if s.Kind != to.Kind {
		return false
	}
	switch s.Kind {
	case S3:
		return s.Endpoint == to.Endpoint && s.Provider == to.Provider
	case SFTP:
		return s.SameServer(to) && s.User == to.User && s.OwnKey == to.OwnKey
	}
	return s.Address == to.Address && s.User == to.User
}

// SameServer says whether the confirmed host key still counts.
func (s Settings) SameServer(to Settings) bool {
	return s.Kind == SFTP && to.Kind == SFTP && s.Server == to.Server && s.Port == to.Port
}

// SamePlace says whether copies made with s are still found with the other.
func (s Settings) SamePlace(to Settings) bool {
	folder := strings.Trim(s.Folder, "/") == strings.Trim(to.Folder, "/")
	switch {
	case s.Kind != to.Kind:
		return false
	case s.Kind == S3:
		return s.Endpoint == to.Endpoint && s.Bucket == to.Bucket && folder
	case s.Kind == SFTP:
		// A folder without a slash in front begins at the home of the user.
		return s.SameServer(to) && s.User == to.User && folder && strings.HasPrefix(s.Folder, "/") == strings.HasPrefix(to.Folder, "/")
	}
	return s.Address == to.Address
}

// Place is the address as the dashboard shows it, without the user.
func (s Settings) Place() string {
	switch s.Kind {
	case S3:
		return s.Endpoint
	case SFTP:
		return net.JoinHostPort(s.Server, strconv.Itoa(s.Port))
	}
	return s.Address
}
