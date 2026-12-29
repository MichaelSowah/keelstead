// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"
)

const hollowSize = 1 << 40

// hollow makes a file of a terabyte that has data only at these places. Between
// them is more than what any disk joins.
func hollow(t *testing.T, path string, size int64, data map[int64]string) {
	t.Helper()
	f, err := os.Create(path)
	check(t, err)
	defer f.Close()
	check(t, f.Truncate(size))
	for at, text := range data {
		_, err = f.WriteAt([]byte(text), at)
		check(t, err)
	}
	check(t, f.Sync())
	var st unix.Stat_t
	check(t, unix.Fstat(int(f.Fd()), &st))
	if st.Blocks*512 > 64<<20 {
		t.Skip("this disk has no holes")
	}
}

var hollowData = map[int64]string{0: "begin", 300 << 20: strings.Repeat("middle", 1<<18), hollowSize - 3: "end"}

func sameHollow(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	check(t, err)
	defer f.Close()
	var st unix.Stat_t
	check(t, unix.Fstat(int(f.Fd()), &st))
	if st.Size != hollowSize || st.Blocks*512 > 64<<20 {
		t.Fatal("size", st.Size, "blocks", st.Blocks)
	}
	for at, text := range hollowData {
		got := make([]byte, len(text))
		if _, err = f.ReadAt(got, at); err != nil || string(got) != text {
			t.Fatal(at, err)
		}
	}
	zeros := make([]byte, 1<<20)
	if _, err = f.ReadAt(zeros, 100<<20); err != nil || bytes.ContainsFunc(zeros, func(r rune) bool { return r != 0 }) {
		t.Fatal("no zeros", err)
	}
}

// A file with a terabyte of holes takes what its data takes, in the archive, in
// scratch and after a restore, both in a kept folder and in uploads.
func TestFileWithHoles(t *testing.T) {
	kept := project(t, map[string]string{"plain": "text"})
	uploads := project(t, map[string]string{"plain": "text"})
	for _, dir := range []string{kept, uploads} {
		hollow(t, filepath.Join(dir, "big"), hollowSize, hollowData)
	}
	hollow(t, filepath.Join(kept, "empty"), hollowSize, nil)
	small := filepath.Join(uploads, "small")
	hollow(t, small, 64<<20, nil)
	var sizes Sizes
	check(t, sizes.Kept(t.Context(), keptSite, KeptFolder{Path: "storage"}, kept))
	if sizes.Bytes() > 64<<20 {
		t.Fatal(sizes.Bytes())
	}
	key, err := age.GenerateHybridIdentity()
	check(t, err)
	var archive bytes.Buffer
	m := Manifest{ID: "33333333-3333-4333-8333-333333333333", Scope: "host"}
	folder := KeptFolder{Path: "storage"}
	check(t, Encrypt(t.Context(), &archive, key.Recipient(), &m, func(w *Writer) error {
		return errors.Join(w.Kept(keptSite, &folder, kept, t.TempDir()), w.Uploads("sites/"+keptSite+"/uploads", new(KeptFolder), uploads, t.TempDir()))
	}))
	if archive.Len() > 200<<20 {
		t.Fatal("the archive has the zeros", archive.Len())
	}
	equal(t, folder.Count, 0)
	plain, err := age.Decrypt(&archive, key)
	check(t, err)
	out := t.TempDir()
	tr := tar.NewReader(plain)
	types := map[string]byte{}
	for _, e := range m.Entries {
		h, err := tr.Next()
		check(t, err)
		types[strings.TrimPrefix(e.Name, "sites/"+keptSite+"/")] = h.Typeflag
		if e.Holes != (h.Typeflag == typeHoles) || e.Size != h.Size {
			t.Fatal(e, h)
		}
		if e.Directory {
			continue
		}
		stored := filepath.Join(t.TempDir(), "x")
		b, err := io.ReadAll(tr)
		check(t, err)
		check(t, os.WriteFile(stored, b, 0600))
		src, err := os.Open(stored)
		check(t, err)
		dst, err := os.Create(filepath.Join(out, strings.ReplaceAll(e.Name, "/", "+")))
		check(t, err)
		check(t, e.Restore(t.Context(), dst, src))
		src.Close()
		check(t, dst.Close())
	}
	equal(t, types, map[string]byte{"kept/storage": '5', "kept/storage/plain": '0', "kept/storage/big": 'H', "kept/storage/empty": 'H',
		"uploads": '5', "uploads/plain": '0', "uploads/big": 'H', "uploads/small": '0'})
	prefix := filepath.Join(out, "sites+"+keptSite+"+")
	sameHollow(t, prefix+"kept+storage+big")
	sameHollow(t, prefix+"uploads+big")
	info, err := os.Stat(prefix + "kept+storage+empty")
	if err != nil || info.Size() != hollowSize {
		t.Fatal(info, err)
	}
}

// The file is cut off or gets data while it is copied.
func TestFileWithHolesDuringCopy(t *testing.T) {
	dir := project(t, nil)
	path := filepath.Join(dir, "big")
	hollow(t, path, hollowSize, hollowData)
	l := newKeptLab(t)
	writes := 0
	check(t, l.save(dir, func() {
		if writes++; writes == 2 {
			check(t, os.Truncate(path, 400<<20))
		}
	}))
	equal(t, l.f.Count, 0)
	equal(t, len(l.w.entries), 2)
	l = newKeptLab(t)
	check(t, l.save(dir, func() {
		writes++
		check(t, os.Truncate(path, int64(500+writes%7)<<20))
		now := time.Now().Add(time.Duration(writes) * time.Hour)
		check(t, os.Chtimes(path, now, now))
	}))
	equal(t, l.f.Named, []Named{{"big", NamedChanged}})
}

func TestBadParts(t *testing.T) {
	parts := func(list ...any) []byte {
		var b bytes.Buffer
		for _, x := range list {
			if text, ok := x.(string); ok {
				b.WriteString(text)
			} else {
				check(t, binary.Write(&b, binary.BigEndian, uint64(x.(int))))
			}
		}
		return b.Bytes()
	}
	for name, b := range map[string][]byte{
		"empty":        nil,
		"no end":       parts(0, 3, "abc"),
		"short":        parts(0, 3, "ab"),
		"back":         parts(4, 3, "abc", 2, 1, "x", 9, 0),
		"end too soon": parts(4, 3, "abc", 6, 0),
		"more":         parts(9, 0, "x"),
		"negative":     parts(-1, 0),
		"long":         parts(1, -1, "x"),
		"half a head":  parts(4),
	} {
		if _, err := checkParts(bytes.NewReader(b)); !errors.Is(err, errHoles) {
			t.Error(name, err)
		}
	}
	_, err := checkParts(bytes.NewReader(parts(4, 3, "abc", 7, 2, "de", 9, 0)))
	check(t, err)
}

// crumbs is a member that writes one byte into each of n blocks.
func crumbs(n int) []byte {
	b := make([]byte, 0, n*(partHead+1)+partHead)
	for i := range n {
		b = binary.BigEndian.AppendUint64(b, uint64(i)*4096)
		b = append(binary.BigEndian.AppendUint64(b, 1), 'x')
	}
	b = binary.BigEndian.AppendUint64(b, uint64(n)*4096)
	return binary.BigEndian.AppendUint64(b, 0)
}

// A small member can have parts that need much more on the disk.
func TestPartsNeedWholeBlocks(t *testing.T) {
	two := binary.BigEndian.AppendUint64(nil, 4090)
	two = append(binary.BigEndian.AppendUint64(two, 10), "0123456789"...) // In two blocks.
	two = binary.BigEndian.AppendUint64(two, 5000)
	two = append(binary.BigEndian.AppendUint64(two, 1), 'x') // In the second as well.
	two = binary.BigEndian.AppendUint64(two, 1<<40)
	two = binary.BigEndian.AppendUint64(two, 0)
	last := binary.BigEndian.AppendUint64(nil, math.MaxInt64-1)
	last = append(binary.BigEndian.AppendUint64(last, 1), 'x')
	last = binary.BigEndian.AppendUint64(last, math.MaxInt64)
	last = binary.BigEndian.AppendUint64(last, 0)
	for what, tc := range map[string]struct {
		data []byte
		want int64
	}{"crumbs": {crumbs(3000), 3000 * 4096}, "two": {two, 2 * 4096}, "last": {last, 4096}} {
		if n, err := checkParts(bytes.NewReader(tc.data)); err != nil || n != tc.want {
			t.Error(what, n, err)
		}
	}
	equal(t, Entry{Size: 5}.Takes(), int64(5))
}

// A restore stops at the reserve, whatever a member said before.
func TestRestoreWatchesTheRoom(t *testing.T) {
	const room = 4 << 20
	for name, tc := range map[string]struct {
		entry Entry
		data  []byte
	}{"parts": {Entry{Holes: true}, crumbs(4000)}, "plain": {Entry{}, bytes.Repeat([]byte("x"), 4*room)}} {
		dir := t.TempDir()
		check(t, os.WriteFile(filepath.Join(dir, "src"), tc.data, 0600))
		restore := func(ctx context.Context) (int64, error) {
			src, err := os.Open(filepath.Join(dir, "src"))
			check(t, err)
			defer src.Close()
			dst, err := os.Create(filepath.Join(dir, "dst"))
			check(t, err)
			defer dst.Close()
			// A busy disk can set more blocks aside than a file has. So the
			// probe counts blocks, and the result what was written.
			on := func() (st unix.Stat_t) {
				check(t, unix.Fstat(int(dst.Fd()), &st))
				return st
			}
			err = tc.entry.Restore(WithCapacityProbe(ctx, func(string) (Capacity, error) {
				return Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + max(0, room-on().Blocks*512))}, nil
			}), dst, src)
			return on().Size, err
		}
		if n, err := restore(t.Context()); !errors.Is(err, ErrSpace) || n > room {
			t.Error(name, n, err)
		}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if n, err := restore(ctx); !errors.Is(err, context.Canceled) || n > 0 {
			t.Error(name, n, err)
		}
	}
}

// Nobody waits any more for a file that changes all the time.
func TestHolesStop(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x")
	hollow(t, name, hollowSize, nil)
	f, err := os.Open(name)
	check(t, err)
	defer f.Close()
	var st unix.Stat_t
	check(t, unix.Fstat(int(f.Fd()), &st))
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err = hasHoles(ctx, f, &st, 0); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, _, err = saveParts(ctx, io.Discard, f, st.Size); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// Only what a site wrote can be saved as parts, and an archive must say so in
// both places.
func TestVerifyHoles(t *testing.T) {
	stream := make([]byte, partHead)
	stream[7] = 9
	for name, tc := range map[string]struct {
		member string
		data   []byte
		claims bool
		want   string
	}{
		"records":  {"sites/" + keptSite + "/records.json", stream, true, "unexpected backup member"},
		"host":     {"host/kept/a/b", stream, true, "unexpected backup member"},
		"damaged":  {"sites/" + keptSite + "/uploads/a", stream[:9], true, "holes"},
		"not said": {"sites/" + keptSite + "/uploads/a", stream, false, "member mismatch"},
	} {
		var b bytes.Buffer
		w := Writer{ctx: t.Context(), tar: tar.NewWriter(&b), names: map[string]bool{}}
		check(t, w.add(Entry{Name: tc.member, Size: int64(len(tc.data)), Mode: 0600, Holes: true}, bytes.NewReader(tc.data)))
		w.entries[0].Holes = tc.claims
		m := Manifest{Format: 1, ID: "33333333-3333-4333-8333-333333333333", Entries: w.entries}
		check(t, w.JSON("manifest.json", m))
		check(t, w.tar.Close())
		if _, err := Verify(&b, m.ID); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Error(name, err)
		}
	}
}
