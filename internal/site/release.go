// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Release is what an operator chooses for a container release. Label is a
// name to recognize it by. Names supplies the standard database variables. An
// empty value of Serving keeps the one of the site.
type Release struct {
	Image, Folder, Label string
	Names                bool
	Serving              Serving
	// Tree is empty for a finished image.
	Tree Tree
	// Saved says that this is a next version, so the folders and commands in
	// Tree are the ones that are saved for the site. The transaction that records
	// it checks that. Otherwise it repeats a version with its own.
	Saved bool
	// LeaveOut is what backups and copies leave out of each kept folder, by its
	// path. Only the first version of a site brings it, see inventory.SaveFolders
	// for the later ones.
	LeaveOut map[string][]string
	// Groups are the package groups that the files of a Python version were
	// checked with. The site keeps them for the next time. Nil changes nothing.
	Groups []string
	// repeated says that this is an earlier version again. See Site.Inherit.
	repeated bool
}

// Release repeats a version. Its port and health path belong to its image. The
// limits belong to the site, so they are those of today.
func (c Candidate) Release() Release {
	return Release{Image: c.Image, Folder: c.Folder, Label: c.Label, Names: c.Names, Serving: Serving{Port: c.Serving.Port, Health: c.Serving.Health}, Tree: c.Tree.Choice(), repeated: true}
}

// Repeats reports an earlier version again.
func (r Release) Repeats() bool { return r.repeated }

var (
	SetupUpgrade = errors.New("this choice requires inventory schema 29; run keelstead inventory upgrade --to=29 first")
	ErrPrivate   = errors.New("this site is private; put it online first")
	ErrSetupOpen = errors.New("this site's setup is not finished; choose Continue on the site to run its migrations and put it online")
)

// ValidLabel accepts one short line of visible text, such as an image tag or
// what an operator types.
func ValidLabel(value string) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= 128 && value == strings.TrimSpace(value) &&
		!strings.ContainsFunc(value, func(r rune) bool { return !unicode.IsPrint(r) })
}

var connectionNames = []string{"DATABASE_URL", "DB_URL", "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"}

func namesOn(engine string) []string {
	if engine == MySQL {
		return append(slices.Clone(connectionNames), "DB_SOCKET")
	}
	return slices.Clone(connectionNames)
}

// Links reports whether a variable can take its value from this database.
func (d Database) Links(name string) bool {
	return d.ID != "" && slices.Contains(namesOn(d.Engine), name)
}

// Follow returns the values of linked settings, by the name of the setting.
func (d Database) Follow(to Clients, links map[string]string, role, password string) ([]string, error) {
	supplied := map[string]string{}
	for _, v := range d.Connection(to, role, password) {
		name, value, _ := strings.Cut(v, "=")
		supplied[name] = value
	}
	var out []string
	for name, from := range links {
		value, ok := supplied[from]
		if !ok {
			return nil, errors.New("the database of this site has no " + from + " for " + name)
		}
		out = append(out, name+"="+value)
	}
	return out, nil
}

// ConnectionNames lists the standard variables a site can get with its
// managed database, beside PG*. One value set by hand turns them all off, so
// that an application never reads half of each. On MySQL every type of site gets
// them, because it has nothing like PG*.
func (s Spec) ConnectionNames(engine string, settings map[string]Setting) []string {
	if s.Type != "php" && engine != MySQL {
		return nil
	}
	return unlessSet(engine, settings)
}

// Clients are the programs that a database address is written for. Each language
// has its own way to name the socket.
type Clients int

const (
	UsualClients Clients = iota
	NodeClients
	GoClients
	PythonClients
	// ImageClients get the usual address. Nobody knows what is in the image.
	ImageClients
)

// Clients are those of this site.
func (s Site) Clients() Clients {
	switch {
	case s.Type == "node" && s.NodeClients:
		return NodeClients
	case s.Type == "go" && s.GoClients:
		return GoClients
	case s.Type == "python":
		return PythonClients
	case s.Type == "docker" && s.OwnImage.Clients:
		return ImageClients
	}
	return UsualClients
}

// ConnectionNames adds the sites that get them on both engines.
func (s Site) ConnectionNames(engine string, settings map[string]Setting) []string {
	if s.Clients() != UsualClients {
		return unlessSet(engine, settings)
	}
	return s.Spec.ConnectionNames(engine, settings)
}

func unlessSet(engine string, settings map[string]Setting) []string {
	names := namesOn(engine)
	for name := range settings {
		if slices.Contains(names, name) {
			return nil
		}
	}
	return names
}

// DatabaseVariables lists the variables a site gets for one of its databases.
// Every one after the first has its own name in front, on any type of site.
func (s Site) DatabaseVariables(d Database, settings map[string]Setting) []string {
	if d.ID == s.Database.ID {
		return s.ConnectionNames(d.Engine, settings)
	}
	names := d.prefixed(namesOn(d.Engine))
	for _, name := range names {
		if _, own := settings[name]; own {
			return nil
		}
	}
	return names
}

func (d Database) prefixed(list []string) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = strings.ToUpper(d.Name) + "_" + v
	}
	return out
}

// FurtherConnection returns the values of DatabaseVariables for the
// application's own login, for a database after the first.
func (d Database) FurtherConnection(to Clients, role, password string) []string {
	return d.prefixed(d.Connection(to, role, password))
}

// Connection returns the values of ConnectionNames in the same order. The
// host in the address itself is ignored. An empty one is refused by Laravel. In
// an address for MySQL the clients of Node.js know the socket by another name,
// see Site.NodeClients. They refuse names that they do not know. The driver of
// Go reads no address at all, but a line of its own. For PostgreSQL, Go and
// Python get an address without a computer, because Django would use that one
// and not the socket.
func (d Database) Connection(to Clients, role, password string) []string {
	u := url.URL{Scheme: "postgresql", User: url.UserPassword(role, password), Host: "localhost:5432", Path: "/" + d.Physical(), RawQuery: url.Values{"host": {Socket}}.Encode()}
	kind, host, port := "pgsql", Socket, "5432"
	if to == GoClients || to == PythonClients {
		u.Host = ""
	}
	if to == GoClients {
		u.Scheme = "postgres"
	}
	if d.MySQL() {
		// Every client takes localhost for the socket, never for a port.
		kind, host, port = MySQL, "localhost", "3306"
		u.Scheme, u.Host, u.RawQuery = MySQL, host+":"+port, "unix_socket="+MySQLSocketFile
		if to == NodeClients {
			u.RawQuery = "socketPath=" + MySQLSocketFile
		}
	}
	address := u.String()
	if d.MySQL() && to == GoClients {
		address = role + ":" + password + "@unix(" + MySQLSocketFile + ")/" + url.PathEscape(d.Physical())
	}
	values := []string{address, address, kind, host, port, d.Physical(), role, password}
	if d.MySQL() {
		values = append(values, MySQLSocketFile)
	}
	names := namesOn(d.Engine)
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = names[i] + "=" + v
	}
	return out
}
