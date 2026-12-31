// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package pybuild

import (
	"context"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/program"
	"github.com/keelstead/keelstead/internal/site"
)

// Foreign is a package whose compiled parts all belong to other systems.
type Foreign struct {
	Package string
	Systems []string // Such as macos, windows, alpine, amd64 or python-3.13.
}

// tag is in the name of most compiled parts: cpython-314-aarch64-linux-gnu.
var tag = regexp.MustCompile(`\.cpython-3(\d+)t?-(?:[a-z0-9_]+-linux-(gnu|musl))?`)

// Foreign names the packages that cannot be loaded on a server with this
// processor and this version of Python, such as 3.14.
func (b *Build) Foreign(ctx context.Context, arch, release string) ([]Foreign, error) {
	type group struct {
		systems []string
		fits    bool
	}
	groups := map[string]*group{}
	for _, e := range b.List.Entries {
		ext := path.Ext(e.Path)
		if e.Kind != "" || ext != ".so" && ext != ".pyd" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := e.Path
		if rest, ok := strings.CutPrefix(e.Path, site.PackagesFolder+"/"); ok {
			// The libraries of numpy are in numpy.libs, and some packages are only
			// one file, such as _cffi_backend.cpython-314-….so.
			name, _, _ = strings.Cut(rest, "/")
			name, _, _ = strings.Cut(name, ".")
		}
		system, err := b.system(e.Path, arch, release)
		if err != nil {
			return nil, err
		}
		if system == "text" {
			continue // Such as a script for the linker.
		}
		g := groups[name]
		if g == nil {
			g = &group{}
			groups[name] = g
		}
		if system == "" {
			g.fits = g.fits || tag.MatchString(path.Base(e.Path)) || !strings.Contains(e.Path, ".libs/")
		} else if !slices.Contains(g.systems, system) {
			g.systems = append(g.systems, system)
		}
	}
	var out []Foreign
	for name, g := range groups {
		if !g.fits && len(g.systems) > 0 {
			slices.Sort(g.systems)
			out = append(out, Foreign{Package: name, Systems: g.systems})
		}
	}
	slices.SortFunc(out, func(a, b Foreign) int { return strings.Compare(a.Package, b.Package) })
	return out, nil
}

// system returns what does not fit, or nothing if the file fits.
func (b *Build) system(name, arch, release string) (string, error) {
	f, err := b.Files.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, program.HeadSize)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	m := tag.FindStringSubmatch(path.Base(name))
	switch system, made := program.Kind(head[:n]); {
	case system == "":
		return "text", nil
	case system != program.Linux:
		return system, nil
	case made != arch:
		return made, nil
	case m == nil:
	case m[2] == "musl":
		return "alpine", nil
	case "3."+m[1] != release:
		return "python-3." + m[1], nil
	}
	return "", nil
}
