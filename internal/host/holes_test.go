// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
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
