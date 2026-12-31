// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package program reads finished programs without running them: for which
// computer they were made, and with which version of Go.
package program

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Systems, as the pages know them.
const (
	Linux   = "linux"
	MacOS   = "macos"
	Windows = "windows"
)

// Oldest is the oldest version of Go that still gets security fixes on the day
// of this release: https://go.dev/doc/devel/release.
const Oldest = "1.26"

// glibc is the C library of our image (packaging/go), and libraries are those
// parts of the system there that keep their names. One that a program asks for
// and that is in neither list is not in the image.
const glibc = "2.41"

var libraries = strings.Fields(`libc.so.6 libm.so.6 libdl.so.2 librt.so.1 libpthread.so.0 libresolv.so.2 libutil.so.1 libmvec.so.1 libanl.so.1
	libgcc_s.so.1 libstdc++.so.6 libz.so.1 libssl.so.3 libcrypto.so.3 libsqlite3.so.0 libzstd.so.1 liblzma.so.5 libbz2.so.1.0 liblz4.so.1
	libuuid.so.1 libcrypt.so.1 ld-linux-x86-64.so.2 ld-linux-aarch64.so.1`)

// Program is a file that a system can start.
type Program struct {
	System string // Linux, MacOS or Windows.
	Arch   string // As Go names it, or empty for one that is not in the list.
	Go     string // Such as 1.27.5. Empty if it was not made with Go.
	Main   string // Its main package, below the module: ./cmd/api.
	// Libraries says that it needs a C library or another library that our image
	// does not have.
	Libraries bool
}

// Fits reports a program that runs on a server with this processor.
func (p Program) Fits(arch string) bool { return p.System == Linux && p.Arch == arch && !p.Libraries }

var macho = map[uint32]bool{0xcffaedfe: true, 0xcefaedfe: true, 0xcafebabe: true, 0xcafebabf: true, 0xfeedfacf: true, 0xfeedface: true}

var machines = map[uint16]string{0x3e: "amd64", 0xb7: "arm64", 0x28: "arm", 0x03: "386", 0x15: "ppc64le", 0x16: "s390x", 0xf3: "riscv64", 0x102: "loong64"}

// HeadSize is how much of a file Kind needs.
const HeadSize = 20

// Kind reads the first bytes of a file: the system that it is compiled for, and
// the processor if the system is Linux. Both are empty for any other file.
func Kind(head []byte) (system, arch string) {
	switch {
	case bytes.HasPrefix(head, []byte("\x7fELF")) && len(head) >= HeadSize && head[5] == 1:
		if arch = machines[binary.LittleEndian.Uint16(head[18:])]; arch == "" {
			arch = "unknown"
		}
		return Linux, arch
	case bytes.HasPrefix(head, []byte("MZ")):
		return Windows, ""
	case len(head) >= 4 && macho[binary.BigEndian.Uint32(head)]:
		return MacOS, ""
	}
	return "", ""
}

var goVersion = regexp.MustCompile(`^go([0-9]+\.[0-9]+(?:\.[0-9]+)?)(?:rc[0-9]+)?(?:[ -].*)?$`)

// Read describes a program. Known is false for every other file, also for a
// library.
func Read(f io.ReaderAt) (p Program, known bool) {
	head := make([]byte, HeadSize)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return p, false
	}
	if p.System, p.Arch = Kind(head[:n]); p.System == "" {
		return p, false
	}
	if p.System == Linux {
		e, ok := readELF(f)
		if !ok || !e.program {
			return Program{}, false
		}
		p.Libraries = e.foreign()
	}
	b := GoInfo(f)
	if b == nil {
		return p, true
	}
	if m := goVersion.FindStringSubmatch(b.GoVersion); m != nil {
		p.Go = m[1]
	}
	for _, v := range b.Settings {
		if v.Key == "GOARCH" && p.Arch == "" {
			p.Arch = v.Value
		}
	}
	p.Main = below(b.Path, b.Main.Path)
	return p, true
}

// newer compares versions such as 2.41 by their numbers.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		p, e := strconv.Atoi(x[i])
		q, _ := strconv.Atoi(y[i])
		if e != nil {
			return false // Such as GLIBC_PRIVATE.
		}
		if p != q {
			return p > q
		}
	}
	return len(x) > len(y)
}

// Old returns the version without its last number, such as 1.25, if it gets no
// more security fixes.
func Old(version string) string {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return ""
	}
	if series := parts[0] + "." + parts[1]; newer(Oldest, series) {
		return series
	}
	return ""
}

var plainPackage = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

// below turns example.com/shop/cmd/api of the module example.com/shop into
// ./cmd/api, and the module itself into a dot.
func below(pkg, module string) string {
	if pkg == module && module != "" {
		return "."
	}
	name, ok := strings.CutPrefix(pkg, module+"/")
	if !ok || module == "" || !plainPackage.MatchString(name) || path.Clean(name) != name {
		return ""
	}
	return "./" + name
}
