// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/tree"
)

// Runs with KS_SMALL_DISK=1 and TMPDIR on a disk of its own of about 1.5 GB,
// which it fills. The check before writing is told that there is room, as when
// something else fills the disk meanwhile.
func TestFilesOnAFullDisk(t *testing.T) {
	if os.Getenv("KS_SMALL_DISK") == "" {
		t.Skip("needs a small disk")
	}
	x := newSourceLab(t)
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) { return backup.Capacity{Available: 100 << 30}, nil })
	free := func() uint64 {
		var s unix.Statfs_t
		must(t, unix.Statfs(x.host.incoming(), &s))
		return s.Bavail * uint64(s.Bsize)
	}
	leave := func(name string, room uint64) {
		f, err := os.Create(filepath.Join(filepath.Dir(x.host.incoming()), name))
		must(t, err)
		must(t, unix.Fallocate(int(f.Fd()), 0, 0, int64(free()-room)))
		must(t, f.Close())
	}
	must(t, x.cleanFiles(ctx)) // Makes the folder.
	leave("most", 100<<20)     // The archive, its copy for the helper, and half of the files.
	data := zipFiles(t, map[string]string{"a.php": string(someBytes(20 << 20)), "b.php": string(someBytes(20<<20 + 1))})
	source := FileSource{Origin: "zip", Size: int64(len(data)), SHA256: sumOf(data)}
	_, err := x.PrepareFiles(ctx, x.domain, source, bytes.NewReader(data))
	if r := resultOf(err); r.Code != "disk_full" {
		t.Fatalf("%+v %v", r, err)
	}
	if len(x.trees(t)) != 0 || len(x.prepared(t)) != 0 || free() < 90<<20 {
		t.Fatal("the full disk stays full", free())
	}
	// The helper keeps a copy of the archive. It can also be the one that finds
	// no room.
	leave("more", 60<<20)
	if _, err = x.PrepareFiles(ctx, x.domain, source, bytes.NewReader(data)); resultOf(err).Code != "disk_full" {
		t.Fatal(err)
	}
	// An upload keeps what it has and goes on once there is room again.
	small := someBytes(4 * management.PieceSize)
	u, err := x.UploadBegin(ctx, management.UploadInput{Name: "shop.zip", Size: int64(len(small))})
	must(t, err)
	u, err = x.UploadPiece(ctx, u.ID, 0, pieceOf(small, 0))
	must(t, err)
	leave("rest", 1<<20)
	f, err := os.OpenFile(filepath.Join(filepath.Dir(x.host.incoming()), "rest"), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	for err == nil {
		_, err = f.Write(make([]byte, 4096))
	}
	must(t, f.Close())
	if _, err = x.UploadPiece(ctx, u.ID, 1, pieceOf(small, 1)); resultOf(err).Code != "disk_full" {
		t.Fatal(err)
	}
	must(t, os.Remove(filepath.Join(filepath.Dir(x.host.incoming()), "rest")))
	if u, err = x.Upload(ctx, u.ID); err != nil || u.Next != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	send(t, x.SiteManager, u, small)
	finish(t, x.SiteManager, u.ID, small)
}

// Runs with KS_LARGEST_PROJECT=1 where the archive helper is installed, and says
// how long the largest project takes that Keelstead accepts.
func TestLargestProject(t *testing.T) {
	if os.Getenv("KS_LARGEST_PROJECT") == "" {
		t.Skip("needs the installed archive helper")
	}
	const files = tree.MaxFiles - 5000 // In 100 folders with 49 folders each.
	x := newSourceLab(t)
	x.tools.archives = nil
	noise := someBytes(files * 1800)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	left := int64(tree.MaxBytes)
	for i := range files {
		// Most of a file is text that packs well, so that the ZIP stays below 100 MiB.
		size := left / int64(files-i)
		left -= size
		w, err := z.Create(fmt.Sprintf("d%03d/e%02d/f%05d.php", i%4900/49, i%4900%49, i))
		must(t, err)
		text := bytes.Repeat([]byte(" "), int(size))
		copy(text, noise[i*1800:(i+1)*1800])
		_, err = w.Write(text)
		must(t, err)
	}
	must(t, z.Close())
	data := b.Bytes()
	if len(data) > management.MaxUpload {
		t.Fatal("the ZIP is too large", len(data))
	}
	start := time.Now()
	got, err := x.PrepareFiles(t.Context(), x.domain, FileSource{Origin: "zip", Size: int64(len(data)), SHA256: sumOf(data)}, bytes.NewReader(data))
	must(t, err)
	took := time.Since(start)
	list, err := tree.Read(x.host.treeRoot(), got.Files)
	must(t, err)
	start = time.Now()
	_, err = tree.Verify(t.Context(), x.host.treeRoot(), got.Files)
	must(t, err)
	t.Logf("ZIP %d MiB, %d files and folders, %d MiB: ready after %s, checked again in %s", len(data)>>20, len(list.Entries), tree.MaxBytes>>20, took.Round(time.Second/10), time.Since(start).Round(time.Second/10))
	if took > 5*time.Minute {
		t.Fatal("too close to the limit of 10 minutes")
	}
}
