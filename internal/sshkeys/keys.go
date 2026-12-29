// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package sshkeys reads and writes the CI lines in root's authorized_keys file.
// It never opens a private key and never changes a setting of the SSH service.
package sshkeys

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// Refusal is the code of a refusal that the dashboard explains.
type Refusal string

const (
	RootLogin        Refusal = "root_login"
	KeysProgram      Refusal = "keys_program"
	AcceptsVariables Refusal = "accept_env"
	KeyPresent       Refusal = "key_present"
	KeysFile         Refusal = "keys_file"
	Unavailable      Refusal = "ssh_unavailable"
)

func (r Refusal) Error() string {
	switch r {
	case RootLogin:
		return "root cannot log in with a key on this server"
	case KeysProgram:
		return "another program supplies the keys of root"
	case AcceptsVariables:
		return "the SSH service accepts environment variables from a client"
	case KeyPresent:
		return "this key is already in the file"
	case KeysFile:
		return "root's file with keys cannot be changed safely"
	case Unavailable:
		return "the SSH service does not answer"
	}
	return string(r)
}

func refuse(r Refusal, format string, args ...any) error {
	return errors.Join(r, fmt.Errorf(format, args...))
}

// Key is one public key: as it stands in a file, without a comment, and its
// SHA-256 as Keelstead saves it.
type Key struct{ Line, Fingerprint string }

// Parse accepts one plain Ed25519 public key, with or without a comment.
func Parse(data []byte) (Key, error) {
	invalid := errors.New("supply one plain Ed25519 public key")
	key, err := plainKey(data)
	if err != nil || key.Type() != ssh.KeyAlgoED25519 {
		return Key{}, invalid
	}
	return keyOf(key), nil
}

// ParsePerson accepts the public key of a person, which may also be an RSA key
// that OpenSSH still takes.
func ParsePerson(data []byte) (Key, error) {
	key, err := plainKey(data)
	if err == nil && key.Type() == ssh.KeyAlgoRSA {
		if k, ok := key.(ssh.CryptoPublicKey).CryptoPublicKey().(*rsa.PublicKey); ok && k.N.BitLen() >= 2048 && k.N.BitLen() <= 16384 {
			return keyOf(key), nil
		}
	}
	if err != nil || key.Type() != ssh.KeyAlgoED25519 {
		return Key{}, errors.New("supply one plain Ed25519 public key, or an RSA one of at least 2048 bits")
	}
	return keyOf(key), nil
}

func plainKey(data []byte) (ssh.PublicKey, error) {
	invalid := errors.New("not one plain public key")
	if len(data) > 4096 || bytes.ContainsAny(bytes.TrimSpace(data), "\r\n") {
		return nil, invalid
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey(data)
	if err != nil || len(rest) != 0 || len(options) > 0 {
		return nil, invalid
	}
	return key, nil
}

func keyOf(key ssh.PublicKey) Key {
	return Key{strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), fingerprint(key.Marshal())}
}

func fingerprint(blob []byte) string { return fmt.Sprintf("%x", sha256.Sum256(blob)) }

// Display writes a fingerprint as OpenSSH does.
func Display(fingerprint string) string {
	sum, err := hex.DecodeString(fingerprint)
	if err != nil {
		return ""
	}
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum)
}

// Undisplay reads the form of OpenSSH.
func Undisplay(text string) (string, bool) {
	sum, err := base64.RawStdEncoding.Strict().DecodeString(strings.TrimPrefix(text, "SHA256:"))
	if err != nil || len(sum) != sha256.Size || !strings.HasPrefix(text, "SHA256:") {
		return "", false
	}
	return hex.EncodeToString(sum), true
}

// program is the only thing that a CI key can start.
const program = "/usr/local/bin/keelstead ci receive "

// Restricted is the line of a new key. It names the site and the key, and works
// only while the list has an active entry for both. What it may do, and who
// sees the site, is not in it.
func Restricted(siteID string, k Key) string {
	return `restrict,command="` + program + siteID + " " + k.Fingerprint + `" ` + k.Line
}

// Entry is a line of root's file that starts Keelstead. Domain and Mode are
// only in the lines from before the list of keys.
type Entry struct{ Domain, SiteID, Mode, Fingerprint string }

func (e Entry) Old() bool { return e.Domain != "" }

func (e Entry) valid() bool {
	return uuid.Validate(e.SiteID) == nil && site.Fingerprint(e.Fingerprint)
}

// Entries finds the lines of CI keys. A line that Keelstead did not write in
// this form is not one, whatever it does.
func Entries(data []byte) (out []Entry) {
	for line := range bytes.Lines(data) {
		if e, ok := entry(line); ok {
			out = append(out, e)
		}
	}
	return
}

// plain drops what the SSH service skips inside a key, and all after a zero
// byte. Only a space or a tab ends a word there.
func plain(line []byte) []byte {
	line, _, _ = bytes.Cut(line, []byte{0})
	return bytes.Map(func(r rune) rune {
		if r == '\v' || r == '\f' || r == '\r' {
			return -1
		}
		return r
	}, line)
}

func entry(line []byte) (Entry, bool) {
	line = plain(line)
	if ignored(line) || !bytes.Contains(line, []byte(program)) {
		return Entry{}, false
	}
	key, _, options, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		return Entry{}, false
	}
	for _, o := range options {
		value, found := strings.CutPrefix(o, `command="`+program)
		if !found {
			continue
		}
		var e Entry
		f := strings.Split(strings.TrimSuffix(value, `"`), " ")
		switch len(f) {
		case 2:
			e = Entry{SiteID: f[0], Fingerprint: f[1]}
		case 4:
			e = Entry{f[0], f[1], f[2], f[3]}
		}
		return e, e.valid() && e.Fingerprint == fingerprint(key.Marshal())
	}
	return Entry{}, false
}

// ignored reports a line that the SSH service skips as well.
func ignored(line []byte) bool {
	line = bytes.TrimLeft(line, " \t")
	return len(line) == 0 || line[0] == '\n' || line[0] == '#'
}

// has reports whether a line has the key in any form: with other options, as
// part of an unreadable line, or with another name in front.
func has(line []byte, fp string) bool {
	if ignored(line) {
		return false
	}
	for word := range bytes.FieldsSeq(plain(line)) {
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			if blob, err := encoding.DecodeString(string(bytes.Trim(word, `"`))); err == nil && fingerprint(blob) == fp {
				return true
			}
		}
	}
	return false
}

func count(data []byte, fp string) (n int) {
	for line := range bytes.Lines(data) {
		if has(line, fp) {
			n++
		}
	}
	return
}

// add puts one line at the end and changes nothing else.
func add(data []byte, line string) []byte {
	out := bytes.Clone(data)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, line+"\n"...)
}

// remove takes out the lines of one key for one site.
func remove(data []byte, siteID, fp string) []byte {
	out := make([]byte, 0, len(data))
	for line := range bytes.Lines(data) {
		if e, ok := entry(line); !ok || e.SiteID != siteID || e.Fingerprint != fp {
			out = append(out, line...)
		}
	}
	return out
}
