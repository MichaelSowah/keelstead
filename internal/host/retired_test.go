// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func previewLab(t *testing.T) (SiteManager, retirementReaders) {
	t.Helper()
	testutil.RequireInspector(t)
	m, _ := backupFixture(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	etc := filepath.Join(filepath.Dir(m.host.data), "etc")
	must(t, os.MkdirAll(etc+"/caddy", 0755))
	must(t, os.WriteFile(etc+"/caddy/Caddyfile", []byte("# empty routes\n"), 0644))
	must(t, m.UpgradeWorkers(t.Context()))
	_, stop := labAgent(t, m)
	stop()
	return m, retirementReaders{etc, os.Geteuid(), func(context.Context, string, []string, []string) ([]string, error) { return nil, nil }, func(context.Context, string, bool) error { return nil }}
}

func managedSnapshot(t *testing.T, l layout) map[string]string {
	t.Helper()
	files := make(map[string]string)
	must(t, filepath.WalkDir(filepath.Dir(l.data), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		i, e := d.Info()
		if e != nil {
			return e
		}
		st := i.Sys().(*syscall.Stat_t)
		var data []byte
		if i.Mode().IsRegular() {
			data = read(t, path)
		}
		files[path] = fmt.Sprintf("%d:%d:%d:%d:%d:%d:%x", st.Ino, st.Uid, st.Gid, i.Mode(), st.Nlink, i.ModTime().UnixNano(), sha256.Sum256(data))
		return nil
	}))
	return files
}

func unchangedPreview(t *testing.T, m SiteManager, r retirementReaders, id, block string) PurgePreview {
	t.Helper()
	before := managedSnapshot(t, m.host)
	rows, err := m.Retired(t.Context())
	must(t, err)
	if len(rows) != 1 || rows[0].ID != id {
		t.Fatal(rows)
	}
	p, err := m.host.previewPurge(t.Context(), id, r)
	must(t, err)
	if block == "" && len(p.Blockers) != 0 || block != "" && !strings.Contains(strings.Join(p.Blockers, " "), block) {
		t.Fatalf("wanted %q, got %+v", block, p)
	}
	if !reflect.DeepEqual(before, managedSnapshot(t, m.host)) {
		t.Fatal("inspection changed managed state")
	}
	return p
}

func TestRetirementPreview(t *testing.T) {
	ctx := t.Context()
	m, r := previewLab(t)
	spec := site.Spec{Domain: "asset.test", Type: "static", Health: "/"}
	s, err := m.Create(spec)
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("unchanged"), 0600))
	c, err := m.Prepare(ctx, s.Domain, "static", dir, 0, false)
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	rep, err := m.Create(spec)
	must(t, err)
	receipt, err := m.Backup(ctx, "", "test")
	must(t, err)
	p := unchangedPreview(t, m, r, s.ID, "")
	if p.Bytes <= 9 || p.Replacement != rep.ID || !strings.Contains(strings.Join(p.History, " "), receipt.ID) {
		t.Fatal(p)
	}
	markers := r.etc + "/caddy/keelstead/" + s.Domain
	must(t, os.MkdirAll(markers, 0755))
	must(t, os.WriteFile(markers+"/1.live", nil, 0600))
	unchangedPreview(t, m, r, s.ID, "route marker")
	must(t, os.Remove(markers+"/1.live"))
	before := managedSnapshot(t, m.host)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = m.host.previewPurge(cancelled, s.ID, r); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err = m.host.previewPurge(ctx, rep.ID, r); err == nil {
		t.Fatal("selected replacement")
	}
	if !reflect.DeepEqual(before, managedSnapshot(t, m.host)) {
		t.Fatal("changed on interruption")
	}
	for _, root := range []string{m.host.publicRoot(), m.host.sites} {
		holding := root + "/.purge"
		must(t, os.Symlink(dir, holding))
		unchangedPreview(t, m, r, s.ID, "link")
		must(t, os.Remove(holding))
		must(t, os.Mkdir(holding, 0700))
		unchangedPreview(t, m, r, s.ID, "")
		must(t, os.WriteFile(holding+"/occupied", nil, 0600))
		unchangedPreview(t, m, r, s.ID, "occupied")
		must(t, os.Remove(holding+"/occupied"))
	}
	path := filepath.Join(m.host.publicRoot(), s.ID, c.Digest, "manifest.json")
	must(t, os.Rename(path, dir+"/saved"))
	unchangedPreview(t, m, r, s.ID, "static")
	must(t, os.Symlink(dir+"/saved", path))
	unchangedPreview(t, m, r, s.ID, "link")
}

func TestRetirementBlockers(t *testing.T) {
	m, r := previewLab(t)
	ctx := t.Context()
	s, err := m.Create(site.Spec{Domain: "busy.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	unchangedPreview(t, m, r, s.ID, "")
	units := r.etc + "/systemd/system"
	must(t, os.MkdirAll(units, 0755))
	base := units + "/keelstead-backup-" + s.ID
	must(t, os.WriteFile(base+".timer", timerFile("04:03"), 0644))
	must(t, os.WriteFile(base+".service", serviceFile(s.ServerID, s.ID, false), 0644))
	unchangedPreview(t, m, r, s.ID, "")
	busy := r
	busy.stopped = func(context.Context, string, bool) error { return errors.New("active timer") }
	unchangedPreview(t, m, busy, s.ID, "active timer")
	busy = r
	busy.docker = func(context.Context, string, []string, []string) ([]string, error) {
		return []string{"leftover bridge"}, nil
	}
	unchangedPreview(t, m, busy, s.ID, "leftover bridge")
	must(t, os.WriteFile(base+".service", []byte("edited"), 0644))
	unchangedPreview(t, m, r, s.ID, "edited unit")
	must(t, os.MkdirAll(r.etc+"/caddy/keelstead/"+s.Domain, 0755))
	must(t, os.WriteFile(r.etc+"/caddy/keelstead/"+s.Domain+"/1.live", nil, 0600))
	unchangedPreview(t, m, r, s.ID, "route marker")
	must(t, os.WriteFile(m.host.data+"/.admission/stale", nil, 0600))
	unchangedPreview(t, m, r, s.ID, "reservations")
	must(t, os.Remove(m.host.data+"/queue.db"))
	unchangedPreview(t, m, r, s.ID, "queue")
}

func TestRetirementUploads(t *testing.T) {
	m, r := previewLab(t)
	s, err := m.Create(site.Spec{Domain: "upload.test", Type: "go", Port: 8080, Health: "/"})
	must(t, err)
	dir, err := m.host.uploadDir(s, true, r.uploadUID)
	must(t, err)
	p := PurgePreview{}
	p.ID = s.ID
	p.Application = s.ID
	p.Uploads = true
	must(t, os.WriteFile(dir+"/file", []byte("hello"), 0600))
	must(t, p.inspectUploads(t.Context(), m.host.sites, r.uploadUID, true))
	if p.Bytes != 5 {
		t.Fatal(p)
	}
	must(t, os.Link(dir+"/file", dir+"/other"))
	if p.inspectUploads(t.Context(), m.host.sites, r.uploadUID, true) == nil {
		t.Fatal("accepted hard link")
	}
}
