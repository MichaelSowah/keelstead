// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package program

import (
	"bytes"
	"encoding/binary"
	"io"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
)

// The readers of Go, debug/elf and debug/buildinfo, unpack and copy as much as
// a file tells them to, which can be a thousand times its size. The agent reads
// files of strangers as root, so this reader takes only what is needed, and
// never more than these numbers. Each is far above that of a real program.
const (
	maxSegments  = 256
	maxDynamic   = 4096    // Entries of the list for the loader.
	maxLibraries = 512     // That a program names.
	maxVersions  = 4096    // Versions of symbols that it needs.
	maxName      = 256     // Bytes of one name.
	maxInfo      = 1 << 20 // Bytes that Go writes about its modules.
	maxRecords   = 32      // Places that look like that.
)

// Numbers from the ELF format.
const (
	typeProgram, typeShared                           = 2, 3
	segmentLoad, segmentDynamic, segmentInterpreter   = 1, 2, 3
	tagNeeded, tagStrings, tagRPath, tagRunPath       = 1, 5, 15, 29
	tagFlags1, tagNeeds, tagNeedsCount, flagIsProgram = 0x6ffffffb, 0x6ffffffe, 0x6fffffff, 0x08000000
)

var le = binary.LittleEndian

type loaded struct{ address, offset, size uint64 }

// elfFile is what the loader of Linux reads first.
type elfFile struct {
	r       io.ReaderAt
	program bool // And no library, which can have the same type.
	loaded  []loaded
	dynamic map[uint64][]uint64
}

// bytesAt reads exactly n bytes, or nothing.
func bytesAt(r io.ReaderAt, at uint64, n int) []byte {
	if int64(at) < 0 {
		return nil
	}
	b := make([]byte, n)
	if read, _ := r.ReadAt(b, int64(at)); read < n {
		return nil
	}
	return b
}

func readELF(r io.ReaderAt) (*elfFile, bool) {
	wide := true
	head := bytesAt(r, 0, 64)
	if head == nil {
		head = bytesAt(r, 0, 52)
	}
	if head == nil {
		return nil, false
	}
	var at uint64
	var size, count int
	switch {
	case head[4] == 2 && len(head) == 64:
		at, size, count = le.Uint64(head[32:]), int(le.Uint16(head[54:])), int(le.Uint16(head[56:]))
	case head[4] == 1:
		wide = false
		at, size, count = uint64(le.Uint32(head[28:])), int(le.Uint16(head[42:])), int(le.Uint16(head[44:]))
	default:
		return nil, false
	}
	f, kind := &elfFile{r: r, dynamic: map[uint64][]uint64{}}, le.Uint16(head[16:])
	if count > maxSegments || count > 0 && size != map[bool]int{true: 56, false: 32}[wide] || kind != typeProgram && kind != typeShared {
		return nil, false
	}
	table := bytesAt(r, at, count*size)
	if table == nil {
		return nil, false
	}
	f.program = kind == typeProgram
	for ; len(table) > 0; table = table[size:] {
		var s loaded
		if wide {
			s = loaded{le.Uint64(table[16:]), le.Uint64(table[8:]), le.Uint64(table[32:])}
		} else {
			s = loaded{uint64(le.Uint32(table[8:])), uint64(le.Uint32(table[4:])), uint64(le.Uint32(table[16:]))}
		}
		switch le.Uint32(table) {
		case segmentLoad:
			f.loaded = append(f.loaded, s)
		case segmentInterpreter:
			f.program = true
		case segmentDynamic:
			f.list(s, wide)
		}
	}
	if slices.ContainsFunc(f.dynamic[tagFlags1], func(v uint64) bool { return v&flagIsProgram != 0 }) {
		f.program = true
	}
	return f, true
}

// list reads the entries for the loader. The last one is empty.
func (f *elfFile) list(s loaded, wide bool) {
	size := map[bool]int{true: 16, false: 8}[wide]
	data := make([]byte, min(s.size, uint64(maxDynamic*size)))
	if int64(s.offset) < 0 {
		return
	}
	n, _ := f.r.ReadAt(data, int64(s.offset))
	for data = data[:n]; len(data) >= size; data = data[size:] {
		tag, value := uint64(0), uint64(0)
		if wide {
			tag, value = le.Uint64(data), le.Uint64(data[8:])
		} else {
			tag, value = uint64(le.Uint32(data)), uint64(le.Uint32(data[4:]))
		}
		if tag == 0 {
			return
		}
		switch tag {
		case tagNeeded, tagStrings, tagRPath, tagRunPath, tagFlags1, tagNeeds, tagNeedsCount:
			if len(f.dynamic[tag]) < maxLibraries {
				f.dynamic[tag] = append(f.dynamic[tag], value)
			}
		}
	}
}

// at reads n bytes from an address in the memory of the program.
func (f *elfFile) at(address uint64, n int) []byte {
	for _, s := range f.loaded {
		if address >= s.address && address-s.address < s.size && uint64(n) <= s.size-(address-s.address) {
			return bytesAt(f.r, s.offset+(address-s.address), n)
		}
	}
	return nil
}

func (f *elfFile) first(tag uint64) uint64 {
	if v := f.dynamic[tag]; len(v) > 0 {
		return v[0]
	}
	return 0
}

// name reads one of the names, which end with a zero.
func (f *elfFile) name(at uint64) string {
	address := f.first(tagStrings) + at
	for _, s := range f.loaded {
		if address >= s.address && address-s.address < s.size {
			b := make([]byte, min(maxName, s.size-(address-s.address)))
			if int64(s.offset+(address-s.address)) < 0 {
				return ""
			}
			n, _ := f.r.ReadAt(b, int64(s.offset+(address-s.address)))
			if text, _, ended := bytes.Cut(b[:n], []byte{0}); ended {
				return string(text)
			}
			return ""
		}
	}
	return ""
}

// foreign reports a program that cannot find its libraries in our image.
func (f *elfFile) foreign() bool {
	for _, at := range f.dynamic[tagNeeded] {
		// It can bring some beside itself, and say so.
		if !slices.Contains(libraries, f.name(at)) && f.dynamic[tagRunPath] == nil && f.dynamic[tagRPath] == nil {
			return true
		}
	}
	// Each library has a list of the versions that the program needs of it.
	read := 0
	for need, left := f.first(tagNeeds), f.first(tagNeedsCount); left > 0 && read < maxVersions; left-- {
		b := f.at(need, 16)
		if b == nil {
			return false
		}
		read++
		version := need + uint64(le.Uint32(b[8:]))
		for n := le.Uint16(b[2:]); n > 0 && read < maxVersions; n-- {
			v := f.at(version, 16)
			if v == nil {
				return false
			}
			read++
			if number, ok := strings.CutPrefix(f.name(uint64(le.Uint32(v[8:]))), "GLIBC_"); ok && newer(number, glibc) {
				return true
			}
			next := le.Uint32(v[12:])
			if next == 0 {
				break
			}
			version += uint64(next)
		}
		next := le.Uint32(b[12:])
		if next == 0 {
			break
		}
		need += uint64(next)
	}
	return false
}

// Go writes a record into each of its programs, for every system the same one:
// https://go.dev/src/debug/buildinfo/buildinfo.go.
var (
	record    = []byte("\xff Go buildinf:")
	goRelease = regexp.MustCompile(`^(go[0-9]|devel )[ -~]*$`)
)

const recordSize = 32

// GoInfo is what Go wrote into a program. It is nil for any other file.
func GoInfo(r io.ReaderAt) *debug.BuildInfo {
	var file *elfFile // Only old programs need it.
	block := make([]byte, 1<<20)
	records := 0
	// A record begins at a multiple of 16, so none is in two blocks.
	for at := uint64(0); ; at += uint64(len(block)) {
		n, err := r.ReadAt(block, int64(at))
		for from := 0; from < n; {
			i := bytes.Index(block[from:n], record)
			if i < 0 {
				break
			}
			i += from
			from = i + 1
			if i%16 != 0 {
				continue
			}
			if records++; records > maxRecords {
				return nil
			}
			head := bytesAt(r, at+uint64(i), recordSize)
			if head == nil {
				return nil
			}
			var version, modules string
			if head[15]&2 != 0 {
				version, modules = inline(r, at+uint64(i)+recordSize)
			} else {
				if file == nil {
					if file, _ = readELF(r); file == nil {
						file = &elfFile{r: r}
					}
				}
				version, modules = file.pointed(head)
			}
			if !goRelease.MatchString(version) {
				continue // The words are also in programs that look for them.
			}
			info := &debug.BuildInfo{}
			// The text about the modules is between two marks of 16 bytes.
			if len(modules) >= 33 && modules[len(modules)-17] == '\n' {
				if found, err := debug.ParseBuildInfo(modules[16 : len(modules)-16]); err == nil {
					info = found
				}
			}
			info.GoVersion = version
			return info
		}
		if n < len(block) || err != nil {
			return nil
		}
	}
}

// inline reads two texts, each after its length.
func inline(r io.ReaderAt, at uint64) (version, modules string) {
	text := func(most int) string {
		head := make([]byte, binary.MaxVarintLen64)
		n, _ := r.ReadAt(head, int64(at))
		size, used := binary.Uvarint(head[:n])
		if used <= 0 || size > uint64(most) {
			return ""
		}
		b := bytesAt(r, at+uint64(used), int(size))
		at += uint64(used) + size
		return string(b)
	}
	if version = text(maxName); !goRelease.MatchString(version) {
		return "", ""
	}
	return version, text(maxInfo)
}

// pointed reads the two texts of a program from before Go 1.18. Its record has
// the addresses of both.
func (f *elfFile) pointed(head []byte) (version, modules string) {
	size := int(head[14])
	if size != 4 && size != 8 || head[15] != 0 {
		return "", ""
	}
	number := func(b []byte) uint64 {
		if size == 4 {
			return uint64(le.Uint32(b))
		}
		return le.Uint64(b)
	}
	text := func(at uint64, most uint64) string {
		b := f.at(at, 2*size)
		if b == nil || number(b[size:]) > most {
			return ""
		}
		return string(f.at(number(b), int(number(b[size:]))))
	}
	if version = text(number(head[16:]), maxName); !goRelease.MatchString(version) {
		return "", ""
	}
	return version, text(number(head[16+size:]), maxInfo)
}
