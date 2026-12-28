// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

const hollowSize, hollowEnd = 1 << 40, "the end"

// hollow makes a file that claims a terabyte and has nothing but its end.
func hollow(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	must(t, err)
	defer f.Close()
	_, err = f.WriteAt([]byte(hollowEnd), hollowSize-int64(len(hollowEnd)))
	must(t, err)
	must(t, f.Sync())
	sameHollow(t, path)
}

func sameHollow(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	must(t, err)
	defer f.Close()
	var st unix.Stat_t
	must(t, unix.Fstat(int(f.Fd()), &st))
	end := make([]byte, len(hollowEnd))
	if _, err = f.ReadAt(end, hollowSize-int64(len(end))); err != nil || st.Size != hollowSize || st.Blocks*512 > 64<<20 || string(end) != hollowEnd {
		t.Fatal(path, st.Size, st.Blocks, string(end), err)
	}
}

// A file that claims more than the disk has costs a site nothing. It must not
// stop the backup of any site, nor fill the disk of the next server.
func TestBackupOfFileWithHoles(t *testing.T) {
	h := newFilesLab(t)
	h.with(t, "plain.test")
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	hollow(t, filepath.Join(h.mount(s.Active, "/app/storage"), "big"))
	r, _, data := openBackup(t, h.SiteManager, h.key, "")
	if len(data) > 100<<20 || len(r.Kept) != 0 {
		t.Fatal(len(data), r.Kept)
	}
	target, run := restoreFixture(t, h.SiteManager, r.ID, data)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	now, err := target.recorded(h.domain)
	must(t, err)
	sameHollow(t, filepath.Join(target.host.sites, now.ApplicationID, now.ID, keptFolders, "storage", "big"))

	b, _, data := openBackup(t, h.SiteManager, h.key, h.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	second := newFilesLab(t)
	confirm := ""
	for range 2 {
		plan, err := second.RestoreSite(t.Context(), b.ID, path, "copy.test", confirm, bytes.NewReader(read(t, h.host.key())))
		must(t, err)
		confirm = plan.Confirmation
	}
	copied := on(second.SiteManager, second, "copy.test")
	sameHollow(t, filepath.Join(copied.mount(copied.now().Active, "/app/storage"), "big"))
}

func dirSize(t *testing.T, dir string) (n int64) {
	t.Helper()
	must(t, filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
		return nil
	}))
	return
}

// Real data of one site can need more than the disk has. The others get their
// backup. If the data came while the backup was running, these are only those
// that it had not read yet, and the next backup finds it before it starts.
func TestBackupWithoutRoomForOneSite(t *testing.T) {
	for name, later := range map[string]bool{"before": false, "during": true} {
		t.Run(name, func(t *testing.T) {
			h := newFilesLab(t)
			h.with(t, "a-plain.test")
			h.with(t, "z-plain.test")
			small := h.other(t, "small.test")
			s := small.deploy(commitOf(t, h.SiteManager, "two"))
			put(t, h.mount(s.Active, "/app/storage"), map[string]string{"app/a": "a"})
			s = h.deploy(commitOf(t, h.SiteManager, "one"))
			big := filepath.Join(h.mount(s.Active, "/app/storage"), "big")
			fill := func() { must(t, os.WriteFile(big, bytes.Repeat([]byte("x"), 48<<20), 0600)) }
			if !later {
				fill()
			}
			ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
				used := dirSize(t, h.host.backups())
				scratch, err := filepath.Glob(filepath.Join(h.host.backups(), ".capture-*"))
				must(t, err)
				if _, err = os.Lstat(big); err != nil && len(scratch) > 1 {
					fill() // The check is over, and the archive is begun.
				}
				return backup.Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + max(0, 40<<20-used))}, nil
			})
			_, err := h.Backup(ctx, "", "test")
			var partial *PartialBackup
			if !errors.Is(err, backup.ErrSpace) || !errors.As(err, &partial) || !strings.Contains(err.Error(), h.domain+": the kept folder storage has the most") {
				t.Fatal(err)
			}
			// Sites that the server backup had already read are free again, see
			// snapshot.protected.
			skipped := []string{h.domain}
			if later {
				skipped = []string{"a-plain.test", small.domain, h.domain}
			}
			if len(partial.Saved)+len(skipped) != 4 || !slices.Equal(partial.Skipped, skipped) {
				t.Fatal(partial.Skipped, len(partial.Saved), err)
			}
			history, err := h.BackupHistory()
			must(t, err)
			if i := slices.IndexFunc(history, func(a Attempt) bool { return a.Scope == "host" }); history[i].Blame != h.domain+" storage" || history[i].State != "partial" {
				t.Fatal(history[i])
			}
		})
	}
}

// If the files of the versions alone do not fit, no kept folder is to blame, and
// nothing is tried.
func TestBackupWithoutAnyRoom(t *testing.T) {
	h := newFilesLab(t)
	h.with(t, "plain.test")
	d, err := tree.Begin(h.host.treeRoot())
	must(t, err)
	must(t, errors.Join(d.Folder("storage"), d.Folder("bootstrap/cache")))
	must(t, d.File("public/index.php", false, 20<<20, bytes.NewReader(make([]byte, 20<<20))))
	name, err := d.Publish(t.Context())
	must(t, err)
	r := commitOf(t, h.SiteManager, "one", site.Folder{Path: "storage", Kept: true})
	r.Tree.Files = name
	s := h.deploy(r)
	put(t, h.mount(s.Active, "/app/storage"), map[string]string{"a": "a"})
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Device: 1, Total: 10 << 30, Available: 1<<30 + 10<<20}, nil
	})
	var partial *PartialBackup
	if _, err = h.Backup(ctx, "", "test"); !errors.Is(err, backup.ErrSpace) || strings.Contains(err.Error(), "the most") || errors.As(err, &partial) {
		t.Fatal(err)
	}
}

// The site with the most comes last, or it takes the room of the others.
func TestLargestSiteIsSavedLast(t *testing.T) {
	h := newFilesLab(t)
	first, second, third := h.other(t, "a.test"), h.other(t, "b.test"), h.other(t, "c.test")
	for _, v := range []struct {
		site *filesLab
		size int
	}{{first, 25 << 20}, {second, 20 << 20}, {third, 10}} {
		s := v.site.deploy(commitOf(t, h.SiteManager, "one"))
		must(t, os.WriteFile(filepath.Join(h.mount(s.Active, "/app/storage"), "big"), make([]byte, v.size), 0600))
	}
	// With still less room the next one does not fit either, but all others do.
	for room, skipped := range map[int64][]string{60 << 20: {first.domain}, 18 << 20: {second.domain, first.domain}} {
		ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
			return backup.Capacity{Device: 1, Total: 10 << 30, Available: uint64(1<<30 + max(0, room-dirSize(t, h.host.backups())))}, nil
		})
		_, err := h.Backup(ctx, "", "test")
		var partial *PartialBackup
		if !errors.As(err, &partial) || !slices.Equal(partial.Skipped, skipped) || !strings.Contains(err.Error(), "a.test: the kept folder storage has the most") {
			t.Fatal(room, err)
		}
		must(t, errors.Join(os.RemoveAll(h.host.backups()), os.Mkdir(h.host.backups(), 0700)))
	}
}
