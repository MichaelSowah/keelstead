// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Hold the real archive stream immediately before a selected site.
func slowCapture(t *testing.T, m SiteManager, domain, at string) func() (Receipt, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	ready, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	ctx = agent.WithProgress(ctx, func(step string) {
		if step == "copying "+at {
			once.Do(func() {
				close(ready)
				select {
				case <-resume:
				case <-ctx.Done():
				}
			})
		}
	})
	var r Receipt
	var e error
	go func() {
		defer close(done)
		if domain == "" {
			s, err := m.recorded(at)
			if err != nil {
				e = err
				return
			}
			r, e = m.ScheduledBackup(ctx, s.ServerID, "host", "test")
		} else {
			r, e = m.Backup(ctx, domain, "test")
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-ready:
	case <-done:
		t.Fatal("capture did not pause", e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return func() (Receipt, error) { close(resume); <-done; return r, e }
}
func plaintext(t *testing.T, m SiteManager, id age.Identity, r Receipt) []byte {
	t.Helper()
	_, err := m.VerifyBackup(r.ID)
	must(t, err)
	enc := read(t, filepath.Join(m.host.backups(), r.ID, backup.Archive))
	stream, err := age.Decrypt(bytes.NewReader(enc), id)
	must(t, err)
	b, err := io.ReadAll(stream)
	must(t, err)
	return b
}

func TestSnapshotReleaseAndRestore(t *testing.T) {
	m, _, _, id := stagingWithIdentity(t, "docker", "")
	ctx := t.Context()
	slow, err := m.Create(site.Spec{Domain: "zz.test", Type: "static", Health: "/"})
	must(t, err)
	old, err := m.recorded(stageSource)
	must(t, err)
	finish := slowCapture(t, m, "", slow.Domain)
	// A blocked older writer cannot block a later change to a released site.
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	pending := make(chan error, 1)
	go func() { pending <- m.Delete(wait, slow.Domain, Confirmation(slow)) }()
	ticketsAt(t, m.host.data, 2)
	c, err := m.Launch(ctx, stageSource, stageRepo+"@sha256:"+strings.Repeat("d", 64), 1)
	must(t, err)
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	must(t, m.Rollback(ctx, stageSource, 2))
	_, err = m.ChangeSettings(stageSource, map[string]site.Setting{"LIVE_ONLY": {Value: "changed", Secret: true}})
	must(t, err)
	cancel()
	if err = <-pending; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r, err := finish()
	must(t, err)
	plain := plaintext(t, m, id, r)
	target, restore := restoreFixture(t, m, r.ID, plain)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	s, err := target.recorded(stageSource)
	must(t, err)
	db, err := inventory.Open(target.host.database(), true)
	must(t, err)
	defer db.Close()
	settings, err := db.Settings(s, s.Config, read(t, target.host.key()))
	must(t, err)
	if s.ID != old.ID || s.Config != old.Config || s.Revision != 1 || s.Active.Image != old.Active.Image || settings["LIVE_ONLY"].Value != "production-test" {
		t.Fatal("restored post-snapshot changes", s.Config, s.Revision)
	}
	for _, domain := range []string{slow.Domain, stageTarget} {
		before, err := m.recorded(domain)
		must(t, err)
		after, err := target.recorded(domain)
		must(t, err)
		if before.ID != after.ID || before.Config != after.Config || before.Revision != after.Revision {
			t.Fatal("wrong site", domain)
		}
	}
	scope, err := target.host.reservations(ctx)
	must(t, err)
	if len(scope.Domains) != 0 || scope.Request != "" {
		t.Fatal(scope)
	}
}

func TestSnapshotSingleAndPromotion(t *testing.T) {
	m, _, o := promotionFixture(t, "docker", "")
	s, err := m.Create(site.Spec{Domain: "independent.test", Type: "static", Health: "/"})
	must(t, err)
	finish := slowCapture(t, m, s.Domain, s.Domain)
	_, err = m.Promote(t.Context(), previewPromotion(t, m, o), io.Discard)
	must(t, err)
	must(t, m.Rollback(t.Context(), stageSource, 2))
	r, err := finish()
	must(t, err)
	_, err = m.VerifyBackup(r.ID)
	must(t, err)
}

func TestSnapshotFallbackSkipsReleased(t *testing.T) {
	m, _ := backupFixture(t)
	for _, d := range []string{"a.test", "b.test", "c.test"} {
		_, err := m.Create(site.Spec{Domain: d, Type: "static", Health: "/"})
		must(t, err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("old"), 0600))
	c, err := m.Prepare(t.Context(), "b.test", "static", dir, 0, false)
	must(t, err)
	must(t, m.Activate(t.Context(), "b.test", c.ID, "local", 0))
	s, err := m.recorded("b.test")
	must(t, err)
	finish := slowCapture(t, m, "", "b.test")
	_, err = m.Prepare(t.Context(), "a.test", "static", dir, 0, false)
	must(t, err)
	must(t, os.Remove(filepath.Join(m.host.publicRoot(), s.ID, c.Digest, "public/index.html")))
	_, err = finish()
	var partial *PartialBackup
	if !errors.As(err, &partial) || !slices.Contains(partial.Skipped, "a.test") || len(partial.Saved) != 1 {
		t.Fatal(err, partial)
	}
	safe, e := m.recorded("c.test")
	must(t, e)
	if partial.Saved[0].Scope != safe.ID {
		t.Fatal("recaptured released data")
	}
}

func TestSnapshotWriterOperations(t *testing.T) {
	m, _, _ := processFixture(t)
	ctx := scaledWait(t.Context())
	s, err := m.recorded(stageSource)
	must(t, err)
	must(t, m.SetProcess(t.Context(), s.Domain, worker()))
	finish := slowCapture(t, m, s.Domain, s.Domain)
	expectWait := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, ErrAdmissionTimeout) {
			t.Fatal(err)
		}
	}
	t.Run("delete", func(t *testing.T) { expectWait(t, m.Delete(ctx, s.Domain, Confirmation(s))) })
	t.Run("workers", func(t *testing.T) {
		for _, p := range []site.Process{worker(), {Role: "worker"}, schedulerProcess(), {Role: "scheduler"}} {
			expectWait(t, m.SetProcess(ctx, s.Domain, p))
		}
		_, err := m.ForceWorker(ctx, s.Domain, "")
		expectWait(t, err)
	})
	t.Run("reconcile", func(t *testing.T) {
		for range 2 {
			must(t, m.Reconcile(t.Context()))
		}
		scope, err := m.host.reservations(t.Context())
		must(t, err)
		if !scope.has(s.Domain) {
			t.Fatal("lost reservation")
		}
	})
	t.Run("settings", func(t *testing.T) {
		_, err := m.ChangeSettings(stageTarget, map[string]site.Setting{"OTHER": {Value: "ok"}})
		must(t, err)
	})
	_, err = finish()
	must(t, err)
}

func TestSnapshotExclusiveWaiters(t *testing.T) {
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "held.test", Type: "static", Health: "/"})
	must(t, err)
	finish := slowCapture(t, m, s.Domain, s.Domain)
	path := filepath.Join(t.TempDir(), "mask.json")
	must(t, os.WriteFile(path, []byte(`[{"Table":"users","Column":"email","Action":"email"}]`), 0600))
	ctx := scaledWait(t.Context())
	key := func() io.Reader { return bytes.NewReader(make([]byte, 32)) }
	for _, op := range []string{"restore", "import", "seed"} {
		t.Run(op, func(t *testing.T) {
			var err error
			switch op {
			case "restore":
				_, err = m.Restore(ctx, uuid.NewString(), path, "", key())
			case "import":
				_, err = m.RestoreSite(ctx, uuid.NewString(), path, "new.test", "", key())
			case "seed":
				_, err = m.SeedStage(ctx, s.Domain, "seed.test", uuid.NewString(), path, "")
			}
			if !errors.Is(err, ErrAdmissionTimeout) {
				t.Fatal(op, err)
			}
		})
	}
	initDone, recoveryDone := make(chan error, 1), make(chan error, 1)
	go func() { _, e := m.host.initialize(Options{}, testMount); initDone <- e }()
	go func() { _, e := m.host.recovery("status", "", io.Discard); recoveryDone <- e }()
	ticketsAt(t, m.host.data, 3)
	_, err = finish()
	must(t, err)
	must(t, <-initDone)
	must(t, <-recoveryDone)
}

func TestSnapshotPrune(t *testing.T) {
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "held.test", Type: "static", Health: "/"})
	must(t, err)
	for range 3 {
		_, err = m.Backup(t.Context(), s.Domain, "test")
		must(t, err)
	}
	finish := slowCapture(t, m, s.Domain, s.Domain)
	plan, err := m.Prune(2, "")
	must(t, err)
	pin, err := lock(filepath.Join(m.host.backups(), plan.Remove[0].ID))
	must(t, err)
	if _, err = m.Prune(2, plan.Confirmation); err == nil {
		t.Fatal("pruned pinned archive")
	}
	pin.Close()
	_, err = finish()
	must(t, err)
	if _, err = m.Prune(2, plan.Confirmation); err == nil {
		t.Fatal("accepted stale plan")
	}
}

func TestSnapshotKilledOwner(t *testing.T) {
	if root := os.Getenv("KS_CRASH_COPY"); root != "" {
		l := layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}
		m := SiteManager{host: l, supported: func() error { return nil }}
		ctx := agent.WithProgress(t.Context(), func(step string) {
			if step == "copying lost.test" {
				must(t, syscall.Kill(os.Getpid(), syscall.SIGKILL))
			}
		})
		_, e := m.Backup(ctx, "", "test")
		t.Fatal("missed capture", e)
	}
	m, _ := backupFixture(t)
	s, err := m.Create(site.Spec{Domain: "lost.test", Type: "static", Health: "/"})
	must(t, err)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSnapshotKilledOwner$")
	cmd.Env = append(os.Environ(), "KS_CRASH_COPY="+filepath.Dir(m.host.data))
	if out, err := cmd.CombinedOutput(); err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("%s %v", out, err)
	}
	for range 2 {
		must(t, m.Reconcile(t.Context()))
	}
	ticketsAt(t, m.host.data, 0)
	entries, err := os.ReadDir(m.host.backups())
	must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
	_, err = m.Backup(t.Context(), s.Domain, "test")
	must(t, err)
}

func TestSnapshotRestoreInvalidatesWaiter(t *testing.T) {
	src, id := backupFixture(t)
	_, err := src.Create(site.Spec{Domain: "saved.test", Type: "static", Health: "/"})
	must(t, err)
	r, _, data := openBackup(t, src, id, "")
	target, restore := restoreFixture(t, src, r.ID, data)
	plan, err := restore("")
	must(t, err)
	gate, err := waitLock(t.Context(), target.host.data)
	must(t, err)
	defer gate.Close()
	done := make(chan error, 2)
	go func() { _, err := restore(plan.Confirmation); done <- err }()
	ticketsAt(t, target.host.data, 2)
	go func() {
		_, err := target.Create(site.Spec{Domain: "stale.test", Type: "static", Health: "/"})
		done <- err
	}()
	ticketsAt(t, target.host.data, 3)
	must(t, gate.Close())
	first, second := <-done, <-done
	if first == nil {
		first, second = second, first
	}
	if first == nil || !strings.Contains(first.Error(), "restored during admission") || second != nil {
		t.Fatal(first, second)
	}
	if _, err := target.recorded("stale.test"); err == nil {
		t.Fatal("stale waiter committed")
	}
}

func TestSnapshotSingleSiteRestore(t *testing.T) {
	m, _, _, identity := stagingWithIdentity(t, "go", "go1.26.0")
	ctx := t.Context()
	_, err := m.Create(site.Spec{Type: "static", Domain: "independent.test", Health: "/"})
	must(t, err)
	m.host.sites, err = filepath.EvalSymlinks(m.host.sites)
	must(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	must(t, os.WriteFile(dir+"/index.html", []byte("new"), 0600))
	finish := slowCapture(t, m, stageSource, stageSource)
	c, err := m.Prepare(ctx, "independent.test", "static", dir, 0, false)
	must(t, err)
	must(t, m.Activate(ctx, "independent.test", c.ID, "local", 0))
	r, err := finish()
	must(t, err)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, plaintext(t, m, identity, r), 0600))
	target, _ := backupFixture(t)
	target.connect, target.services = m.connect, m.services
	run := func(confirm string) (ImportPlan, error) {
		return target.RestoreSite(ctx, r.ID, path, "copy.test", confirm, bytes.NewReader(read(t, m.host.key())))
	}
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	s, err := target.recorded("copy.test")
	must(t, err)
	if s.Revision != 1 || s.Active.Image != sourceImage || !s.Isolated() {
		t.Fatal("wrong imported site")
	}
}
