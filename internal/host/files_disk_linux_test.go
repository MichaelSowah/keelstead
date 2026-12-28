// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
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
