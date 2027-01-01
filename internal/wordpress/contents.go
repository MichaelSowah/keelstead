// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The folders of WordPress for what is added to it.
const (
	PluginFolder   = "wp-content/plugins"
	ThemeFolder    = "wp-content/themes"
	LanguageFolder = "wp-content/languages"
	UploadFolder   = "wp-content/uploads"
)

// Folders are the writable folders of a site in one mode. In standard its plugins,
// themes and translations belong to the site, because its own administrators change
// them. The others start empty with each version.
func Folders(mode string) (kept, made []string) {
	kept, made = []string{UploadFolder}, []string{"wp-content/cache"}
	if mode == Standard {
		kept = append(kept, PluginFolder, ThemeFolder, LanguageFolder)
		made = append(made, "wp-content/upgrade", "wp-content/upgrade-temp-backup")
	}
	return kept, made
}

// Part is a plugin or a theme of a version. ID is the name of its folder, or of
// its file for a plugin without a folder.
type Part struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Version string `json:"version,omitempty"`
}

// Contents is what Keelstead knows about the WordPress of one version. In the
// mode standard its parts lie in kept folders and can change at any time, so they
// are not listed.
type Contents struct {
	Version string `json:"version"`
	Mode    string `json:"mode"`
	Parts   []Part `json:"parts"`
}

const (
	maxParts    = 500
	maxContents = 256 << 10
)

func sortParts(parts []Part) {
	slices.SortFunc(parts, func(a, b Part) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID)) })
}

// In returns the same contents for a mode.
func (c Contents) In(mode string) Contents {
	c.Mode = mode
	if mode == Standard {
		c.Parts = nil
	}
	return c
}

// Encode returns the one text for these contents, whatever their order.
func (c Contents) Encode() string {
	c.Parts = append([]Part{}, c.Parts...)
	sortParts(c.Parts)
	b, _ := json.Marshal(c)
	return string(b)
}

// ReadContents reads the text of a version and checks all of it again.
func ReadContents(text string) (c Contents, err error) {
	bad := errors.New("invalid record of WordPress in a version")
	if len(text) > maxContents || json.Unmarshal([]byte(text), &c) != nil || c.Encode() != text ||
		!validVersion(c.Version) || !Mode(c.Mode) || c.Mode == Standard && len(c.Parts) > 0 || len(c.Parts) > maxParts {
		return c, bad
	}
	for i, p := range c.Parts {
		if p.Kind != Plugin && p.Kind != Theme || !validPart(p) || i > 0 && c.Parts[i-1].Kind == p.Kind && c.Parts[i-1].ID == p.ID {
			return c, bad
		}
	}
	return c, nil
}

// ValidID says whether a plugin or a theme can have this name. For WP-CLI one that
// begins with a dash would be an option.
func ValidID(id string) bool {
	return id != "" && len(id) <= 200 && id[0] != '.' && id[0] != '-' && !strings.ContainsAny(id, `/\`) && line(id, 200) == id
}

func validPart(p Part) bool {
	return ValidID(p.ID) &&
		line(p.Title, 120) == p.Title && line(p.Version, 40) == p.Version
}

var coreVersion = regexp.MustCompile(`(?m)^\$wp_version\s*=\s*'([^']*)'\s*;`)

// Look reads which WordPress is in these files. It reads text and runs nothing.
// Without WordPress at the top, ok is false.
func Look(files fs.FS) (c Contents, ok bool, err error) {
	raw, err := head(files, "wp-includes/version.php", 64<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false, nil
	} else if err != nil {
		return c, false, err
	}
	found := coreVersion.FindSubmatch(raw)
	if found == nil || !validVersion(string(found[1])) {
		return c, false, nil
	}
	c.Version = string(found[1])
	c.Parts, err = Parts(files)
	return c, err == nil, err
}

// Parts lists the plugins and themes in these files.
func Parts(files fs.FS) (parts []Part, err error) {
	for _, where := range []struct{ kind, folder string }{{Plugin, PluginFolder}, {Theme, ThemeFolder}} {
		list, err := fs.ReadDir(files, where.folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, e := range list {
			p := Part{Kind: where.kind, ID: e.Name()}
			found := false
			switch dir := path.Join(where.folder, e.Name()); {
			case e.IsDir() && where.kind == Theme:
				found, err = p.readTheme(files, dir)
			case e.IsDir():
				found, err = p.readPlugin(files, dir)
			case where.kind == Plugin && phpFile(e):
				found, err = p.read(files, dir)
			}
			if err != nil {
				return nil, err
			}
			if found && validPart(p) {
				parts = append(parts, p)
			}
			if len(parts) > maxParts {
				return nil, errors.New("more than 500 plugins and themes")
			}
		}
	}
	sortParts(parts)
	return parts, nil
}

// phpFile leaves out links. A site can point one at any place.
func phpFile(e fs.DirEntry) bool {
	return e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".php")
}

func (p *Part) readTheme(files fs.FS, dir string) (bool, error) {
	list, err := fs.ReadDir(files, dir)
	if err != nil || !slices.ContainsFunc(list, func(e fs.DirEntry) bool { return e.Name() == "style.css" && e.Type().IsRegular() }) {
		return false, err
	}
	return p.read(files, path.Join(dir, "style.css"))
}

// readPlugin looks for the file with the header, as WordPress does: directly in
// the folder of the plugin.
func (p *Part) readPlugin(files fs.FS, dir string) (bool, error) {
	list, err := fs.ReadDir(files, dir)
	if err != nil {
		return false, err
	}
	for _, e := range list {
		if !phpFile(e) {
			continue
		}
		if found, err := p.read(files, path.Join(dir, e.Name())); found || err != nil {
			return found, err
		}
	}
	return false, nil
}

// Main finds the file with the header of a plugin or a theme, below its folder, and
// the address where its author wants updates to come from.
func Main(files fs.FS, p Part) (name, updates string, err error) {
	dir, names := path.Join(PluginFolder, p.ID), []string{"."}
	if p.Kind == Theme {
		dir, names = path.Join(ThemeFolder, p.ID), []string{"style.css"}
	} else if i, err := fs.Stat(files, dir); err != nil {
		return "", "", err
	} else if i.IsDir() {
		list, err := fs.ReadDir(files, dir)
		if err != nil {
			return "", "", err
		}
		names = nil
		for _, e := range list {
			if phpFile(e) {
				names = append(names, e.Name())
			}
		}
	}
	for _, name := range names {
		var found Part
		found.Kind = p.Kind
		if ok, err := found.read(files, path.Join(dir, name)); err != nil {
			return "", "", err
		} else if ok {
			raw, err := head(files, path.Join(dir, name), headerSize)
			return name, line(field(raw, "Update URI"), 300), err
		}
	}
	return "", "", fs.ErrNotExist
}

// headerSize is how much of a file WordPress reads for its header.
const headerSize = 8 << 10

func (p *Part) read(files fs.FS, name string) (bool, error) {
	raw, err := head(files, name, headerSize)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	title := map[string]string{Plugin: "Plugin Name", Theme: "Theme Name"}[p.Kind]
	p.Title, p.Version = field(raw, title), line(field(raw, "Version"), 40)
	p.Title = line(tag.ReplaceAllString(p.Title, ""), 120)
	return p.Title != "", nil
}

var header = map[string]*regexp.Regexp{}

func init() {
	for _, name := range []string{"Plugin Name", "Theme Name", "Version", "Update URI"} {
		header[name] = regexp.MustCompile(`(?mi)^(?:[ \t]*<\?php)?[ \t/*#@]*` + name + `:(.*)$`)
	}
}

func field(raw []byte, name string) string {
	found := header[name].FindSubmatch(raw)
	if found == nil {
		return ""
	}
	text, _, _ := strings.Cut(string(found[1]), "*/")
	text, _, _ = strings.Cut(text, "?>")
	return strings.TrimSpace(text)
}

func head(files fs.FS, name string, size int64) ([]byte, error) {
	f, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil {
		return nil, err
	} else if !i.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return io.ReadAll(io.LimitReader(f, size))
}
