// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package nodebuild

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Server is where the build is going to run. Every image has the usual C
// library of Debian.
type Server struct {
	Arch string // As Go names it: amd64 or arm64.
	ABI  string // process.versions.modules of the Node.js version.
}

// Foreign is a package whose compiled parts all belong to other systems.
type Foreign struct {
	Package string   `json:"package"`
	Systems []string `json:"systems"` // Such as macos, windows, alpine, amd64 or node-137.
}

// platform are the words with which packages name a system. The parts of one
// package for several systems often are packages of their own, and one of them
// is enough.
var platform = map[string]bool{"darwin": true, "macos": true, "osx": true, "linux": true, "linuxmusl": true, "win32": true, "windows": true, "win": true,
	"freebsd": true, "openbsd": true, "netbsd": true, "android": true, "sunos": true, "aix": true, "openharmony": true,
	"x64": true, "x86": true, "amd64": true, "ia32": true, "arm64": true, "aarch64": true, "arm": true, "armv6": true, "armv7": true, "armv7l": true, "ppc64": true,
	"ppc64le": true, "s390x": true, "riscv64": true, "loong64": true, "mips64el": true, "universal": true,
	"gnu": true, "glibc": true, "musl": true, "msvc": true, "gnueabihf": true, "musleabihf": true, "eabi": true, "eabihf": true}

// family is the name of a package without the words for a system.
func family(name string) (string, bool) {
	scope, base := path.Split(name)
	words := strings.FieldsFunc(base, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	kept := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return platform[strings.ToLower(w)] })
	if len(kept) == len(words) {
		return name, false
	}
	// A package such as @node-rs/argon2-linux-x64-gnu belongs to
	// @node-rs/argon2, and @esbuild/linux-x64 to the scope.
	return scope + strings.Join(kept, "-"), true
}

// packageOf returns the package that a file belongs to, and where it is.
func packageOf(name string) (pkg, dir string) {
	at := strings.LastIndex("/"+name, "/node_modules/")
	if at < 0 {
		return "", "."
	}
	base := name[:at+len("node_modules/")]
	parts := strings.Split(name[len(base):], "/")
	n := 1
	if strings.HasPrefix(parts[0], "@") {
		n = 2
	}
	if len(parts) <= n {
		return "", "."
	}
	pkg = strings.Join(parts[:n], "/")
	return pkg, base + pkg
}

// Foreign names the packages that cannot be loaded on this server. It reads the
// compiled parts that Node.js itself loads, which end in .node. Other programs
// in a package can be there for a reason that nobody here knows.
func (b *Build) Foreign(ctx context.Context, server Server) ([]Foreign, error) {
	type group struct {
		name    string
		systems []string
		fits    bool
	}
	groups := map[string]*group{}
	elsewhere := map[string]bool{} // By the folder of a package.
	for _, e := range b.list.Entries {
		if e.Kind != "" || path.Ext(e.Path) != ".node" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pkg, dir := packageOf(e.Path)
		name, split := family(pkg)
		if pkg == "" {
			name = path.Dir(e.Path) // The project's own compiled part.
		} else if !split {
			skip, known := elsewhere[dir]
			if !known {
				skip = b.elsewhere(dir)
				elsewhere[dir] = skip
			}
			if skip {
				continue
			}
		}
		systems, err := b.system(e.Path, server)
		if errors.Is(err, errNoProgram) {
			continue // Such as an example in the tests of a package.
		}
		if err != nil {
			return nil, err
		}
		g := groups[name]
		if g == nil {
			g = &group{name: pkg}
			if pkg == "" {
				g.name = e.Path
			}
			groups[name] = g
		}
		g.fits = g.fits || len(systems) == 0
		for _, s := range systems {
			if !slices.Contains(g.systems, s) {
				g.systems = append(g.systems, s)
			}
		}
	}
	var out []Foreign
	for _, g := range groups {
		if !g.fits {
			slices.Sort(g.systems)
			out = append(out, Foreign{Package: g.name, Systems: g.systems})
		}
	}
	slices.SortFunc(out, func(a, b Foreign) int { return strings.Compare(a.Package, b.Package) })
	return out, nil
}

// elsewhere reports a package that is only for other systems by design, such as
// fsevents. npm would not install it here, and the others do without it.
func (b *Build) elsewhere(dir string) bool {
	all := b.manifest(path.Join(dir, "package.json")).OS
	return len(all) > 0 && !slices.Contains(all, "linux") && !slices.ContainsFunc(all, func(v string) bool { return strings.HasPrefix(v, "!") })
}

var (
	registered = regexp.MustCompile(`node_register_module_v(\d{1,4})\x00`)
	musl       = []byte("libc.musl-")
	glibc      = []byte("libc.so.6\x00")
)

var errNoProgram = errors.New("not a compiled program")

// system returns what does not fit, or nothing if the file fits this server.
func (b *Build) system(name string, server Server) ([]string, error) {
	f, err := b.files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, 20)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("\x7fELF")) && n == 20 && head[5] == 1:
	case bytes.HasPrefix(head, []byte("MZ")):
		return []string{"windows"}, nil
	case n >= 4 && macho[binary.BigEndian.Uint32(head)]:
		return []string{"macos"}, nil
	default:
		return nil, errNoProgram
	}
	if arch := machines[binary.LittleEndian.Uint16(head[18:])]; arch != server.Arch {
		if arch == "" {
			arch = "unknown"
		}
		return []string{arch}, nil
	}
	return scan(f, server)
}

var macho = map[uint32]bool{0xcffaedfe: true, 0xcefaedfe: true, 0xcafebabe: true, 0xcafebabf: true, 0xfeedfacf: true, 0xfeedface: true}

var machines = map[uint16]string{0x3e: "amd64", 0xb7: "arm64", 0x28: "arm", 0x03: "386", 0x15: "ppc64le", 0x16: "s390x", 0xf3: "riscv64", 0x102: "loong64"}

// scan looks for the names of the C library and of the function that Node.js
// calls. One that has no version works with every newer Node.js.
func scan(f fs.File, server Server) ([]string, error) {
	const overlap = 64
	buf := make([]byte, 1<<20)
	kept, usual, alpine := 0, false, false
	var versions []string
	for {
		n, err := io.ReadFull(f, buf[kept:])
		window := buf[:kept+n]
		usual = usual || bytes.Contains(window, glibc)
		alpine = alpine || bytes.Contains(window, musl)
		for _, m := range registered.FindAllSubmatch(window, 16) {
			versions = append(versions, string(m[1]))
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		kept = copy(buf, window[len(window)-overlap:])
	}
	if alpine && !usual {
		return []string{"alpine"}, nil
	}
	if len(versions) > 0 && !slices.Contains(versions, server.ABI) {
		return []string{"node-" + versions[0]}, nil
	}
	return nil, nil
}
