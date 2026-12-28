// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/tree"
)

// killIn ends this program as soon as a file with this name is there.
type killIn struct {
	context.Context
	glob string
}

func (c killIn) Err() error {
	if found, _ := filepath.Glob(c.glob); len(found) > 0 {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	return c.Context.Err()
}

type killedRestore struct{ Root, Archive, ID, Key, Copy, Token, Until string }

const killedRestoreEnv = "KEELSTEAD_KILLED_RESTORE"

func (k killedRestore) run(ctx context.Context, m SiteManager) error {
	key, err := os.ReadFile(k.Key)
	if err != nil {
		return err
	}
	if k.Copy == "" {
		_, err = m.Restore(ctx, k.ID, k.Archive, k.Token, bytes.NewReader(key))
	} else {
		_, err = m.RestoreSite(ctx, k.ID, k.Archive, k.Copy, k.Token, bytes.NewReader(key))
	}
	return err
}

// A power cut while the files of a version, or the data of a site, are loaded.
func TestRestoreKilledWhileLoading(t *testing.T) {
	if input := os.Getenv(killedRestoreEnv); input != "" {
		var k killedRestore
		must(t, json.Unmarshal([]byte(input), &k))
		ownFolders(t)
		m := SiteManager{host: layout{k.Root + "/etc", k.Root + "/state", k.Root + "/log", k.Root + "/run", k.Root + "/srv/sites"}, supported: func() error { return nil }, services: func() []Check { return nil }}
		m.connect = func() (candidateEngine, error) {
			return &setupDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: &testDocker{}}}}}, nil
		}
		t.Fatal(k.run(killIn{t.Context(), filepath.Join(k.Root, k.Until)}, m))
	}
	h := newFilesLab(t)
	r := commitOf(t, h.SiteManager, "one")
	s := h.deploy(r)
	put(t, h.mount(s.Active, "/app/storage"), map[string]string{"app/photo.jpg": "of the site", "app/second.jpg": "too"})
	kill := func(k killedRestore, m SiteManager) {
		t.Helper()
		k.Root = filepath.Dir(m.host.data)
		k.Until = cmp.Or(k.Until, "srv/files/*/app/bootstrap/cache/base.php")
		input, err := json.Marshal(k)
		must(t, err)
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), killedRestoreEnv+"="+string(input))
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("%v %s", err, out)
		}
	}
	half := func(m SiteManager) {
		t.Helper()
		if trees, drafts, err := tree.Trees(m.host.treeRoot()); err != nil || len(trees) != 0 || len(drafts) != 1 {
			t.Fatal("not killed in the middle", trees, drafts, err)
		}
	}
	archive := func(data []byte) string {
		path := filepath.Join(t.TempDir(), "backup.tar")
		must(t, os.WriteFile(path, data, 0600))
		return path
	}

	// The whole server: nothing works there until somebody looks at it.
	b, _, data := openBackup(t, h.SiteManager, h.key, "")
	target, run := restoreFixture(t, h.SiteManager, b.ID, data)
	plan, err := run("")
	must(t, err)
	kill(killedRestore{Archive: archive(data), ID: b.ID, Key: h.host.key(), Token: plan.Confirmation}, target)
	half(target)
	if _, err = target.recorded(h.domain); err == nil {
		t.Fatal("a site with half of its files")
	}
	if err = target.host.checkRestore(); err == nil {
		t.Fatal("no mark")
	}
	if _, err = run(plan.Confirmation); err == nil {
		t.Fatal("went on by itself")
	}

	// One site: the server goes on, and the clean-up removes what is left.
	b, _, data = openBackup(t, h.SiteManager, h.key, h.domain)
	other := newFilesLab(t)
	k := killedRestore{Archive: archive(data), ID: b.ID, Key: h.host.key(), Copy: "copy.test"}
	copied, err := other.RestoreSite(t.Context(), k.ID, k.Archive, k.Copy, "", bytes.NewReader(read(t, k.Key)))
	must(t, err)
	k.Token = copied.Confirmation
	kill(k, other.SiteManager)
	half(other.SiteManager)
	if _, err = other.recorded(k.Copy); err == nil {
		t.Fatal("a site with half of its files")
	}
	sweep := func() {
		must(t, other.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
			return other.sweepLeft(t.Context(), db, h, ticketScope{})
		}))
	}
	sweep()
	if left, _ := filepath.Glob(filepath.Join(other.host.data, importPrefix+"*")); len(left) != 0 {
		t.Fatal(left)
	}
	// The same in the middle of the data of the site.
	k.Until = "srv/sites/*/*/kept/" + unmade + "*/app/photo.jpg"
	kill(k, other.SiteManager)
	photos := func() []string {
		found, _ := filepath.Glob(filepath.Join(filepath.Dir(other.host.data), k.Until))
		return found
	}
	if len(photos()) != 1 {
		t.Fatal("not killed in the middle", photos())
	}
	sweep()
	must(t, other.host.removeAway(t.Context(), time.Minute))
	if len(photos()) != 0 {
		t.Fatal("left", photos())
	}
	must(t, k.run(t.Context(), other.SiteManager))
	back := on(other.SiteManager, other, k.Copy).now()
	if back.Active.Tree.Files != r.Tree.Files {
		t.Fatal(back.Active)
	}
	// Nobody loads any more, so the clean-up takes the half files too.
	drafts, err := filepath.Glob(filepath.Join(other.host.treeRoot(), ".new-*"))
	if err != nil || len(drafts) != 1 {
		t.Fatal(drafts, err)
	}
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(drafts[0], old, old))
	must(t, other.cleanTrees(t.Context(), nil))
	if trees, drafts, err := tree.Trees(other.host.treeRoot()); err != nil || len(drafts) != 0 || len(trees) != 1 || !strings.HasPrefix(trees[0], r.Tree.Files) {
		t.Fatal(trees, drafts, err)
	}
	if _, err = os.Lstat(other.host.restoreMarker()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
