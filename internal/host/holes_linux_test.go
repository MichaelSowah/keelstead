// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

// Uploads of an image site are the same: backup, removal for good with that
// backup, and a restore.
func TestUploadWithHoles(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	x, key := purgeLab(t)
	x.readers.uploadUID = uploadUID
	m := x.manager
	var sites []site.Site
	for _, name := range []string{"old.test", "kept.test"} {
		s, err := m.Create(site.Spec{Domain: name, Type: "docker", Port: 8080, Health: "/"})
		must(t, err)
		must(t, m.EnableUploads(name))
		dir, err := m.host.uploadDir(s, false, uploadUID)
		must(t, err)
		hollow(t, dir+"/big")
		must(t, os.WriteFile(dir+"/small", []byte("small"), 0600))
		must(t, os.Chown(dir+"/big", uploadUID, uploadUID))
		must(t, os.Chown(dir+"/small", uploadUID, uploadUID))
		s, err = m.recorded(name)
		must(t, err)
		sites = append(sites, s)
	}
	r, _, data := openBackup(t, m, key, "")
	target, run := restoreFixture(t, m, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	now, err := target.recorded("kept.test")
	must(t, err)
	dir, err := target.host.uploadDir(now, false, uploadUID)
	must(t, err)
	sameHollow(t, dir+"/big")
	if string(read(t, dir+"/small")) != "small" {
		t.Fatal("small")
	}
	must(t, m.Delete(t.Context(), "old.test", Confirmation(sites[0])))
	r, _, _ = openBackup(t, m, key, "")
	check, err := x.check(t.Context(), sites[0].ID, r.ID)
	must(t, err)
	state, err := x.confirm(t.Context(), sites[0].ID, check.Token, approvePurge)
	if err != nil || state.Finished == "" {
		t.Fatal(state, err)
	}
	if _, err = os.Lstat(filepath.Join(m.host.sites, sites[0].ApplicationID, sites[0].ID, "uploads")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// The copy for staging takes no more room than the original.
func TestUploadCopyKeepsHoles(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	src, dst := t.TempDir(), t.TempDir()
	for _, dir := range []string{src, dst} {
		must(t, errors.Join(os.Chown(dir, uploadUID, uploadUID), os.Chmod(dir, 0700)))
	}
	const size = 300 << 20
	for name, at := range map[string]int64{"middle": 100 << 20, "end": size - 5, "none": -1} {
		f, err := os.Create(filepath.Join(src, name))
		must(t, err)
		must(t, f.Truncate(size))
		if at >= 0 {
			_, err = f.WriteAt([]byte("hello"), at)
			must(t, err)
		}
		must(t, f.Chown(uploadUID, uploadUID))
		must(t, f.Close())
	}
	open := func(name string) *os.File {
		f, err := os.Open(name)
		must(t, err)
		t.Cleanup(func() { f.Close() })
		return f
	}
	first, err := uploadLimits.copyTree(t.Context(), open(src), open(dst), nil)
	must(t, err)
	must(t, uploadLimits.verify(t.Context(), open(src), open(dst), first, nil))
	for _, name := range []string{"middle", "end", "none"} {
		var st unix.Stat_t
		must(t, unix.Stat(filepath.Join(dst, name), &st))
		if st.Size != size || st.Blocks*512 > 2<<20 {
			t.Error(name, st.Size, st.Blocks)
		}
	}
}

// The number of files in the documentation is one that a backup really takes. A
// site with more than its share stops only the backup of all sites together, and
// it is the one that is named.
func TestBackupOfManyKeptFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("200,000 files")
	}
	h := newFilesLab(t)
	h.with(t, "plain.test")
	small := h.other(t, "a-small.test")
	one := small.deploy(commitOf(t, h.SiteManager, "two"))
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	storage := h.mount(s.Active, "/app/storage")
	count := func(dir string) (n int) {
		must(t, filepath.WalkDir(dir, func(string, fs.DirEntry, error) error { n++; return nil }))
		return
	}
	left := 200_000 - count(storage) - count(small.mount(one.Active, "/app/storage"))
	must(t, os.MkdirAll(storage+"/app/many", 0755))
	left--
	for i := range left {
		must(t, os.WriteFile(fmt.Sprintf("%s/app/many/%080d", storage, i), nil, 0600))
	}
	r, err := h.Backup(t.Context(), "", "test")
	if err != nil || len(r.Kept) != 0 {
		t.Fatal(err, r.Kept)
	}
	must(t, os.WriteFile(filepath.Join(small.mount(one.Active, "/app/storage"), "one-more"), nil, 0600))
	_, err = h.Backup(t.Context(), "", "test")
	var partial *PartialBackup
	if !errors.Is(err, backup.ErrKeptMany) || !errors.As(err, &partial) || !strings.Contains(err.Error(), h.domain+": the kept folder storage has the most") || len(partial.Saved) != 3 {
		t.Fatal(err)
	}
	// More than that is too much for any backup, and still only its own problem.
	must(t, os.WriteFile(storage+"/a", nil, 0600))
	for range 20 {
		f, err := os.CreateTemp(storage, "more")
		must(t, err)
		must(t, f.Close())
	}
	_, err = h.Backup(t.Context(), "", "test")
	if !errors.As(err, &partial) || !strings.Contains(err.Error(), h.domain+": the kept folder storage has the most") || !slices.Equal(partial.Skipped, []string{h.domain}) || len(partial.Saved) != 2 {
		t.Fatal(err)
	}
}

// Uploads are copied up to the reserve, however many files there are.
func TestUploadsNeedRoom(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	m, _ := newServer(t)
	s := site.Site{ID: "11111111-1111-4111-8111-111111111111", ApplicationID: "11111111-1111-4111-8111-111111111111"}
	s.Uploads = true
	member := "sites/" + s.ID + "/uploads"
	const room = 1 << 20
	for name, tc := range map[string]struct {
		entry backup.Entry
		data  []byte
		files int
	}{
		"parts":   {backup.Entry{Holes: true}, crumbs(1000), 1},
		"plain":   {backup.Entry{}, make([]byte, 5*room), 1}, // Nobody has counted it.
		"files":   {backup.Entry{Size: 1}, []byte("x"), 500},
		"folders": {backup.Entry{Directory: true}, nil, 500},
	} {
		tmp := t.TempDir()
		must(t, os.MkdirAll(filepath.Join(tmp, member), 0700))
		entries := []backup.Entry{{Name: member, Directory: true, Mode: 0700}}
		for i := range tc.files {
			e := tc.entry
			e.Name, e.Mode = fmt.Sprint(member, "/", i), 0600
			must(t, os.WriteFile(filepath.Join(tmp, e.Name), tc.data, 0600))
			entries = append(entries, e)
		}
		before := usedBlocks(t, m.host.sites)
		ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + max(0, room-usedBlocks(t, m.host.sites)+before))}, nil
		})
		err := m.host.importUploads(ctx, tmp, s, s.ID, entries)
		if used := usedBlocks(t, m.host.sites) - before; !errors.Is(err, backup.ErrSpace) || used > room {
			t.Error(name, used, err)
		}
		must(t, os.RemoveAll(filepath.Join(m.host.sites, s.ID)))
	}
}
