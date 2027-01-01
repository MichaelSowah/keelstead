// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sshkeys

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/keelstead/keelstead/internal/helper"
)

// Service asks the SSH service of this server for its own settings.
type Service struct {
	// Ask runs the service in its test mode, which prints the settings.
	Ask    func(ctx context.Context, args ...string) ([]byte, error)
	Home   string
	UID    int
	Groups []string
}

// Root is the service of the server itself.
func Root() Service {
	s := Service{Ask: ask, Home: "/root"}
	u, err := user.LookupId("0")
	if err != nil {
		return s
	}
	s.Home = u.HomeDir
	ids, _ := u.GroupIds()
	for _, id := range ids {
		if g, e := user.LookupGroupId(id); e == nil {
			s.Groups = append(s.Groups, g.Name)
		}
	}
	return s
}

// Ubuntu starts the service at the first connection and makes this empty folder
// then. Without it, the service does not even show its settings.
const folder = "/run/sshd"

func ask(ctx context.Context, args ...string) ([]byte, error) {
	out, err := question(ctx, args...)
	if err == nil || !strings.Contains(err.Error(), "Missing privilege separation directory: "+folder) {
		return out, err
	}
	// The first connection, or another question, can make it at this moment.
	if err = os.Mkdir(folder, 0755); err == nil {
		err = os.Chmod(folder, 0755)
	}
	if err != nil && !os.IsExist(err) {
		return nil, refuse(Unavailable, "%w", err)
	}
	return question(ctx, args...)
}

func question(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	cmd := helper.Command(ctx, "/usr/sbin/sshd", args...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(errs.String()), "\n")
		return nil, refuse(Unavailable, "sshd -T: %s (%w)", first, err)
	}
	return out.Bytes(), nil
}

// settings are the answers of sshd -T: one name with one or more lines.
type settings map[string][]string

func (s settings) first(name string) string {
	if v := s[name]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func parseSettings(data []byte) settings {
	out := settings{}
	for line := range strings.Lines(string(data)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		name = strings.ToLower(name)
		out[name] = append(out[name], strings.TrimSpace(value))
	}
	return out
}

// effective returns what counts for a connection of root from GitHub, whose
// addresses change. An address that is reserved for documentation stands for
// any public one, so a rule for one private network does not count.
func (s Service) effective(ctx context.Context) (settings, int, error) {
	data, err := s.Ask(ctx, "-T")
	if err != nil {
		return nil, 0, err
	}
	port, err := strconv.Atoi(parseSettings(data).first("port"))
	if err != nil || port < 1 || port > 65535 {
		return nil, 0, refuse(Unavailable, "sshd -T names no port")
	}
	data, err = s.Ask(ctx, "-T", "-C", "user=root,host=192.0.2.1,addr=192.0.2.1,laddr=192.0.2.2,lport="+strconv.Itoa(port))
	if err != nil {
		return nil, 0, err
	}
	return parseSettings(data), port, nil
}

// Ports are all ports in the settings of the service.
func (s Service) Ports(ctx context.Context) ([]int, error) {
	data, err := s.Ask(ctx, "-T")
	if err != nil {
		return nil, err
	}
	var out []int
	for _, v := range parseSettings(data)["port"] {
		if port, e := strconv.Atoi(v); e == nil && port > 0 && port <= 65535 {
			out = append(out, port)
		}
	}
	return out, nil
}

// Files returns the files in which the service looks for the keys of root, or
// a refusal if a new key could not work or not safely.
func (s Service) Files(ctx context.Context) ([]string, error) {
	v, _, err := s.effective(ctx)
	if err != nil {
		return nil, err
	}
	if err = s.usable(v); err != nil {
		return nil, err
	}
	return s.named(v)
}

// lines returns the files that can hold a line now, whatever else the settings
// say. If they cannot be read, or name none, these are the usual ones. An error
// says that there may be more.
func (s Service) lines(ctx context.Context) ([]string, error) {
	v, _, err := s.effective(ctx)
	if err != nil {
		return s.usual(), err
	}
	return s.named(v)
}

func (s Service) usual() []string {
	return []string{filepath.Join(s.Home, ".ssh/authorized_keys"), filepath.Join(s.Home, ".ssh/authorized_keys2")}
}

// named returns the files of the settings. One with an unknown name is an error
// beside the others.
func (s Service) named(v settings) (paths []string, err error) {
	for _, pattern := range words(v["authorizedkeysfile"]) {
		if pattern == "none" {
			continue
		}
		path, e := s.expand(pattern)
		if e != nil {
			err = e
		} else if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return s.usual(), cmp.Or(err, refuse(RootLogin, "AuthorizedKeysFile names no file"))
	}
	return
}

// usable refuses settings under which a new key would not work, or could do
// more than its line says. It changes nothing for the keys that are there.
func (s Service) usable(v settings) error {
	switch login := v.first("permitrootlogin"); login {
	case "yes", "prohibit-password", "without-password", "forced-commands-only":
	default:
		return refuse(RootLogin, "PermitRootLogin is %q", login)
	}
	if value := v.first("pubkeyauthentication"); value != "yes" {
		return refuse(RootLogin, "PubkeyAuthentication is %q", value)
	}
	for _, name := range []string{"authorizedkeyscommand", "forcecommand", "chrootdirectory"} {
		value := v.first(name)
		if value == "" || value == "none" {
			continue
		}
		if name == "authorizedkeyscommand" {
			return refuse(KeysProgram, "AuthorizedKeysCommand is %q", value)
		}
		return refuse(RootLogin, "%s is %q, so the key could not start Keelstead", name, value)
	}
	if methods := strings.Fields(strings.Join(v["authenticationmethods"], " ")); len(methods) > 0 && !slices.Contains(methods, "any") && !slices.Contains(methods, "publickey") {
		return refuse(RootLogin, "AuthenticationMethods asks for more than a key: %s", strings.Join(methods, " "))
	}
	for _, name := range []string{"pubkeyacceptedalgorithms", "pubkeyacceptedkeytypes"} {
		if value := v.first(name); value != "" && !matches(strings.Split(value, ","), ssh.KeyAlgoED25519) {
			return refuse(RootLogin, "the service does not accept Ed25519 keys")
		}
	}
	if listed(v["denyusers"], "root", true) || len(words(v["allowusers"])) > 0 && !listed(v["allowusers"], "root", false) {
		return refuse(RootLogin, "AllowUsers or DenyUsers excludes root")
	}
	denied, allowed := false, false
	for _, g := range s.Groups {
		denied = denied || matches(words(v["denygroups"]), g)
		allowed = allowed || matches(words(v["allowgroups"]), g)
	}
	if denied || len(words(v["allowgroups"])) > 0 && !allowed {
		return refuse(RootLogin, "AllowGroups or DenyGroups excludes root")
	}
	for _, name := range words(v["acceptenv"]) {
		if !harmless(name) {
			return refuse(AcceptsVariables, "AcceptEnv is %s", strings.Join(words(v["acceptenv"]), " "))
		}
	}
	return nil
}

// harmless knows the variables for language and color, which the systems accept
// as they come. Any other one could change what Keelstead's program does.
func harmless(name string) bool {
	return name == "LANG" || name == "COLORTERM" || name == "NO_COLOR" || strings.HasPrefix(name, "LC_")
}

func (s Service) expand(pattern string) (string, error) {
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '%' {
			out.WriteByte(pattern[i])
			continue
		}
		if i++; i == len(pattern) {
			return "", refuse(KeysFile, "unknown AuthorizedKeysFile %q", pattern)
		}
		switch pattern[i] {
		case '%':
			out.WriteByte('%')
		case 'h':
			out.WriteString(s.Home)
		case 'u':
			out.WriteString("root")
		case 'U':
			out.WriteString("0")
		default:
			return "", refuse(KeysFile, "unknown AuthorizedKeysFile %q", pattern)
		}
	}
	path := out.String()
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.Home, path)
	}
	return filepath.Clean(path), nil
}

func words(lines []string) []string { return strings.Fields(strings.Join(lines, " ")) }

// listed applies AllowUsers and DenyUsers. A pattern for one address cannot
// let GitHub in, and one that keeps an address out says nothing about GitHub.
func listed(lines []string, name string, deny bool) bool {
	for _, p := range words(lines) {
		who, from, limited := strings.Cut(p, "@")
		if limited && strings.Trim(from, "*") != "" {
			continue
		}
		if matches([]string{who}, name) {
			return true
		}
	}
	return false
}

// matches knows the two wildcards of the SSH service.
func matches(patterns []string, name string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return glob(p, name) })
}

func glob(p, name string) bool {
	switch {
	case p == "":
		return name == ""
	case p[0] == '*':
		return glob(p[1:], name) || name != "" && glob(p, name[1:])
	}
	return name != "" && (p[0] == '?' || p[0] == name[0]) && glob(p[1:], name[1:])
}

// View is what the page of a site needs from the SSH service. Problem says why
// a new key would not work here, or why the lines cannot be read. Partial says
// that there can be more lines than these.
type View struct {
	Port    int
	HostKey string
	Entries []Entry
	Problem error
	Partial bool
}

// Look reads the settings, the public host key and the CI lines.
func (s Service) Look(ctx context.Context) (out View) {
	v, port, err := s.effective(ctx)
	paths, unnamed := s.usual(), err
	var refused, nameless error
	if err == nil {
		out.Port = port
		out.HostKey, nameless = hostKey(v)
		refused = s.usable(v)
		paths, unnamed = s.named(v)
	}
	entries, unread := list(paths)
	out.Entries, out.Partial = entries, unnamed != nil || unread != nil
	out.Problem = cmp.Or(refused, unnamed, unread, nameless)
	return
}

// hostKey returns the Ed25519 host key of this server. It reads only the public
// file beside the private one.
func hostKey(v settings) (string, error) {
	for _, path := range v["hostkey"] {
		if !filepath.IsAbs(path) {
			continue
		}
		data, e := readSmall(path + ".pub")
		if e != nil {
			continue
		}
		if k, e := Parse(data); e == nil {
			return k.Line, nil
		}
	}
	return "", refuse(Unavailable, "the service has no Ed25519 host key with a readable .pub file")
}

// KnownHosts is the line that lets GitHub recognize this server at exactly
// this address and port.
func KnownHosts(host string, port int, key string) string {
	return knownhosts.Normalize(host+":"+strconv.Itoa(port)) + " " + key
}

const maxFile = 1 << 20

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err == nil && len(data) > maxFile {
		err = refuse(KeysFile, "%s is larger than 1 MiB", path)
	}
	return data, err
}
