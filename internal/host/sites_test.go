// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func TestSiteLifecycleAndPreview(t *testing.T) {
	l, o, _ := sandbox(t)
	o.RecoveryDir = ""
	init, err := l.initialize(o, testMount)
	must(t, err)
	key := read(t, l.key())
	before := read(t, l.database())
	spec := site.Spec{Domain: "hello.example", Type: "docker", Port: 8080, Health: "/ready"}
	image := "ghcr.io/example/hello@sha256:" + strings.Repeat("1", 64)
	var probes int
	var failure error
	m := SiteManager{host: l, supported: func() error { return nil }, services: func() []Check {
		probes++
		return []Check{{"Docker Engine", nil}, {"Caddy", failure}, {"PostgreSQL", nil}}
	}}
	if _, err = m.Create(spec); !errors.Is(err, ErrPending) {
		t.Fatal("registered before recovery", err)
	}
	if _, err = m.Preview(spec.Domain, image, nil); !errors.Is(err, ErrPending) {
		t.Fatal("preview before recovery", err)
	}
	if probes != 0 || !bytes.Equal(before, read(t, l.database())) {
		t.Fatal("changed pending recovery")
	}
	var file bytes.Buffer
	_, err = l.recovery("export", "", &file)
	must(t, err)
	_, err = l.recovery("confirm", fmt.Sprintf("%x", sha256.Sum256(file.Bytes())), io.Discard)
	must(t, err)
	before = read(t, l.database())
	if items, err := m.List(); err != nil || len(items) != 0 {
		t.Fatal("legacy list", err)
	}
	if _, err = m.Status(spec.Domain); !errors.Is(err, site.ErrMissing) {
		t.Fatal("missing site", err)
	}
	guard, err := lock(l.data)
	must(t, err)
	deadline, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err = waitLock(deadline, l.data); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("ignored writer lock")
	}
	must(t, guard.Close())
	if !bytes.Equal(before, read(t, l.database())) {
		t.Fatal("unexpected migration")
	}
	item, err := m.Create(spec)
	must(t, err)
	if item.ServerID != init.ID {
		t.Fatal("wrong host")
	}
	before = read(t, l.database())
	got, err := m.Status("HELLO.Example.")
	must(t, err)
	if got != item {
		t.Fatal("registration changed")
	}
	if _, err = m.Preview(spec.Domain, "ghcr.io/example/hello:main", nil); err == nil || probes != 0 {
		t.Fatal("invalid reference probed")
	}
	failure = io.ErrUnexpectedEOF
	if _, err = m.Preview(spec.Domain, image, nil); !errors.Is(err, failure) {
		t.Fatal("ignored service failure", err)
	}
	failure = nil
	plan, err := m.Preview(spec.Domain, image, nil)
	must(t, err)
	if probes != 2 || plan.Site != item || plan.Platform != "linux/"+runtime.GOARCH || plan.Image != image {
		t.Fatal("unexpected preview")
	}
	must(t, l.inspect())
	again, err := l.initialize(Options{}, testMount)
	must(t, err)
	if again.ID != init.ID || !again.Existing || !bytes.Equal(before, read(t, l.database())) || !bytes.Equal(key, read(t, l.key())) {
		t.Fatal("reads or repeat initialization changed server state")
	}
}

func TestApplicationPresets(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	for _, kind := range []string{"docker", "php", "go"} {
		spec := site.Spec{Domain: kind + ".test", Type: kind, Port: 8080, Health: "/"}
		item, err := m.Create(spec)
		must(t, err)
		got, err := m.Status(spec.Domain)
		must(t, err)
		if item != got || item.Spec != spec {
			t.Fatal(got)
		}
	}
	items, err := m.List()
	must(t, err)
	if len(items) != 3 || items[0].Type != "docker" {
		t.Fatal(items)
	}
}

func TestPendingSettings(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	spec := site.Spec{Domain: "env.test", Type: "docker", Port: 8080, Health: "/"}
	_, err = m.Create(spec)
	must(t, err)
	const sensitive = "private-setting-value"
	_, err = m.ChangeSettings(spec.Domain, map[string]site.Setting{"TEST": {Value: sensitive, Secret: true}})
	must(t, err)
	if bytes.Contains(read(t, l.database()), []byte(sensitive)) {
		t.Fatal("plaintext persisted")
	}
	for _, batch := range []map[string]site.Setting{{"TEST": {Value: "x"}}, {"GOOD": {Value: "x"}, "NO KEY": {Value: "bad"}}, {"UNKNOWN": {Unset: true}}} {
		if _, err = m.ChangeSettings(spec.Domain, batch); err == nil {
			t.Fatal("accepted invalid change")
		}
	}
	s, values, err := m.Settings(spec.Domain)
	must(t, err)
	if s.Config != 1 || len(values) != 1 || values["TEST"].Value != "" || !values["TEST"].Secret {
		t.Fatal("unexpected list")
	}
	_, err = m.ChangeSettings(spec.Domain, map[string]site.Setting{"TEST": {Unset: true}})
	must(t, err)
	must(t, m.writeSite(spec.Domain, func(db *inventory.Store, s site.Site) error {
		old, err := m.environment(db, s, site.Candidate{Config: 1})
		if err != nil {
			return err
		}
		current, err := m.environment(db, s, site.Candidate{Config: 2})
		if len(old.Values) != 1 || old.Values[0] != "TEST="+sensitive || len(current.Values) != 0 {
			t.Fatal("snapshot changed")
		}
		return err
	}))
}

func TestDatabasePlan(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	s, err := m.Create(site.Spec{Domain: "db.test", Type: "php", Port: 8080, Health: "/"})
	must(t, err)
	key := read(t, l.key())
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, item site.Site) error {
		d, err := db.PlanDatabase(item, "app", key)
		must(t, err)
		item, err = db.Site(s.Domain)
		must(t, err)
		again, err := db.PlanDatabase(item, "app", key)
		if err != nil || d != again {
			t.Fatal("database retry changed credentials")
		}
		if _, err = db.PlanDatabase(item, "other", key); err == nil {
			t.Fatal("replaced database")
		}
		a, err := db.Password(key, item, false)
		must(t, err)
		b, err := db.Password(key, item, true)
		must(t, err)
		if a == b || bytes.Contains(read(t, l.database()), []byte(a)) {
			t.Fatal("incorrect database credential handling")
		}
		must(t, db.FinishDatabase(item))
		item, err = db.Site(s.Domain)
		must(t, err)
		before, err := m.environment(db, item, site.Candidate{})
		must(t, err)
		after, err := m.environment(db, item, site.Candidate{Config: 1})
		must(t, err)
		if before.Postgres || !after.Postgres || len(after.Mask) != 1 || after.Mask[0] != a || len(after.Values) != 5 {
			t.Fatal("wrong database environment")
		}
		// Only a release that asked for them gets the standard names.
		named := site.Candidate{Config: 1, Names: true}
		all, err := m.environment(db, item, named)
		must(t, err)
		if len(all.Values) != 13 || !slices.Contains(all.Values, "DB_PASSWORD="+a) || !slices.Contains(all.Values, "DB_CONNECTION=pgsql") {
			t.Fatal("standard names missing", len(all.Values))
		}
		migrating, err := m.commandEnvironment(db, item, named, true)
		must(t, err)
		if !slices.Contains(migrating.Values, "DB_PASSWORD="+b) || !slices.Contains(migrating.Values, "DB_USERNAME="+item.Database.Role(true)) {
			t.Fatal("migration without its own role")
		}
		// One value set by hand wins, and nothing is mixed into it.
		_, err = db.ChangeSettings(item, key, map[string]site.Setting{"DB_HOST": {Value: "db.example.com"}})
		must(t, err)
		item, err = db.Site(s.Domain)
		must(t, err)
		own, err := m.environment(db, item, site.Candidate{Config: item.Config, Names: true})
		must(t, err)
		if len(own.Values) != 6 || !slices.Contains(own.Values, "DB_HOST=db.example.com") {
			t.Fatal("mixed connection", len(own.Values))
		}
		return nil
	}))
}

func TestUploadDirectory(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	s := site.Site{ApplicationID: uuid.NewString(), ID: uuid.NewString()}
	dir, err := l.uploadDir(s, true, os.Geteuid())
	must(t, err)
	must(t, os.WriteFile(dir+"/image", []byte("sample"), 0600))
	same, err := l.uploadDir(s, false, os.Geteuid())
	must(t, err)
	if string(read(t, same+"/image")) != "sample" {
		t.Fatal("upload lost")
	}
	s.ID = uuid.NewString()
	other, err := l.uploadDir(s, true, os.Geteuid())
	must(t, err)
	if _, err = os.Stat(other + "/image"); !os.IsNotExist(err) {
		t.Fatal("shared data")
	}
	must(t, os.Remove(other))
	must(t, os.Symlink(dir, other))
	if _, err = l.uploadDir(s, false, os.Geteuid()); err == nil {
		t.Fatal("accepted redirected storage")
	}
}

func TestWaitForInventoryWriter(t *testing.T) {
	dir := t.TempDir()
	guard, err := lock(dir)
	must(t, err)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := waitLock(canceled, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	release := time.AfterFunc(75*time.Millisecond, func() { guard.Close() })
	defer release.Stop()
	f, err := waitLock(t.Context(), dir)
	must(t, err)
	must(t, f.Close())
}

func TestQueuedWriterRejectsStaleRevision(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	s, err := m.Create(site.Spec{Domain: "race.test", Type: "static", Health: "/"})
	must(t, err)
	done := make(chan error, 1)
	must(t, m.writeSite(s.Domain, func(db *inventory.Store, current site.Site) error {
		_, e := db.StageArtifact(current, site.Candidate{Digest: strings.Repeat("a", 64), IndexHash: strings.Repeat("b", 64)})
		if e != nil {
			return e
		}
		current, e = db.Site(s.Domain)
		if e != nil {
			return e
		}
		p, e := db.BeginRoute(current, "local", "site.activate")
		if e != nil {
			return e
		}
		go func() {
			_, e := m.Prepare(t.Context(), s.Domain, "static", "", 0, false)
			done <- e
		}()
		select {
		case <-time.After(100 * time.Millisecond):
		case e := <-done:
			t.Fatalf("did not wait for first writer: %v", e)
		}
		if e = db.CommitRoute(p); e != nil {
			return e
		}
		return db.FinishRoute(p.ID, true)
	}))
	if err = <-done; err == nil || !strings.Contains(err.Error(), "active revision changed") {
		t.Fatal("stale request was not rejected", err)
	}
}

func TestStagingUploadsRetry(t *testing.T) {
	l, o, _ := sandbox(t)
	_, err := l.initialize(o, testMount)
	must(t, err)
	m := SiteManager{host: l, supported: func() error { return nil }}
	prod, err := m.Create(site.Spec{Domain: "app.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	uid := os.Geteuid()
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		stage, e := db.RegisterStaging(prod, "stage.test")
		must(t, e)
		must(t, m.ensureUploads(db, &prod, uid))
		src, e := l.uploadDir(prod, false, uid)
		must(t, e)
		must(t, os.WriteFile(src+"/item", []byte("live"), 0600))
		must(t, m.ensureUploads(db, &stage, uid))
		dst, e := l.uploadDir(stage, false, uid)
		must(t, e)
		if _, e = os.Stat(dst + "/item"); !os.IsNotExist(e) {
			t.Fatal("inherited upload")
		}
		must(t, os.WriteFile(dst+"/item", []byte("private"), 0600))
		stage, e = db.Site(stage.Domain)
		must(t, e)
		if !stage.Uploads {
			t.Fatal("missing stage uploads flag")
		}
		must(t, m.ensureUploads(db, &stage, uid))
		if string(read(t, dst+"/item")) != "private" || string(read(t, src+"/item")) != "live" {
			t.Fatal("lost isolation on retry")
		}
		must(t, os.Rename(dst, dst+".saved"))
		if m.ensureUploads(db, &stage, uid) == nil {
			t.Fatal("recreated missing storage")
		}
		stage.ID = prod.ID
		if _, e = l.uploadDir(stage, false, uid); e == nil {
			t.Fatal("accepted production path")
		}
		return nil
	}))
}
