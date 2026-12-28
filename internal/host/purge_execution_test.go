// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func purgeLab(t *testing.T) (purgeRunner, age.Identity) {
	t.Helper()
	return purgeLabAt(t, 27)
}

func purgeLabAt(t *testing.T, target int) (purgeRunner, age.Identity) {
	t.Helper()
	testutil.RequireInspector(t)
	m, key := backupFixture(t)
	var err error
	for _, path := range []*string{&m.host.data, &m.host.config, &m.host.sites} {
		*path, err = filepath.EvalSymlinks(*path)
		must(t, err)
	}
	upgradeForNode(t, m, key)
	for v := 27; v <= target; v++ {
		r, _, _ := openBackup(t, m, key, "")
		err = upgradeInventory(t, t.Context(), m, v, r.ID)
		must(t, err)
	}
	return purgerOf(t, m), key
}

func purgerOf(t *testing.T, m SiteManager) purgeRunner {
	t.Helper()
	_, stop := labAgent(t, m)
	stop()
	etc := filepath.Join(filepath.Dir(m.host.data), "etc")
	must(t, os.MkdirAll(etc+"/caddy", 0755))
	must(t, os.MkdirAll(etc+"/systemd/system/timers.target.wants", 0755))
	must(t, os.WriteFile(etc+"/caddy/Caddyfile", []byte("# unrelated\n"), 0644))
	return crashPurger(m)
}
func approvePurge(PurgeCheck) error { return nil }
func retiredStatic(t *testing.T, x purgeRunner) site.Site {
	t.Helper()
	return retiredFolder(t, x, nil)
}

func retiredFolder(t *testing.T, x purgeRunner, folder *string) site.Site {
	t.Helper()
	m := x.manager
	ctx := t.Context()
	s, err := m.Create(site.Spec{Domain: "old.test", Type: "static", Health: "/"})
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("retired"), 0600))
	must(t, os.Mkdir(dir+"/web", 0700))
	must(t, os.WriteFile(dir+"/web/index.html", []byte("retired folder"), 0600))
	c, err := m.PrepareRelease(ctx, s.Domain, DirectRelease{Kind: "static", Input: dir, Folder: folder, Expected: 0})
	must(t, err)
	must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
	if folder != nil {
		// The same bundle now has two different index files on record.
		c, err = m.PrepareRelease(ctx, s.Domain, DirectRelease{Kind: "static", Input: dir, Folder: choose(""), Expected: 1})
		must(t, err)
		must(t, m.Activate(ctx, s.Domain, c.ID, "local", 1))
	}
	s, err = m.recorded(s.Domain)
	must(t, err)
	// Production can retire after clone prepare without allocating a stage.
	_, err = m.CloneBaseline(s.Domain, "unallocated.test", s.Revision, "")
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	return s
}

func TestPurgeExecution(t *testing.T) {
	t.Run("27", func(t *testing.T) {
		x, key := purgeLab(t)
		purgeRetired(t, x, key, retiredStatic(t, x))
	})
	t.Run("proxy files", func(t *testing.T) {
		x, key := purgeLabAt(t, 28)
		l := &fileLab{T: t, SiteManager: x.manager}
		_, err := l.Create(site.Spec{Domain: "old.test", Type: "proxy", Health: "/ready"})
		must(t, err)
		url := l.upstream("old.test", false)
		one, two := assetBundle(t, "one"), assetBundle(t, "two")
		l.deploy("old.test", url, &one, choose("web"), 0)
		l.deploy("old.test", url, &two, nil, 1)
		s := l.deploy("old.test", url, choose(""), nil, 2)
		must(t, l.Delete(t.Context(), s.Domain, Confirmation(s)))
		purgeRetired(t, x, key, s)
	})
	t.Run("28 with a folder", func(t *testing.T) {
		x, key := purgeLabAt(t, 28)
		purgeRetired(t, x, key, retiredFolder(t, x, choose("web")))
	})
}

func purgeRetired(t *testing.T, x purgeRunner, key age.Identity, old site.Site) {
	ctx := t.Context()
	m := x.manager
	rep, err := m.Create(old.Spec)
	must(t, err)
	must(t, os.WriteFile(m.host.activity()+".damaged", nil, 0600))
	must(t, m.host.withActivity(func(s *activity.Store) error {
		_, one := s.SaveDraft(old.ID, 0, []byte("old"), time.Now())
		_, two := s.SaveDraft(rep.ID, 0, []byte("new"), time.Now())
		return errors.Join(one, two)
	}))
	logs := m.host.accessLogs()
	must(t, os.MkdirAll(logs, 0755))
	for _, id := range []string{old.ID, rep.ID} {
		must(t, os.WriteFile(filepath.Join(logs, "keelstead-"+id+".log"), nil, 0640))
	}
	r, _, pre := openBackup(t, m, key, "")
	check, err := x.check(ctx, old.ID, r.ID)
	must(t, err)
	if check.Token == "" || check.Ciphertext != r.SHA256 || check.Preview.Replacement != rep.ID {
		t.Fatal(check)
	}
	if _, err = x.confirm(ctx, rep.ID, check.Token, approvePurge); err == nil {
		t.Fatal("replacement targeted")
	}
	state, err := x.confirm(ctx, old.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" {
		t.Fatal(state)
	}
	again, err := x.confirm(ctx, old.ID, check.Token, nilSafe(t))
	must(t, err)
	if again.ID != state.ID {
		t.Fatal(again)
	}
	must(t, m.host.withActivity(func(s *activity.Store) error {
		gone, one := s.Draft(old.ID)
		kept, two := s.Draft(rep.ID)
		if gone.Number != 0 || string(kept.Document) != "new" {
			t.Error("a removed site left its draft, or took another one's")
		}
		return errors.Join(one, two)
	}))
	if _, err = os.Stat(m.host.activity() + ".damaged"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(m.host.publicRoot(), old.ID)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(logs); err != nil || len(left) != 1 || left[0].Name() != "keelstead-"+rep.ID+".log" {
		t.Fatal("access logs", left, err)
	}
	after, err := m.recorded(rep.Domain)
	must(t, err)
	if after.ID != rep.ID {
		t.Fatal("replacement lost")
	}
	_, err = m.VerifyBackup(r.ID)
	must(t, err)
	postR, b, post := openBackup(t, m, key, "")
	if len(b.Environments) != 1 || len(b.Coverage.Targets) != 0 {
		t.Fatal("unexpected retired data")
	}
	for _, v := range []struct {
		r     Receipt
		plain []byte
		want  int
	}{{r, pre, 1}, {postR, post, 0}} {
		target, try := restoreFixture(t, m, v.r.ID, v.plain)
		plan, e := try("")
		must(t, e)
		_, e = try(plan.Confirmation)
		must(t, e)
		db, e := inventory.Open(target.host.database(), true)
		must(t, e)
		rows, e := db.Retired()
		must(t, e)
		if len(rows) != v.want || len(rows) > 0 && rows[0].ID != old.ID {
			t.Fatal("wrong restored payload", rows)
		}
		must(t, db.CheckSnapshot())
		db.Close()
	}
}
func nilSafe(t *testing.T) func(PurgeCheck) error {
	return func(PurgeCheck) error { t.Fatal("unexpected confirmation"); return nil }
}

func TestPurgeResume(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	_, err := m.Create(s.Spec)
	must(t, err)
	check, err := x.check(ctx, s.ID, "waive")
	must(t, err)
	x.checkpoint = func(label string) error {
		if strings.HasPrefix(label, "after ") {
			return errors.New("interrupted")
		}
		return nil
	}
	state, err := x.confirm(ctx, s.ID, check.Token, approvePurge)
	if err == nil || !state.Started {
		t.Fatal(state, err)
	}
	if _, err = x.confirm(ctx, s.ID, check.Token, nilSafe(t)); err == nil {
		t.Fatal("reused token")
	}
	if _, err = m.Backup(ctx, "", "test"); err == nil {
		t.Fatal("full capture during purge")
	}
	// A surviving site can deploy, reconcile, roll back and back up
	// between batches. None may advance the pending operation.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for i, content := range []string{"retired", "new release"} {
		must(t, os.WriteFile(dir+"/index.html", []byte(content), 0600))
		c, e := m.Prepare(ctx, s.Domain, "static", dir, int64(i), false)
		must(t, e)
		must(t, m.Activate(ctx, s.Domain, c.ID, "local", int64(i)))
	}
	must(t, m.Reconcile(ctx))
	must(t, m.Rollback(ctx, s.Domain, 2))
	openBackup(t, m, key, s.Domain)
	pending, e := m.PurgeStatus(ctx, s.ID)
	must(t, e)
	if pending.ID != state.ID || pending.Sequence != state.Sequence || pending.Finished != "" {
		t.Fatal("automatic resume")
	}
	x.checkpoint = nil
	check, err = x.check(ctx, s.ID, "waive")
	must(t, err)
	state, err = x.confirm(ctx, s.ID, check.Token, approvePurge)
	must(t, err)
	if state.Finished == "" {
		t.Fatal(state)
	}
	db, err := inventory.Open(m.host.database(), true)
	must(t, err)
	defer db.Close()
	must(t, db.CheckSnapshot())
}

func TestPurgeRefusals(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	r, _, _ := openBackup(t, m, key, "")
	p, err := x.check(ctx, s.ID, r.ID)
	must(t, err)
	if _, err = x.check(lowSpace(ctx), s.ID, "waive"); err == nil {
		t.Fatal("no journal reserve")
	}
	if _, err = x.confirm(ctx, s.ID, p.Token[:len(p.Token)-2]+"zz", nilSafe(t)); err == nil {
		t.Fatal("modified token")
	}
	c, err := parsePurgeToken(p.Token)
	must(t, err)
	c.expires = 1
	if _, err = x.preview(ctx, s.ID, c); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatal(err)
	}
	_, err = x.confirm(ctx, s.ID, p.Token, func(PurgeCheck) error { return errors.New("declined") })
	if err == nil {
		t.Fatal("continued despite refusal")
	}
	path := filepath.Join(m.host.publicRoot(), s.ID)
	other := filepath.Join(path, "unapproved")
	_, err = x.confirm(ctx, s.ID, p.Token, func(PurgeCheck) error { return os.WriteFile(other, []byte("survivor"), 0600) })
	if err == nil || string(read(t, other)) != "survivor" {
		t.Fatal("ignored extra entry", err)
	}
	must(t, os.Remove(other))
	archive := filepath.Join(m.host.backups(), r.ID, backup.Archive)
	_, err = x.confirm(ctx, s.ID, p.Token, func(PurgeCheck) error { return os.WriteFile(archive, []byte("damaged"), 0600) })
	if err == nil {
		t.Fatal("damaged archive")
	}
	if _, err = x.check(ctx, s.ID, r.ID); err == nil {
		t.Fatal("damaged backup approved")
	}
	st, e := m.PurgeStatus(ctx, s.ID)
	must(t, e)
	if st.ID != "" {
		t.Fatal(st)
	}
	_, err = os.Stat(path)
	must(t, err)
}
func TestPurgePinnedRecovery(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	r, _, _ := openBackup(t, m, key, "")
	for range 2 {
		openBackup(t, m, key, "")
	}
	p, err := x.check(ctx, s.ID, r.ID)
	must(t, err)
	x.checkpoint = func(at string) error {
		if strings.HasPrefix(at, "after ") {
			return errors.New("power off")
		}
		return nil
	}
	_, err = x.confirm(ctx, s.ID, p.Token, approvePurge)
	if err == nil {
		t.Fatal("no interruption")
	}
	x.checkpoint = nil
	prune, err := m.Prune(2, "")
	must(t, err)
	for _, v := range prune.Remove {
		if v.ID == r.ID {
			t.Fatal("archive unpinned")
		}
	}
	_, err = x.check(ctx, s.ID, r.ID)
	must(t, err)
	archive := filepath.Join(m.host.backups(), r.ID, backup.Archive)
	must(t, os.Remove(archive))
	if _, err = x.check(ctx, s.ID, r.ID); err == nil {
		t.Fatal("missing pinned backup")
	}
	p, err = x.check(ctx, s.ID, "waive")
	must(t, err)
	if !p.State.Waived {
		t.Fatal("no waiver")
	}
	_, err = x.confirm(ctx, s.ID, p.Token, approvePurge)
	must(t, err)
}

func TestPurgeNode(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	src, _, _ := nodeHost(t)
	x.manager.connect = src.connect
	x.manager.services = src.services
	x.manager.router = src.router
	m := x.manager
	registerNode(t, m, stageSource)
	s := startNode(t, m, stageSource, "local")
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	r, _, _ := openBackup(t, m, key, "")
	p, e := x.check(ctx, s.ID, r.ID)
	must(t, e)
	registerNode(t, m, stageTarget)
	x.checkpoint = func(at string) error {
		if at == "intent" {
			return errors.New("stop")
		}
		return nil
	}
	if _, e = x.confirm(ctx, s.ID, p.Token, approvePurge); e == nil || e.Error() != "stop" {
		t.Fatal(e)
	}
	if _, e = m.Launch(ctx, stageTarget, sourceImage, 0); e == nil || !strings.Contains(e.Error(), "reserved") {
		t.Fatal("claimed reserved release", e)
	}
	x.checkpoint = nil
	p, e = x.check(ctx, s.ID, r.ID)
	must(t, e)
	_, e = x.confirm(ctx, s.ID, p.Token, approvePurge)
	must(t, e)
	_, e = m.Launch(ctx, stageTarget, sourceImage, 0)
	must(t, e)
}

func TestPurgeHoldingSwap(t *testing.T) {
	ctx := t.Context()
	x, _ := purgeLab(t)
	s := retiredStatic(t, x)
	p, e := x.check(ctx, s.ID, "waive")
	must(t, e)
	hold := filepath.Join(x.manager.host.publicRoot(), ".purge", p.State.ID)
	x.checkpoint = func(at string) error {
		if strings.HasPrefix(at, "verified ") && strings.Contains(at, "isolate") {
			must(t, os.Rename(hold, hold+".original"))
			must(t, os.Mkdir(hold, 0700))
			must(t, os.Rename(filepath.Join(hold+".original", s.ID), filepath.Join(hold, s.ID)))
			must(t, os.Rename(hold+".original", filepath.Join(x.manager.host.publicRoot(), "unexpected")))
			return errors.New("replacement")
		}
		return nil
	}
	if _, e = x.confirm(ctx, s.ID, p.Token, approvePurge); e == nil || !strings.Contains(e.Error(), "replacement") {
		t.Fatal(e)
	}
	if _, e = x.check(ctx, s.ID, "waive"); e == nil {
		t.Fatal("accepted replacement holding directory")
	}
	_, e = os.Stat(filepath.Join(hold, s.ID))
	must(t, e)
}

func TestPurgeIndependentTypes(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	var ids []string
	for _, kind := range []string{"go", "php", "docker", "proxy"} {
		spec := site.Spec{Domain: kind + ".test", Type: kind, Health: "/"}
		if spec.Container() {
			spec.Port = 8080
		}
		s, e := m.Create(spec)
		must(t, e)
		must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
		ids = append(ids, s.ID)
	}
	r, _, _ := openBackup(t, m, key, "")
	for i, id := range ids {
		p, e := x.check(ctx, id, r.ID)
		must(t, e)
		_, e = x.confirm(ctx, id, p.Token, approvePurge)
		must(t, e)
		list, e := m.Retired(ctx)
		must(t, e)
		if len(list) != len(ids)-i-1 {
			t.Fatal(list)
		}
	}
}

func TestPurgeAbandon(t *testing.T) {
	ctx := t.Context()
	x, key := purgeLab(t)
	m := x.manager
	s := retiredStatic(t, x)
	r, _, _ := openBackup(t, m, key, "")
	p, err := x.check(ctx, s.ID, r.ID)
	must(t, err)
	stop := errors.New("stop after intent")
	x.checkpoint = func(at string) error {
		if at == "intent" {
			return stop
		}
		return nil
	}
	st, err := x.confirm(ctx, s.ID, p.Token, approvePurge)
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	x.checkpoint = nil
	approve := func(got inventory.PurgeState) error {
		if got.ID != st.ID || got.Target != s.ID {
			t.Fatal(got)
		}
		return nil
	}
	if err = m.AbandonPurge(ctx, s.ID, func(inventory.PurgeState) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	hold := filepath.Join(m.host.publicRoot(), ".purge", st.ID)
	must(t, os.MkdirAll(hold, 0700))
	must(t, os.WriteFile(hold+"/keep", []byte("unrelated"), 0600))
	if err = m.AbandonPurge(ctx, s.ID, approve); err == nil || string(read(t, hold+"/keep")) != "unrelated" {
		t.Fatal("removed nonempty holding directory")
	}
	if _, err = m.Backup(ctx, "", "test"); err == nil {
		t.Fatal("lost reservation")
	}
	must(t, os.Remove(hold+"/keep"))
	// The old plan no longer matches. Abandonment must still be possible.
	extra := filepath.Join(m.host.publicRoot(), s.ID, "changed")
	must(t, os.WriteFile(extra, []byte("keep"), 0600))
	if _, err = x.check(ctx, s.ID, r.ID); err == nil {
		t.Fatal("accepted changed payload")
	}
	must(t, m.AbandonPurge(ctx, s.ID, approve))
	if _, err = os.Stat(hold); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if string(read(t, extra)) != "keep" {
		t.Fatal("payload changed")
	}
	must(t, os.Remove(extra))
	status, err := m.PurgeStatus(ctx, s.ID)
	must(t, err)
	if status.ID != "" || status.Retirement != st.Retirement {
		t.Fatal(status)
	}
	db, err := inventory.Open(m.host.database(), true)
	must(t, err)
	id, pin, err := db.PendingPurge()
	db.Close()
	if err != nil || id != "" || pin != "" {
		t.Fatal(id, pin, err)
	}
	openBackup(t, m, key, "")
	if _, err = x.confirm(ctx, s.ID, p.Token, approvePurge); err == nil {
		t.Fatal("replayed abandoned intent")
	}
	next, err := x.check(ctx, s.ID, r.ID)
	must(t, err)
	if next.State.ID == st.ID {
		t.Fatal("reused abandoned ID")
	}
	_, err = x.confirm(ctx, s.ID, next.Token, approvePurge)
	must(t, err)
}

func TestPurgeFileRecheck(t *testing.T) {
	ctx := t.Context()
	x, _ := purgeLab(t)
	s := retiredStatic(t, x)
	p, err := x.check(ctx, s.ID, "waive")
	must(t, err)
	path := filepath.Join(x.manager.host.publicRoot(), s.ID, s.Active.Digest, "public", "index.html")
	_, err = x.confirm(ctx, s.ID, p.Token, func(PurgeCheck) error {
		// Same inode, mode, length and mtime. The ctime still changes.
		info, e := os.Stat(path)
		must(t, e)
		must(t, os.Chmod(path, 0600))
		must(t, os.WriteFile(path, []byte("changed"), 0600))
		must(t, os.Chmod(path, 0444))
		return os.Chtimes(path, info.ModTime(), info.ModTime())
	})
	if !errors.Is(err, errPurgeChanged) || string(read(t, path)) != "changed" {
		t.Fatal(err)
	}
	st, err := x.manager.PurgeStatus(ctx, s.ID)
	must(t, err)
	if st.ID != "" {
		t.Fatal("admitted changed file")
	}
}

func TestPurgeEntryLimits(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/entry", nil, 0600))
	for _, n := range []int{0, 1} {
		f, e := os.Open(dir)
		must(t, e)
		left := n
		_, e = retiredNames(f, &left)
		f.Close()
		if left != 0 || n == 0 && !errors.Is(e, errRetiredEntries) || n == 1 && e != nil {
			t.Fatal(n, left, e)
		}
	}
	x, _ := purgeLab(t)
	s := retiredStatic(t, x)
	path := filepath.Join(x.manager.host.publicRoot(), s.ID, s.Active.Digest, "public", "index.html")
	must(t, os.Chmod(path, 0600))
	must(t, os.Truncate(path, 1<<30+1))
	must(t, os.Chmod(path, 0444))
	if _, err := x.check(t.Context(), s.ID, "waive"); !errors.Is(err, errStaticLimit) {
		t.Fatal(err)
	}
}

func TestPurgeConfirmationBudget(t *testing.T) {
	x, _ := purgeLab(t)
	l := x.manager.host
	c := purgeChoice{operation: "a5226a53-cf94-454c-a870-acdab1691f4b", archive: "waive"}
	for _, elapsed := range []time.Duration{8 * time.Minute, 11 * time.Minute} {
		var p purgePlan
		err := p.signPreview(l, c, elapsed, time.Minute)
		if err == nil || !strings.Contains(err.Error(), "no purge confirmation issued") || p.Token != "" || p.Expires != 0 {
			t.Fatal("unusable token", p.Token, p.Expires, err)
		}
	}
	var p purgePlan
	must(t, p.signPreview(l, c, 8*time.Minute-time.Second, time.Minute))
	got, err := parsePurgeToken(p.Token)
	must(t, err)
	if got.expires != p.Expires || p.Expires <= time.Now().Unix() {
		t.Fatal(p.Expires)
	}
	// Redemption keeps the original deadline, without another time estimate.
	var again purgePlan
	must(t, again.signPreview(l, got, 9*time.Minute, time.Minute))
	if again.Token != p.Token {
		t.Fatal("redemption changed token")
	}
	got.expires = time.Now().Unix() - 1
	if err = again.signPreview(l, got, time.Second, time.Second); err == nil {
		t.Fatal("renewed expired token")
	}
}

func TestPurgeUploadHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upload")
	buf := make([]byte, 32<<10)
	for _, size := range []int{50_000, 7, 0} {
		data := strings.Repeat("x", size)
		must(t, os.WriteFile(path, []byte(data), 0600))
		f, err := os.Open(path)
		must(t, err)
		got, err := retiredHash(t.Context(), f, int64(size), buf)
		must(t, err)
		if got != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
			t.Fatal("incorrect digest for size", size)
		}
		if _, err = retiredHash(t.Context(), f, 1, buf); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("accepted short file", err)
		}
		must(t, f.Close())
	}
}
