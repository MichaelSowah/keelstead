// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/management"
)

// A site whose owner changed modes and names leaves completely, with its trash.
func TestPurgeTrash(t *testing.T) {
	for _, stop := range []string{"", "before", "after", "verified"} {
		t.Run(stop, func(t *testing.T) {
			x := newDiskLab(t)
			uploads := x.place("uploads")
			x.write(x.uploads+"/keep.txt", "keep")
			x.write(x.uploads+"/a/b.txt", "old")
			must(t, os.Symlink("/etc/passwd", x.uploads+"/a/link"))
			must(t, unix.Mkfifo(x.uploads+"/a/pipe", 0600))
			must(t, x.ask(management.DiskTrash, management.DiskInput{IDs: []string{x.list(uploads)["a"].ID}}, nil))
			must(t, os.Chmod(x.uploads+"/keep.txt", 0444))
			must(t, os.Chmod(x.uploads, 0777)) // As the site itself can do.
			must(t, x.Delete(t.Context(), x.domain, Confirmation(x.now())))
			if st, err := os.Stat(x.uploads); err != nil || st.Mode().Perm() != 0700 {
				t.Fatal(st.Mode(), err)
			}
			if _, err := x.ManagementDisk(t.Context(), x.id, management.DiskPlaces, management.DiskInput{}); err == nil {
				t.Fatal("a retired site shows its files")
			}
			r, _, _ := openBackup(t, x.SiteManager, x.key, "")
			purge := crashPurger(x.SiteManager)
			purge.readers.uploadUID = siteUser
			p, err := purge.check(t.Context(), x.id, r.ID)
			must(t, err)
			if !strings.Contains(strings.Join(append(p.Preview.Resources, p.Remaining...), "\n"), "its trash, which no backup has") {
				t.Fatal(p.Preview.Resources, p.Remaining)
			}
			if stop != "" {
				cut := errors.New("cut")
				purge.checkpoint = func(at string) error {
					if strings.HasPrefix(at, stop) && strings.HasSuffix(at, " trash remove held folder") {
						return cut
					}
					return nil
				}
				if _, err = purge.confirm(t.Context(), x.id, p.Token, approvePurge); !errors.Is(err, cut) {
					t.Fatal(err)
				}
				purge.checkpoint = nil
				p, err = purge.check(t.Context(), x.id, r.ID)
				must(t, err)
			}
			state, err := purge.confirm(t.Context(), x.id, p.Token, approvePurge)
			if err != nil || state.Finished == "" {
				t.Fatal(state, err)
			}
			x.settleDisks(t.Context(), time.Now())
			for _, dir := range []string{filepath.Dir(x.uploads), x.host.sites + "/.purge/" + state.ID} {
				if _, err = os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Fatal(dir, err)
				}
			}
		})
	}
}
