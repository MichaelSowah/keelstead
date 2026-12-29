// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/backup"
)

// The pages of the dashboard read the receipts of all backups at once, and a
// site chooses the names in its folders. So a receipt stays small, and still
// has the numbers of all.
func TestReceiptStaysSmall(t *testing.T) {
	var many []KeptWarning
	for i := range 80 {
		f := backup.KeptFolder{Path: fmt.Sprint("storage", i), Count: 90, Changed: 45}
		for range 20 {
			f.Named = append(f.Named, backup.Named{Path: strings.Repeat("<", 200), Reason: backup.NamedLink}, backup.Named{Path: "a", Reason: backup.NamedChanged})
		}
		many = append(many, KeptWarning{"example.test", f})
	}
	for n, all := range map[string][]KeptWarning{"few": many[:3], "many": many, "none": nil} {
		out, more := firstKept(all)
		b, err := json.Marshal(out)
		must(t, err)
		if len(b) > keptText || len(out)+more != len(all) || n == "few" && more != 0 || n == "many" && more == 0 {
			t.Fatal(n, len(b), len(out), more)
		}
		for i, w := range out {
			if w.Count != 90 || w.Changed != 45 || n == "few" && len(w.Named) == 0 || len(all[i].Named) != 40 {
				t.Fatal(n, w)
			}
		}
	}
}

func TestPrintKept(t *testing.T) {
	var out strings.Builder
	f := backup.KeptFolder{Path: "storage", Count: 5, Changed: 3, Named: []backup.Named{{Path: "app/link", Reason: backup.NamedLink}, {Path: "a\n.log", Reason: backup.NamedChanged}, {Path: "was", Reason: backup.NamedReplaced}}}
	uploads := backup.KeptFolder{Count: 1, Named: []backup.Named{{Path: "pipe", Reason: backup.NamedSpecial}}}
	PrintKept(&out, []KeptWarning{{"example.test", f}, {"example.test", uploads}}, 2)
	want := `Warning: 2 entries in the kept folder storage of example.test are not saved:
  "app/link" not saved: a link
  "was" not saved: it became something else while the backup read it
Warning: 3 files in the kept folder storage of example.test changed while they were saved:
  "a\n.log" saved while it changed, so it may be damaged; leave it out if it can be made again
  and 2 more
Warning: 1 entries in the uploads of example.test are not saved:
  "pipe" not saved: no file and no folder
Warning: the same in 2 more folders
`
	if out.String() != want {
		t.Fatal(out.String())
	}
}

func TestBackupWarnings(t *testing.T) {
	h := newFilesLab(t)
	s := h.deploy(commitOf(t, h.SiteManager, "one"))
	for i := range 25 {
		must(t, os.Symlink("/etc", filepath.Join(h.mount(s.Active, "/app/storage"), fmt.Sprintf("%02d%s", i, strings.Repeat("<", 200)))))
	}
	r, _, _ := openBackup(t, h.SiteManager, h.key, "")
	info, err := os.Stat(filepath.Join(h.host.backups(), r.ID, "receipt.json"))
	must(t, err)
	kept, more := h.BackupWarnings(r.ID)
	if info.Size() > 2*keptText || more != 0 || len(kept) != 1 || kept[0].Count != 25 || len(kept[0].Named) == 0 {
		t.Fatal(info.Size(), kept, more)
	}
	points, err := h.ManagementServerBackups(t.Context())
	must(t, err)
	if got := points.Items[0].Kept; len(got) != 1 || got[0].Count != 25 || got[0].NotSaved != 25 || got[0].Files[0].Saved {
		t.Fatalf("%+v", got)
	}
	if kept, more = h.BackupWarnings("33333333-3333-4333-8333-333333333333"); kept != nil || more != 0 {
		t.Fatal(kept)
	}
}
