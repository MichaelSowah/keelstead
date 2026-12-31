// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package program

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

type segment struct {
	kind uint32
	data []byte
}

// elf64 is a small program for ARM64. Each segment is loaded at its place in
// the file.
func elf64(kind uint16, segments ...segment) []byte {
	le := binary.LittleEndian
	head := make([]byte, 64+56*len(segments))
	copy(head, "\x7fELF\x02\x01\x01")
	le.PutUint16(head[16:], kind)
	le.PutUint16(head[18:], 0xb7)
	le.PutUint32(head[20:], 1)
	le.PutUint64(head[32:], 64)
	le.PutUint16(head[54:], 56)
	le.PutUint16(head[56:], uint16(len(segments)))
	out := head
	for i, s := range segments {
		h := out[64+56*i:]
		le.PutUint32(h, s.kind)
		le.PutUint32(h[4:], 6) // It can be read and written.
		for _, at := range []int{8, 16} {
			le.PutUint64(h[at:], uint64(len(out)))
		}
		le.PutUint64(h[32:], uint64(len(s.data)))
		le.PutUint64(h[40:], uint64(len(s.data)))
		out = append(out, s.data...)
	}
	return out
}

func numbers(values ...uint64) (out []byte) {
	for _, v := range values {
		out = binary.LittleEndian.AppendUint64(out, v)
	}
	return out
}

// linked is a program with these libraries, and what it needs of the first one.
func linked(own string, version string, names ...string) []byte {
	text := []byte("\x00")
	add := func(s string) uint64 {
		at := len(text)
		text = append(text, s+"\x00"...)
		return uint64(at)
	}
	var dynamic []uint64
	for _, n := range names {
		dynamic = append(dynamic, 1, add(n))
	}
	if own != "" {
		dynamic = append(dynamic, 29, add(own))
	}
	le := binary.LittleEndian
	needs := make([]byte, 32)
	le.PutUint16(needs, 1)
	le.PutUint16(needs[2:], 1)
	le.PutUint32(needs[8:], 16)
	le.PutUint32(needs[24:], uint32(add(version)))
	// The segments begin after the header of three: the names, what is needed,
	// and the list that names both.
	begin := uint64(64 + 56*4)
	dynamic = append(dynamic, 5, begin, 0x6ffffffe, begin+uint64(len(text)), 0x6fffffff, 1, 0, 0)
	return elf64(3, segment{1, append(bytes.Clone(text), needs...)}, segment{2, numbers(dynamic...)}, segment{3, []byte("/lib/ld.so\x00")}, segment{0, nil})
}

func TestLibraries(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"of the system": {linked("", "GLIBC_2.34", "libc.so.6"), false},
		"newer":         {linked("", "GLIBC_2.42", "libc.so.6"), true},
		"unknown":       {linked("", "GLIBC_2.17", "libc.so.6", "libpq.so.5"), true},
		"brings it":     {linked("$ORIGIN/lib", "GLIBC_2.17", "libc.so.6", "libpq.so.5"), false},
		"none":          {elf64(2), false},
	} {
		if p, ok := Read(bytes.NewReader(c.data)); !ok || p.Libraries != c.want || p.Arch != "arm64" || p.Go != "" {
			t.Errorf("%s: %+v %v", name, p, ok)
		}
	}
	if p, ok := Read(bytes.NewReader(elf64(3, segment{1, []byte("x")}))); ok {
		t.Errorf("a library is a program: %+v", p)
	}
	// A static program that can be loaded anywhere says so with a flag.
	if _, ok := Read(bytes.NewReader(elf64(3, segment{2, numbers(0x6ffffffb, 0x08000000, 0, 0)}))); !ok {
		t.Error("a static program is a library")
	}
}

// Before Go 1.18 the record has the addresses of the two texts.
func TestOldRecord(t *testing.T) {
	begin := uint64(64 + 56)
	data := append([]byte("\xff Go buildinf:\x08\x00"), numbers(begin+40, begin+56)...)
	data = append(data, make([]byte, 8)...)
	data = append(data, numbers(begin+72, 8, begin+80, 0)...)
	data = append(data, "go1.17.3"...)
	// A record begins at a multiple of 16.
	file := elf64(2, segment{1, append(make([]byte, 8), data...)})
	file = bytes.Replace(file, numbers(begin+40, begin+56), numbers(begin+48, begin+64), 1)
	file = bytes.Replace(file, numbers(begin+72, 8, begin+80, 0), numbers(begin+80, 8, begin+88, 0), 1)
	if p, ok := Read(bytes.NewReader(file)); !ok || p.Go != "1.17.3" {
		t.Errorf("%+v %v", p, ok)
	}
}

// reads counts what is read.
type reads struct {
	io.ReaderAt
	n int
}

func (r *reads) ReadAt(p []byte, at int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, at)
	r.n += n
	return n, err
}

// Many parts can name the same place of a file.
func TestSamePart(t *testing.T) {
	parts := make([]segment, 200)
	for i := range parts {
		parts[i].kind = 1
	}
	parts[199].data = make([]byte, 4<<20)
	file := elf64(2, parts...)
	for i := range parts {
		h := file[64+56*i:]
		binary.LittleEndian.PutUint64(h[8:], 0)
		binary.LittleEndian.PutUint64(h[32:], uint64(len(file)))
	}
	r := &reads{ReaderAt: bytes.NewReader(file)}
	if _, ok := Read(r); !ok || r.n > 3*len(file) {
		t.Errorf("%v: read %d bytes of a file with %d", ok, r.n, len(file))
	}
}

// What a stranger sends must not cost more memory or time than an ordinary
// program. Go's own readers take a name again for everything that uses it, and
// unpack parts of a file to the size that these declare.
func TestHostile(t *testing.T) {
	long := append(bytes.Repeat([]byte("a"), 8<<20), 0)
	begin := uint64(64 + 56*3)
	same := make([]uint64, 0, 2<<20)
	for range 1 << 19 {
		same = append(same, 1, 0)
	}
	same = append(same, 5, begin, 0x6ffffffe, begin, 0x6fffffff, 1<<40, 0, 0)
	info := append([]byte("\xff Go buildinf:\x08\x02"), make([]byte, 16)...)
	info = append(append(info, 7), "go1.26\x00"...)
	record := append(bytes.Clone(info[:32]), "\x08go1.26.1\xff\xff\x3f"...) // With a megabyte of text.
	record = append(record, make([]byte, 48-len(record))...)
	endless := linked("", "GLIBC_2.17", "libc.so.6")
	// The section with the names of the sections, 256 MiB when it is unpacked.
	var packed bytes.Buffer
	w := zlib.NewWriter(&packed)
	for range 256 {
		_, _ = w.Write(make([]byte, 1<<20))
	}
	_ = w.Close()
	names := append(numbers(1, 256<<20, 1), packed.Bytes()...)
	sections := append(elf64(2), names...)
	binary.LittleEndian.PutUint64(sections[40:], uint64(len(sections)))
	copy(sections[58:], []byte{64, 0, 2, 0, 1, 0})
	sections = append(append(sections, make([]byte, 64)...), numbers(3<<32, 0x800, 0, 64, uint64(len(names)), 0, 1, 0)...)
	for name, data := range map[string][]byte{
		"a packed section":       sections,
		"one long name for many": elf64(3, segment{1, long}, segment{2, numbers(same...)}, segment{3, []byte("/lib/ld.so")}),
		"many segments": func() []byte {
			b := elf64(2)
			binary.LittleEndian.PutUint16(b[56:], 0xffff)
			return append(b, make([]byte, 4<<20)...)
		}(),
		"segments far away": func() []byte {
			b := elf64(2)
			copy(b[32:], bytes.Repeat([]byte{0xff}, 8))
			binary.LittleEndian.PutUint16(b[56:], 5)
			return b
		}(),
		"needs that lead to itself": bytes.Replace(endless, numbers(0x6fffffff, 1), numbers(0x6fffffff, 1<<60), 1),
		"many records of Go":        elf64(2, segment{1, bytes.Repeat(record, 200000)}),
		"many broken records":       elf64(2, segment{1, bytes.Repeat(info[:32], 500000)}),
		"Windows":                   append([]byte("MZ"+strings.Repeat("\x00", 14)), bytes.Repeat(record, 200000)...),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		begun := time.Now()
		Read(bytes.NewReader(data))
		took := time.Since(begun)
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 80<<20 || took > 5*time.Second {
			t.Errorf("%s: %d MiB, %v", name, used>>20, took)
		}
	}
}
