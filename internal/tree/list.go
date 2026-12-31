// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package tree keeps the prepared files of versions, code included. Unlike the
// public trees of package static, only root can reach them. A container gets
// one of them read-only.
package tree

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The limits of one version, unpacked.
const (
	MaxBytes = 500 << 20
	MaxFiles = 50000
	MaxDepth = 32
	maxLinks = 16
)

// Kinds of entries. A regular file has none.
const (
	Folder = "folder"
	Link   = "link"
)

type Entry struct {
	Path       string
	Kind       string `json:",omitzero"`
	Bytes      int64  `json:",omitzero"`
	SHA256     string `json:",omitzero"`
	Executable bool   `json:",omitzero"`
	Target     string `json:",omitzero"` // Of a link.
}

// List names every entry of a tree, sorted by path. Empty folders are in it
// too: a writable folder can only appear in a container where one exists.
type List struct {
	Entries []Entry
	Bytes   int64
	// Installed says that Composer made the vendor folder for one PHP version. A
	// project that came with its own keeps that.
	Installed bool `json:",omitempty"`
}

func (l List) encode() []byte {
	b, _ := json.Marshal(l)
	return b
}

// Digest names the tree. It covers all names, contents and permissions.
func (l List) Digest() string { return fmt.Sprintf("%x", sha256.Sum256(l.encode())) }

// Shown makes a name from an archive safe to show and to store. It cuts a long
// one in the middle.
func Shown(name string) string {
	if len(name) > 2000 {
		name = name[:1000] + name[len(name)-1000:]
	}
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(name, "?"))
	if r := []rune(name); len(r) > 200 {
		name = string(r[:100]) + "…" + string(r[len(r)-99:])
	}
	return name
}

// SafePath accepts a path that stays inside the project, whatever it looks like.
func SafePath(name string) error {
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) || path.IsAbs(name) || path.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("unsafe path %q", Shown(name))
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r == '\\' || unicode.IsControl(r) || r == utf8.RuneError }) {
		return fmt.Errorf("unsupported character in the path %q", Shown(name))
	}
	if slices.ContainsFunc(strings.Split(name, "/"), func(p string) bool { return len(p) > 255 }) {
		return fmt.Errorf("a name in %q is too long", Shown(name))
	}
	return nil
}

// ValidName accepts a path that a version can have. Signs that change the
// direction of a text make a program look like a picture, so the project itself
// cannot have them. A package in vendor can: nobody there can rename a file, and
// some packages test with such names. Signs that nobody sees are allowed
// everywhere, and whoever shows a name replaces them, see archive.Shown.
func ValidName(name string) error {
	if err := SafePath(name); err != nil {
		return err
	}
	if !strings.HasPrefix(name, "vendor/") && strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Bidi_Control, r) }) {
		return fmt.Errorf("unsupported character in the path %q", Shown(name))
	}
	if strings.Count(name, "/") >= MaxDepth {
		return fmt.Errorf("%q has more than %d levels", Shown(name), MaxDepth)
	}
	return nil
}

// validTarget accepts a link that stays in the project. It can only go up at
// its start. After a name, ".." would follow whatever that name is by then, and
// a site can replace what is in its writable folders.
func validTarget(name, target string) error {
	bad := fmt.Errorf("the link %q leads out of the project or has an unsupported form", Shown(name))
	if target == "" || path.IsAbs(target) || path.Clean(target) != target {
		return bad
	}
	if whole := path.Join(path.Dir(name), target); whole != "." && ValidName(whole) != nil {
		return bad
	}
	return nil
}

// index finds entries by path.
type index map[string]Entry

func (l List) index() index {
	m := make(index, len(l.Entries))
	for _, e := range l.Entries {
		m[e.Path] = e
	}
	return m
}

// check verifies the whole list, however it was made.
func (l List) check() error {
	if len(l.Entries) > MaxFiles {
		return fmt.Errorf("more than %d files and folders", MaxFiles)
	}
	all := l.index()
	seen := make(map[string]string, len(l.Entries))
	var total int64
	for i, e := range l.Entries {
		if err := ValidName(e.Path); err != nil {
			return err
		}
		if i > 0 && l.Entries[i-1].Path >= e.Path {
			return errors.New("unsorted list of files")
		}
		if other, ok := seen[strings.ToLower(e.Path)]; ok {
			return fmt.Errorf("%q and %q differ only in capital letters", Shown(other), Shown(e.Path))
		}
		seen[strings.ToLower(e.Path)] = e.Path
		if dir := path.Dir(e.Path); dir != "." && all[dir].Kind != Folder {
			return fmt.Errorf("%q is not in a folder", Shown(e.Path))
		}
		plain := e.Bytes == 0 && e.SHA256 == "" && !e.Executable
		switch e.Kind {
		case "":
			if !digest.MatchString(e.SHA256) || e.Bytes < 0 || e.Target != "" {
				return fmt.Errorf("invalid file %q", Shown(e.Path))
			}
			if total += e.Bytes; total > MaxBytes {
				return fmt.Errorf("more than %d MiB unpacked", MaxBytes>>20)
			}
		case Folder:
			if !plain || e.Target != "" {
				return fmt.Errorf("invalid folder %q", Shown(e.Path))
			}
		case Link:
			if !plain {
				return fmt.Errorf("invalid link %q", Shown(e.Path))
			}
			if err := validTarget(e.Path, e.Target); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported entry %q", Shown(e.Path))
		}
	}
	if total != l.Bytes {
		return errors.New("wrong size of the files")
	}
	for _, e := range l.Entries {
		if e.Kind == Link {
			if _, err := all.resolve(e.Path, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

// resolve follows every link in a path. What does not exist stays in the
// answer: a site can create it later if it is in a writable folder. The path
// ends where it enters one. What is there belongs to the site, which can
// replace a link in it at any time.
func (all index) resolve(name string, writable []string) (string, error) {
	todo, at := strings.Split(name, "/"), "."
	for links := 0; len(todo) > 0 && !insideAny(at, writable); {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case ".", "":
			continue
		case "..":
			if at == "." {
				return "", fmt.Errorf("the link %q leads out of the project", Shown(name))
			}
			at = path.Dir(at)
			continue
		}
		at = path.Join(at, part)
		if e := all[at]; e.Kind == Link {
			if links++; links > maxLinks {
				return "", fmt.Errorf("the link %q goes in a circle", Shown(name))
			}
			at = path.Dir(at)
			todo = append(strings.Split(e.Target, "/"), todo...)
		}
	}
	return at, nil
}

// Resolver returns a function that follows the links in a path. What does not
// exist stays in the answer, and the path ends where it enters a writable
// folder.
func (l List) Resolver() func(name string, writable []string) (string, error) {
	return l.index().resolve
}

// HasFolder reports a real folder, not a link to one.
func (l List) HasFolder(name string) bool {
	if name == "." {
		return true
	}
	i, found := slices.BinarySearchFunc(l.Entries, name, func(e Entry, n string) int { return strings.Compare(e.Path, n) })
	return found && l.Entries[i].Kind == Folder
}

// StartFolders returns the folders whose index.php the server in Keelstead's
// PHP images runs for an address without a file, those with the fewest levels
// first. It follows links to a file, and the spelling has to be exact.
func (l List) StartFolders() []string {
	all, out := l.index(), []string{}
	for _, e := range l.Entries {
		if path.Base(e.Path) != "index.php" || e.Kind == Folder {
			continue
		}
		if real, err := all.resolve(e.Path, nil); err != nil {
			continue
		} else if at, ok := all[real]; ok && at.Kind == "" {
			out = append(out, path.Dir(e.Path))
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(FolderLevels(a), FolderLevels(b)), strings.Compare(a, b))
	})
	return out
}

// FolderLevels is 0 for the project itself.
func FolderLevels(name string) int {
	if name == "." {
		return 0
	}
	return strings.Count(name, "/") + 1
}

func inside(name, folder string) bool {
	return name == folder || strings.HasPrefix(name, folder+"/")
}

func insideAny(name string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return inside(name, f) })
}

// Programs matches a path that the server in Keelstead's PHP images never
// serves from a writable folder. Its file has the same text.
const Programs = `(?i)\.(php[0-9]?|phtml|phar|inc)([./]|$)`

var (
	programs      = regexp.MustCompile(Programs)
	webAddress    = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	errAddresses  = errors.New("too many web addresses lead into a writable folder; remove links from the root folder")
	errAddressing = errors.New("a link below the root folder goes in a circle, so Keelstead cannot tell which web addresses lead into a writable folder")
)

// Visitors returns the web addresses that lead into a writable folder, below
// the root folder or through a link from there. A file that a visitor uploads
// must never run, so the server in the image runs none at these addresses. It
// also runs an index.php for an address that does not name it, so none of them
// can have the name of a program.
func (l List) Visitors(root string, writable []string) ([]string, error) {
	all := l.index()
	children := map[string][]Entry{}
	for _, e := range l.Entries {
		dir := path.Dir(e.Path)
		children[dir] = append(children[dir], e)
	}
	var out []string
	steps, circle := 0, false
	open := map[string]bool{}
	var walk func(dir, address string) error
	walk = func(dir, address string) error {
		if open[dir] {
			circle = true
			return nil
		}
		open[dir] = true
		defer delete(open, dir)
		for _, e := range children[dir] {
			if steps++; steps > 4*MaxFiles {
				return errAddresses
			}
			real, err := all.resolve(e.Path, writable)
			if err != nil {
				return err
			}
			next := address + "/" + path.Base(e.Path)
			if insideAny(real, writable) {
				if programs.MatchString(next) {
					return fmt.Errorf("the site could replace the program at the web address %q, because it leads into a writable folder", Shown(next))
				}
				if !webAddress.MatchString(next) {
					return fmt.Errorf("visitors can reach a writable folder at %q; its address can only have letters, digits, dots, hyphens and underscores", Shown(next))
				}
				if out = append(out, next); len(out) > 32 {
					return errAddresses
				}
			} else if real == "." || all[real].Kind == Folder {
				if err = walk(real, next); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return nil, err
	}
	if circle && len(out) > 0 {
		return nil, errAddressing
	}
	slices.Sort(out)
	return out, nil
}

// BadLink returns the first of these links that leads out of the project, has
// an unsupported form or goes in a circle with others.
func BadLink(links []Entry) string {
	all := List{Entries: links}.index()
	for _, e := range links {
		if validTarget(e.Path, e.Target) != nil {
			return e.Path
		}
		if _, err := all.resolve(e.Path, nil); err != nil {
			return e.Path
		}
	}
	return ""
}
