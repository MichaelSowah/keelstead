// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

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
