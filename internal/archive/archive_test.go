// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/tree"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// item is one entry of a test archive. A name that ends with a slash is a
// folder, and a target makes it a link.
type item struct {
	name, text, target string
	mode               fs.FileMode
}

func zipOf(t *testing.T, items ...item) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, i := range items {
		h := &zip.FileHeader{Name: i.name, Method: zip.Deflate}
		mode, text := i.mode, i.text
		if mode == 0 {
			mode = 0644
		}
		if strings.HasSuffix(i.name, "/") {
			mode, h.Method = fs.ModeDir|0755, zip.Store
		}
		if i.target != "" {
			mode, text = fs.ModeSymlink|0777, i.target
		}
		h.SetMode(mode)
		f, err := w.CreateHeader(h)
		check(t, err)
		_, err = io.WriteString(f, text)
		check(t, err)
	}
	check(t, w.Close())
	return b.Bytes()
}

const commit = "1f0c9a7e5b3d2468ace013579bdf02468ace1357"

func tarHead(i item) *tar.Header {
	h := &tar.Header{Name: i.name, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(i.text))}
	switch {
	case i.mode != 0:
		h.Mode = int64(i.mode.Perm())
	case strings.HasSuffix(i.name, "/"):
		h.Typeflag, h.Mode = tar.TypeDir, 0755
	case i.target != "":
		h.Typeflag, h.Linkname = tar.TypeSymlink, i.target
	}
	return h
}

func tarOf(t *testing.T, id string, items ...item) []byte {
	t.Helper()
	heads := make([]*tar.Header, len(items))
	for n, i := range items {
		heads[n] = tarHead(i)
	}
	return tarWith(t, id, heads, func(n int) string { return items[n].text })
}

func tarWith(t *testing.T, id string, heads []*tar.Header, text func(int) string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	if id != "" {
		check(t, w.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": id}}))
	}
	for n, h := range heads {
		check(t, w.WriteHeader(h))
		if h.Typeflag == tar.TypeReg {
			_, err := io.WriteString(w, text(n))
			check(t, err)
		}
	}
	check(t, w.Close())
	check(t, z.Close())
	return b.Bytes()
}

// lab unpacks into a store of its own, which lies beside a file that no archive
// may touch.
type lab struct {
	t          *testing.T
	root, temp string
	began      bool
	helper     func(io.Reader, io.Writer) error
}

func newLab(t *testing.T) *lab {
	x := &lab{t: t, root: t.TempDir(), temp: t.TempDir()}
	x.helper = func(in io.Reader, out io.Writer) error { return Helper(in, out, x.temp) }
	return x
}

func (x *lab) unpack(ctx context.Context, data []byte, o Options) (Result, string, error) {
	x.t.Helper()
	agent, helper := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- x.helper(helper, helper)
		helper.Close()
	}()
	o.Size = int64(len(data))
	if o.Format == 0 {
		o.Format = ZIP
	}
	var d *tree.Draft
	x.began = false
	begin := o.Begin
	o.Begin = func(p Plan) (Sink, error) {
		x.began = true
		if begin != nil {
			if _, err := begin(p); err != nil {
				return nil, err
			}
		}
		var err error
		d, err = tree.Begin(filepath.Join(x.root, "files"))
		return d, err
	}
	res, err := Unpack(ctx, agent, bytes.NewReader(data), o)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		x.t.Fatal("the helper still runs")
	}
	digest := ""
	if err == nil {
		digest, err = d.Publish(ctx)
	}
	if err != nil && d != nil {
		check(x.t, d.Discard())
	}
	return res, digest, err
}

// left names every file below a folder.
func left(t *testing.T, root string) (names []string) {
	t.Helper()
	check(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, path)
		}
		return err
	}))
	return names
}

func names(l tree.List) (out []string) {
	for _, e := range l.Entries {
		name := e.Path
		switch {
		case e.Kind == tree.Folder:
			name += "/"
		case e.Kind == tree.Link:
			name += "@" + e.Target
		case e.Executable:
			name += "*"
		}
		out = append(out, name)
	}
	return out
}

// One odd name in a package, or in what stays behind anyway, must not refuse the
// whole project.
func TestOddNames(t *testing.T) {
	x := newLab(t)
	for format, data := range map[byte][]byte{
		ZIP: zipOf(t, oddNames...), TarGz: tarOf(t, commit, oddNames...),
	} {
		o := Options{Format: format}
		if format == TarGz {
			o.Commit = commit
		}
		res, digest, err := x.unpack(t.Context(), data, o)
		check(t, err)
		l, err := tree.Verify(t.Context(), filepath.Join(x.root, "files"), digest)
		check(t, err)
		want := []string{"index.php", "soft\u00adhyphen.txt", "vendor/", "vendor/acme/", "vendor/acme/a\u202eb.txt", "vendor/acme/tag\U000e0041"}
		slices.Sort(res.LeftOut)
		if got := names(l); !slices.Equal(got, want) || !slices.Equal(res.LeftOut, []string{".git", "node_modules"}) {
			t.Fatalf("%q %q", got, res.LeftOut)
		}
	}
	for _, name := range []string{"soft\u00adhyphen", "a\u202eb", "tag\U000e0041", "line\u2028"} {
		if got := Shown(name); !strings.Contains(got, "?") || strings.ContainsAny(got, "\u00ad\u202e\U000e0041\u2028") {
			t.Errorf("%q", got)
		}
	}
}

var oddNames = []item{
	{name: "shop/index.php", text: "<?php"}, {name: "shop/soft\u00adhyphen.txt", text: "x"},
	{name: "shop/.git/refs/heads/a\u202eb", text: "x"}, {name: "shop/node_modules/a/\u200ftests/b", text: "x"},
	{name: "shop/vendor/acme/a\u202eb.txt", text: "x"}, {name: "shop/vendor/acme/tag\U000e0041", text: "x"},
}

func TestUnpack(t *testing.T) {
	x := newLab(t)
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n"
	items := []item{
		{name: "shop-main/"}, {name: "shop-main/public/index.php", text: "<?php"},
		{name: "shop-main/composer.json", text: "{}"},
		{name: "shop-main/vendor/bin/tool", text: "#!/bin/sh", mode: 0755},
		{name: "shop-main/vendor/big", text: strings.Repeat("0123456789", 20000)},
		{name: "shop-main/public/storage", target: "../storage/app/public/"},
		{name: "shop-main/.env", text: "SECRET=1"}, {name: "shop-main/.env.example", text: "A="}, {name: "shop-main/.env.production", text: "SECRET=2"},
		{name: "shop-main/.git/config", text: "x"}, {name: "shop-main/node_modules/a/index.js", text: "x"},
		{name: "shop-main/web/node_modules/a/index.js", text: "x"},
		{name: "shop-main/auth.json", text: "{}"}, {name: "shop-main/lang/en/auth.json", text: "{}"}, {name: "shop-main/.npmrc", text: "x"},
		{name: "shop-main/deploy", text: key}, {name: "shop-main/tls/chain.pem", text: "-----BEGIN CERTIFICATE-----\nx\n-----BEGIN PRIVATE KEY-----\n"},
		{name: "shop-main/src/Key.php", text: "<?php // -----BEGIN PRIVATE KEY-----"}, {name: "shop-main/ca.pem", text: "-----BEGIN CERTIFICATE-----\nx"},
		{name: "shop-main/.DS_Store", text: "x"}, {name: "__MACOSX/shop-main/._a", text: "x"},
	}
	want := []string{".env.example", "bootstrap/", "bootstrap/cache/", "ca.pem", "composer.json", "lang/", "lang/en/", "lang/en/auth.json", "public/", "public/index.php", "public/storage@../storage/app/public",
		"src/", "src/Key.php", "storage/", "tls/", "vendor/", "vendor/big", "vendor/bin/", "vendor/bin/tool*"}
	behind := []string{".env", ".env.production", ".git", ".npmrc", "auth.json", "deploy", "node_modules", "tls/chain.pem", "web/node_modules"}
	digests := map[string]bool{}
	for format, data := range map[byte][]byte{ZIP: zipOf(t, items...), TarGz: tarOf(t, commit, items...)} {
		o := Options{Format: format, Writable: []string{"storage", "bootstrap/cache"}, Read: []string{".env.example", "missing"}}
		if format == TarGz {
			o.Commit = commit
		}
		res, digest, err := x.unpack(t.Context(), data, o)
		check(t, err)
		l, err := tree.Verify(t.Context(), filepath.Join(x.root, "files"), digest)
		check(t, err)
		slices.Sort(res.LeftOut)
		if got := names(l); !slices.Equal(got, want) || !slices.Equal(res.LeftOut, behind) {
			t.Fatalf("%c\n%q\n%q", format, got, res.LeftOut)
		}
		if len(res.Files) != 8 || res.Bytes != l.Bytes || len(res.Texts) != 1 || string(res.Texts[".env.example"]) != "A=" || res.Pointers {
			t.Fatal(len(res.Files), res.Bytes, l.Bytes, res.Texts)
		}
		digests[digest] = true
	}
	if len(digests) != 1 || len(left(t, x.temp)) != 0 {
		t.Fatal("another result, or a file of the helper stayed", digests)
	}

	// The project folder. What is beside it does not arrive.
	res, digest, err := x.unpack(t.Context(), zipOf(t, item{name: "r/README", text: "x"}, item{name: "r/apps/shop/index.php", text: "version https://git-lfs.github.com/spec/v1\n"}), Options{Folder: "apps/shop"})
	check(t, err)
	l, err := tree.Read(filepath.Join(x.root, "files"), digest)
	check(t, err)
	if got := names(l); !slices.Equal(got, []string{"index.php"}) || !res.Pointers {
		t.Fatal(got, res.Pointers)
	}
}

// The packages of a finished Node.js build stay, with the links that npm and
// pnpm make. Secrets are left out there too.
func TestUnpackModules(t *testing.T) {
	x := newLab(t)
	res, digest, err := x.unpack(t.Context(), zipOf(t, item{name: "server.js", text: "x"}, item{name: ".next/BUILD_ID", text: "x"},
		item{name: "node_modules/.bin/next", target: "../next/dist/bin/next"}, item{name: "node_modules/next/dist/bin/next", text: "x", mode: 0755},
		item{name: "node_modules/pg", target: ".pnpm/pg@8/node_modules/pg"}, item{name: "node_modules/.pnpm/pg@8/node_modules/pg/index.js", text: "x"},
		item{name: "node_modules/a/.env", text: "S=1"}, item{name: "node_modules/a/.git/config", text: "x"}), Options{Modules: true})
	check(t, err)
	l, err := tree.Verify(t.Context(), filepath.Join(x.root, "files"), digest)
	check(t, err)
	slices.Sort(res.LeftOut)
	if got := slices.DeleteFunc(names(l), func(n string) bool { return strings.HasSuffix(n, "/") }); !slices.Equal(got, []string{".next/BUILD_ID", "node_modules/.bin/next@../next/dist/bin/next",
		"node_modules/.pnpm/pg@8/node_modules/pg/index.js", "node_modules/next/dist/bin/next*", "node_modules/pg@.pnpm/pg@8/node_modules/pg", "server.js"}) ||
		!slices.Equal(res.LeftOut, []string{"node_modules/a/.env", "node_modules/a/.git"}) {
		t.Fatalf("%q %q", got, res.LeftOut)
	}
}

// raw changes bytes of a ZIP that the library would never write.
func raw(data []byte, change func([]byte)) []byte {
	data = slices.Clone(data)
	change(data)
	return data
}

func patch(old, new string) func([]byte) {
	if len(old) != len(new) {
		panic("sizes differ")
	}
	return func(b []byte) {
		for i := bytes.Index(b, []byte(old)); i >= 0; i = bytes.Index(b, []byte(old)) {
			copy(b[i:], new)
		}
	}
}

// inDirectory sets a field in the central directory entry of the first file.
func inDirectory(offset int, value ...byte) func([]byte) {
	return func(b []byte) { copy(b[bytes.Index(b, []byte("PK\x01\x02"))+offset:], value) }
}

// storedZIP has one file whose declared and real size can differ.
func storedZIP(t *testing.T, text string, declared uint64) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateRaw(&zip.FileHeader{Name: "a", Method: zip.Store, CRC32: crc32.ChecksumIEEE([]byte(text)), CompressedSize64: uint64(len(text)), UncompressedSize64: declared})
	check(t, err)
	_, err = io.WriteString(f, text)
	check(t, err)
	check(t, w.Close())
	return b.Bytes()
}

func special(kind byte, link string) *tar.Header {
	return &tar.Header{Name: "a", Typeflag: kind, Linkname: link, Mode: 0644}
}

func many(n int, name func(int) string) []item {
	out := make([]item, n)
	for i := range out {
		out[i].name = name(i)
	}
	return out
}

// manyFolders are empty files that each need 31 folders of their own. No other
// archive makes the agent build more from so little.
func manyFolders() []item {
	return many(190000, func(i int) string { return fmt.Sprintf("A%05d", i) + strings.Repeat("/b", tree.MaxDepth-1) })
}

type hostile struct {
	name   string
	format byte
	data   []byte
	want   Refusal
}

func hostileArchives(t *testing.T) []hostile {
	one := item{name: "a", text: "x"}
	good := zipOf(t, one)
	bad := func(reason, entry string) Refusal { return Refusal{Code: Refused, Reason: reason, Entry: entry} }
	z := func(name string, want Refusal, items ...item) hostile {
		return hostile{name, ZIP, zipOf(t, items...), want}
	}
	g := func(name string, want Refusal, heads ...*tar.Header) hostile {
		return hostile{name, TarGz, tarWith(t, "", heads, func(int) string { return "" }), want}
	}
	x := func(format byte, name string, want Refusal, data []byte) hostile {
		return hostile{name, format, data, want}
	}
	deep := strings.Repeat("d/", tree.MaxDepth) + "a"
	packed := tarOf(t, "", one)
	tooMany := Refusal{Code: TooLarge, Reason: Files, Limit: tree.MaxFiles, Found: tree.MaxFiles + 1}
	folders := manyFolders()
	return []hostile{
		z("above", bad(UnsafeName, "../a"), item{name: "../a", text: "x"}),
		z("above from a folder", bad(UnsafeName, "b/../../a"), item{name: "b/../../a", text: "x"}),
		z("dots inside", bad(UnsafeName, "b/../a"), item{name: "b/../a", text: "x"}),
		z("absolute", bad(UnsafeName, "/etc/cron.d/a"), item{name: "/etc/cron.d/a", text: "x"}),
		z("Windows path", bad(UnsafeName, `..\..\a`), item{name: `..\..\a`, text: "x"}),
		z("drive", bad(UnsafeName, `C:\a`), item{name: `C:\a`, text: "x"}),
		z("control character", bad(UnsafeName, "a?[31mb"), item{name: "a\x1b[31mb", text: "x"}),
		z("zero byte", bad(UnsafeName, "a.php?.txt"), item{name: "a.php\x00.txt", text: "x"}),
		z("other direction", bad(UnsafeName, "a?php.txt"), item{name: "a\u202ephp.txt", text: "x"}),
		z("other direction in a folder", bad(UnsafeName, "src/vendor?/a"), one, item{name: "src/vendor\u200f/a", text: "x"}),
		z("other direction beside vendor", bad(UnsafeName, "api/vendor/a?"), item{name: "api/vendor/a\u202e", text: "x"}, one),
		z("not UTF-8", bad(UnsafeName, "a?"), item{name: "a\xff", text: "x"}),
		z("empty part", bad(UnsafeName, "a//b"), item{name: "a//b", text: "x"}),
		z("long name", bad(UnsafeName, Shown(strings.Repeat("a", 256))), item{name: strings.Repeat("a", 256), text: "x"}),
		z("above in what is left out", bad(UnsafeName, "node_modules/../../a"), one, item{name: "node_modules/../../a", text: "x"}),
		z("too deep", Refusal{Code: TooLarge, Reason: Levels, Limit: tree.MaxDepth, Found: tree.MaxDepth + 1}, one, item{name: deep, text: "x"}),
		z("twice", bad(Twice, "b"), one, item{name: "b", text: "1"}, item{name: "b", text: "2"}),
		z("a folder twice", bad(Twice, "b"), one, item{name: "b/"}, item{name: "b/"}),
		z("only capitals", bad(Capitals, "READme"), one, item{name: "README"}, item{name: "READme"}),
		z("capitals of a folder", bad(Capitals, "SRC/b"), item{name: "src/a"}, item{name: "SRC/b"}),
		z("file and folder", bad(FileAndFolder, "b"), one, item{name: "b"}, item{name: "b/c"}),
		z("folder and file", bad(FileAndFolder, "b"), one, item{name: "b/c"}, item{name: "b"}),
		z("through a link", bad(FileAndFolder, "b"), one, item{name: "b", target: "/etc"}, item{name: "b/cron.d/x", text: "x"}),
		z("through a good link", bad(FileAndFolder, "b"), item{name: "c/a"}, item{name: "b", target: "c"}, item{name: "b/x", text: "x"}),
		z("link out", bad(LinkOutside, "c/b"), one, item{name: "c/b", target: "../../etc"}),
		z("absolute link", bad(LinkOutside, "b"), one, item{name: "b", target: "/etc/passwd"}),
		z("link out through a link", bad(LinkOutside, "e"), one, item{name: "c/d", target: "."}, item{name: "e", target: "c/d/../../../x"}),
		z("links in a circle", bad(LinkOutside, "b"), one, item{name: "b", target: "c"}, item{name: "c", target: "b"}),
		z("a file for a writable folder", bad(FolderBlocked, "storage"), one, item{name: "storage", text: "x"}),
		z("a link for a writable folder", bad(FolderBlocked, "storage"), item{name: "b/a"}, item{name: "storage", target: "b"}),
		z("no files", bad(NoFiles, "")),
		z("only what is left out", bad(NoFiles, ""), item{name: ".env", text: "x"}, item{name: ".git/config"}),
		x(ZIP, "device", bad(Special, "a"), zipOf(t, item{name: "a", mode: fs.ModeDevice | 0644})),
		x(ZIP, "encrypted", bad(Encrypted, "a"), raw(good, inDirectory(8, 1))),
		x(ZIP, "unknown compression", bad(Compression, "a"), raw(good, inDirectory(10, 14))),
		x(ZIP, "more than declared", bad(WrongSize, "a"), storedZIP(t, strings.Repeat("x", 1000), 10)),
		x(ZIP, "less than declared", bad(WrongSize, "a"), storedZIP(t, "x", 1000)),
		x(ZIP, "500 MiB declared", Refusal{Code: TooLarge, Reason: UnpackedBytes, Limit: tree.MaxBytes, Found: tree.MaxBytes + 1}, storedZIP(t, "x", tree.MaxBytes+1)),
		x(ZIP, "impossible size", bad(WrongSize, "a"), storedZIP(t, "x", 1<<63)),
		x(ZIP, "damaged content", bad(Unreadable, "a"), raw(storedZIP(t, "good", 4), patch("good", "evil"))),
		x(ZIP, "no ZIP", bad(Unreadable, ""), []byte("<html>not found</html>")),
		x(ZIP, "cut off", bad(Unreadable, ""), good[:len(good)-30]),
		x(ZIP, "50,001 files", tooMany, zipOf(t, many(tree.MaxFiles+1, func(i int) string { return fmt.Sprintf("a%d", i) })...)),
		// The writable folder counts too, and so does every folder above a file.
		x(ZIP, "50,000 files and a folder", tooMany, zipOf(t, many(tree.MaxFiles, func(i int) string { return fmt.Sprintf("a%d", i) })...)),
		x(ZIP, "a lot of folders", tooMany, zipOf(t, folders...)),
		x(TarGz, "a lot of folders in a tar", tooMany, tarOf(t, "", folders...)),
		x(ZIP, "50,000 folders above few files", tooMany, zipOf(t, folders[:tree.MaxFiles/tree.MaxDepth+1]...)),
		z("capitals of a writable folder", bad(Capitals, "storage"), one, item{name: "Storage/a"}),
		z("capitals deep in a folder", bad(Capitals, "b/C/d/e"), one, item{name: "b/c/d/e"}, item{name: "b/C/d/e"}),
		g("hard link", bad(Special, "a"), special(tar.TypeLink, "/etc/shadow")),
		g("character device", bad(Special, "a"), special(tar.TypeChar, "")),
		g("block device", bad(Special, "a"), special(tar.TypeBlock, "")),
		g("pipe", bad(Special, "a"), special(tar.TypeFifo, "")),
		x(TarGz, "tar above", bad(UnsafeName, "../a"), tarOf(t, "", item{name: "../a"})),
		x(TarGz, "tar absolute", bad(UnsafeName, "/a"), tarOf(t, "", item{name: "/a"})),
		x(TarGz, "tar link out", bad(LinkOutside, "b"), tarOf(t, "", one, item{name: "b", target: "../x"})),
		x(TarGz, "cut off tar", bad(Unreadable, ""), packed[:len(packed)-12]),
		x(TarGz, "no gzip", bad(Unreadable, ""), []byte("PK\x03\x04")),
	}
}

// 40 hostile archives and some more. Each has its reason, nothing of it stays
// and nothing is written outside.
func TestHostileArchives(t *testing.T) {
	all := hostileArchives(t)
	if len(all) < 40 {
		t.Fatal(len(all))
	}
	for _, h := range all {
		t.Run(h.name, func(t *testing.T) {
			x := newLab(t)
			// A build of Node.js keeps more, and has the same limits and rules.
			for _, modules := range []bool{true, false} {
				_, _, err := x.unpack(t.Context(), h.data, Options{Format: h.format, Writable: []string{"storage"}, Modules: modules})
				if r := Reason(err); r == nil || *r != h.want {
					t.Fatalf("%v, want %+v", err, h.want)
				}
			}
			if files := append(left(t, x.root), left(t, x.temp)...); len(files) != 0 {
				t.Fatal("left", files)
			}
			if x.began && h.want.Reason != WrongSize && h.want.Reason != Unreadable {
				t.Fatal("wrote before all names were checked")
			}
		})
	}
}

// recorded answers like a helper that has already said everything.
type recorded struct{ io.Reader }

func (recorded) Write(p []byte) (int, error) { return len(p), nil }
func (recorded) Close() error                { return nil }

// allocated is everything that a function ever took from the heap. That is more
// than it needs at once, and the same in every run.
func allocated(f func()) int64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc - before.TotalAlloc)
}

// A small archive must not fill the memory of the server.
func TestArchiveMemory(t *testing.T) {
	secrets := many(190000, func(i int) string { return fmt.Sprintf("A%05d", i) + strings.Repeat("/b", 30) + "/.env" })
	short := many(490000, func(i int) string { return strconv.FormatInt(int64(i), 36) })
	for name, x := range map[string]struct {
		format byte
		data   []byte
		reason string
	}{
		"folders":            {ZIP, zipOf(t, manyFolders()...), Files},
		"folders in a tar":   {TarGz, tarOf(t, "", manyFolders()...), Files},
		"what is left out":   {ZIP, zipOf(t, secrets...), NoFiles},
		"a long list":        {ZIP, zipOf(t, short...), Files},
		"a long list, a tar": {TarGz, tarOf(t, "", short...), Files},
	} {
		t.Run(name, func(t *testing.T) {
			var said bytes.Buffer
			said.Grow(64 << 20)
			sent := append(binary.BigEndian.AppendUint64([]byte{x.format}, uint64(len(x.data))), x.data...)
			dir := t.TempDir()
			helper := allocated(func() { _ = Helper(bytes.NewReader(sent), &said, dir) })
			var err error
			agent := allocated(func() {
				_, err = Unpack(t.Context(), recorded{&said}, bytes.NewReader(x.data), Options{Format: x.format, Size: int64(len(x.data)), Writable: []string{"storage"}})
			})
			t.Logf("the helper took %d MiB, the agent %d MiB", helper>>20, agent>>20)
			if r := Reason(err); r == nil || r.Reason != x.reason {
				t.Error(err)
			}
			if helper > 256<<20 || agent > 256<<20 {
				t.Error("too much")
			}
		})
	}
}

func TestOtherCommit(t *testing.T) {
	x := newLab(t)
	for _, id := range []string{"", strings.Repeat("0", 40)} {
		_, _, err := x.unpack(t.Context(), tarOf(t, id, item{name: "a", text: "x"}), Options{Format: TarGz, Commit: commit})
		if r := Reason(err); r == nil || r.Reason != OtherCommit || x.began {
			t.Fatal(err)
		}
	}
	_, _, err := x.unpack(t.Context(), zipOf(t, item{name: "a/b", text: "x"}), Options{Folder: "c"})
	if r := Reason(err); r == nil || r.Reason != NoProject || r.Entry != "c" {
		t.Fatal(err)
	}
}

// One small archive that unpacks to more than the helper reads.
func TestArchiveBomb(t *testing.T) {
	if testing.Short() {
		t.Skip("reads 2 GiB")
	}
	_, _, err := newLab(t).unpack(t.Context(), longTar(t), Options{Format: TarGz})
	if r := Reason(err); r == nil || r.Code != TooLarge || r.Reason != UnpackedBytes {
		t.Fatal(err)
	}
}

func longTar(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z, err := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	check(t, err)
	w := tar.NewWriter(z)
	// All of it is in a folder that nobody wants, so only the helper notices.
	check(t, w.WriteHeader(&tar.Header{Name: "index.php", Typeflag: tar.TypeReg, Mode: 0644}))
	check(t, w.WriteHeader(&tar.Header{Name: "node_modules/a", Typeflag: tar.TypeReg, Size: 3 << 30, Mode: 0644}))
	zero := make([]byte, 1<<20)
	for range 3 << 10 {
		_, err = w.Write(zero)
		check(t, err)
	}
	check(t, w.Close())
	check(t, z.Close())
	return b.Bytes()
}

// A ZIP keeps its list in one piece. A long one must not fill the memory of the
// helper, however few files it names.
func TestLongZIPList(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	extra := make([]byte, 60000)
	binary.LittleEndian.PutUint16(extra, 0xcafe)
	binary.LittleEndian.PutUint16(extra[2:], uint16(len(extra)-4))
	for n := range maxNames/len(extra) + 2 {
		_, err := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprint(n), Extra: extra})
		check(t, err)
	}
	check(t, w.Close())
	_, _, err := newLab(t).unpack(t.Context(), b.Bytes(), Options{})
	if r := Reason(err); r == nil || r.Reason != Files {
		t.Fatal(err)
	}
}

// A helper that an archive took over can send anything.
func TestHostileHelper(t *testing.T) {
	file := func(name string, size int64) []byte { return entry{kind: kindFile, name: name, size: size}.encode() }
	say := func(messages ...any) func(io.Reader, io.Writer) error {
		return func(in io.Reader, out io.Writer) error {
			go io.Copy(io.Discard, in)
			for i := 0; i < len(messages); i += 2 {
				text := messages[i+1].([]byte)
				head := binary.BigEndian.AppendUint32(nil, uint32(1+len(text)))
				if _, err := out.Write(append(append(head, byte(messages[i].(rune))), text...)); err != nil {
					return err
				}
			}
			return nil
		}
	}
	var none []byte
	bigLength := func(in io.Reader, out io.Writer) error {
		go io.Copy(io.Discard, in)
		_, err := out.Write([]byte{0xff, 0xff, 0xff, 0xff, 'e'})
		return err
	}
	endless := func(in io.Reader, out io.Writer) error {
		go io.Copy(io.Discard, in)
		text := append([]byte("e"), file(strings.Repeat("a", 60000), 1)...)
		message := append(binary.BigEndian.AppendUint32(nil, uint32(len(text))), text...)
		for sent := 0; sent < 2*maxNames; sent += len(message) {
			if _, err := out.Write(message); err != nil {
				return err
			}
		}
		return nil
	}
	reasons := map[string]string{"more content": WrongSize, "less content": WrongSize, "never ends a file": WrongSize, "a list without end": Files}
	for name, h := range map[string]func(io.Reader, io.Writer) error{
		"says nothing":        say(),
		"a huge message":      bigLength,
		"an unknown message":  say('?', none),
		"a short entry":       say('e', []byte("abc")),
		"a name too long":     say('e', append(file("a", 1)[:entryHead-1], 200), 'l', none),
		"an unsafe name":      say('e', file("../a", 1), 'l', none),
		"an unknown kind":     say('e', entry{kind: 'q', name: "a"}.encode(), 'l', none),
		"an unknown reason":   say('x', []byte("root wrote this\x00a")),
		"more content":        say('e', file("a", 1), 'l', none, 'p', []byte("ab"), 'f', none, 'd', none),
		"less content":        say('e', file("a", 2), 'l', none, 'p', []byte("a"), 'f', none, 'd', none),
		"never ends a file":   say('e', file("a", 100000), 'l', none, 'p', make([]byte, 60000), 'p', make([]byte, 40000), 'p', []byte("x")),
		"stops in a file":     say('e', file("a", 2), 'l', none, 'p', []byte("a")),
		"an entry as content": say('e', file("a", 1), 'l', none, 'e', file("b", 1)),
		"no end":              say('e', file("a", 1), 'l', none, 'p', []byte("a"), 'f', none),
		"a list without end":  endless,
		"an empty piece":      say('e', file("a", 1), 'l', none, 'p', none, 'p', []byte("a"), 'f', none, 'd', none),
		"two commits":         say('c', []byte(commit), 'c', []byte(commit), 'e', file("a", 1), 'l', none, 'p', []byte("a"), 'f', none, 'd', none),
		"an empty commit":     say('c', none, 'e', file("a", 1), 'l', none, 'p', []byte("a"), 'f', none, 'd', none),
		"a long commit":       say('c', []byte(strings.Repeat("a", 65)), 'e', file("a", 1), 'l', none, 'p', []byte("a"), 'f', none, 'd', none),
		"more after the end":  say('e', file("a", 1), 'l', none, 'p', []byte("a"), 'f', none, 'p', []byte("a")),
	} {
		t.Run(name, func(t *testing.T) {
			x := newLab(t)
			x.helper = h
			_, _, err := x.unpack(t.Context(), []byte("data"), Options{})
			if err == nil {
				t.Fatal("accepted")
			}
			if want := reasons[name]; want != "" && (Reason(err) == nil || Reason(err).Reason != want) {
				t.Fatal(err)
			}
			if files := left(t, x.root); len(files) != 0 {
				t.Fatal("left", files)
			}
		})
	}
}

func TestHelperWithoutRoom(t *testing.T) {
	x := newLab(t)
	x.helper = func(in io.Reader, out io.Writer) error {
		_, err := io.CopyN(io.Discard, in, 9+4)
		s := sender{bufio.NewWriter(out)}
		return errors.Join(err, s.send(msgRefused, []byte("disk\x00")), s.out.Flush())
	}
	if _, _, err := x.unpack(t.Context(), []byte("data"), Options{}); !Full(err) {
		t.Fatal(err)
	}
}

func TestWatch(t *testing.T) {
	agent, helper := net.Pipe()
	gone := make(chan bool)
	r := watch(helper, func() { close(gone) })
	sent := make(chan error, 1)
	go func() { _, err := agent.Write([]byte("abc")); sent <- err }()
	got := make([]byte, 3)
	_, err := io.ReadFull(r, got)
	check(t, errors.Join(err, <-sent))
	select {
	case <-gone:
		t.Fatal("too soon")
	case <-time.After(20 * time.Millisecond):
	}
	// Nobody reads now.
	check(t, agent.Close())
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("not noticed")
	}
	if n, err := r.Read(got); n != 0 || !errors.Is(err, io.ErrUnexpectedEOF) || string(got) != "abc" {
		t.Fatal(n, err)
	}
}

func TestUnpackStops(t *testing.T) {
	x := newLab(t)
	ctx, cancel := context.WithCancel(t.Context())
	full := errors.New("no room")
	data := zipOf(t, item{name: "a", text: strings.Repeat("x", 1<<20)})
	if _, _, err := x.unpack(ctx, data, Options{Begin: func(p Plan) (Sink, error) {
		if p.Bytes != 1<<20 || !p.Has("a") {
			t.Error(p)
		}
		return nil, full
	}}); !errors.Is(err, full) {
		t.Fatal(err)
	}
	if _, _, err := x.unpack(ctx, data, Options{Begin: func(Plan) (Sink, error) { cancel(); return nil, nil }}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if files := append(left(t, x.root), left(t, x.temp)...); len(files) != 0 {
		t.Fatal("left", files)
	}
	// Also while the helper says nothing.
	silent, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	x.helper = func(in io.Reader, _ io.Writer) error { _, err := io.Copy(io.Discard, in); return err }
	ended := make(chan error, 1)
	go func() { _, _, err := x.unpack(silent, data, Options{}); ended <- err }()
	select {
	case err := <-ended:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("waits for a silent helper")
	}
	if _, err := Unpack(t.Context(), nopConn{}, nil, Options{Size: MaxSent + 1}); Reason(err) == nil || Reason(err).Reason != SentBytes {
		t.Fatal(err)
	}
	// Nothing of what the agent sends makes the helper read or write more.
	for name, in := range map[string][]byte{"no size": {'z', 1}, "too large": {'z', 0, 0, 0, 1, 0, 0, 0, 0}, "unknown format": {'q', 0, 0, 0, 0, 0, 0, 0, 0}} {
		var out bytes.Buffer
		if err := Helper(bytes.NewReader(in), &out, x.temp); err == nil || out.Len() != 0 {
			t.Error(name, err, out.Len())
		}
	}
}

type nopConn struct{ io.ReadWriter }

func (nopConn) Close() error { return nil }

func TestShown(t *testing.T) {
	if got := Shown(strings.Repeat("ä", 500) + "\u202e\n\xff"); len([]rune(got)) != 200 || strings.ContainsAny(got, "\u202e\n") {
		t.Fatal(got)
	}
	if _, err := os.Stat("testdata"); err == nil {
		t.Fatal("no archive belongs in the repository")
	}
}

func TestPackage(t *testing.T) {
	x := newLab(t)
	whole := []item{{name: "shop/"}, {name: "shop/shop.php", text: "a"}, {name: "shop/.env", text: "b"}, {name: "shop/node_modules/x.js", text: "c"},
		{name: "shop/.DS_Store", text: "d"}, {name: "shop/test.pem", text: "-----BEGIN PRIVATE KEY-----\n"}}
	_, _, err := x.unpack(t.Context(), zipOf(t, whole...), Options{Format: ZIP, Package: "shop"})
	check(t, err)
	res, _, err := x.unpack(t.Context(), zipOf(t, whole...), Options{Format: ZIP, Package: "shop"})
	check(t, err)
	if len(res.Files) != 5 || len(res.LeftOut) != 0 || !res.Has(".env") || !res.Has("node_modules/x.js") {
		t.Fatal(res.Files, res.LeftOut)
	}
	if res, _, err = x.unpack(t.Context(), zipOf(t, item{name: "de_DE.mo", text: "x"}), Options{Format: ZIP, Package: "."}); err != nil || !res.Has("de_DE.mo") {
		t.Fatal(err)
	}
	// The folder of a developer, without what a Mac adds.
	named := append(slices.Clone(whole), item{name: "__MACOSX/shop/._shop.php", text: "m"})
	if res, _, err = x.unpack(t.Context(), zipOf(t, named...), Options{Format: ZIP, Package: AnyPackage}); err != nil || res.Package != "shop" || !res.Has("shop.php") || res.Has(".DS_Store") {
		t.Fatal(res.Package, err)
	}
	for name, items := range map[string][]item{"loose files": {{name: "shop.php", text: "a"}}, "two folders": {{name: "a/a.php", text: "a"}, {name: "b/b.php", text: "a"}}, "nothing": {{name: "__MACOSX/x", text: "m"}}} {
		if _, _, err = x.unpack(t.Context(), zipOf(t, items...), Options{Format: ZIP, Package: AnyPackage}); err == nil {
			t.Error("accepted", name)
		}
	}
	for _, beside := range []string{"other/x.php", "shop"} {
		if _, _, err = x.unpack(t.Context(), zipOf(t, item{name: "shop/shop.php", text: "a"}, item{name: beside, text: "b"}), Options{Format: ZIP, Package: "shop"}); err == nil {
			t.Error("accepted", beside)
		}
	}
}
