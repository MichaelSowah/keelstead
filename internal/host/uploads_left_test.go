// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/site"
)

// uploads is a site whose version has a folder for uploads, and what is in it.
type uploads struct {
	*filesLab
	dir string
}

func newUploads(t *testing.T) uploads {
	h := newPHPLab(t)
	h.deploy(commitOf(t, h.SiteManager, "one"))
	s := applyDeployment(t, h.SiteManager, h.now(), "runtime", choosing(otherPHP(4)))
	return uploads{h, h.mount(s.Active, "/keelstead/tmp")}
}

func (u uploads) put(name string) {
	u.t.Helper()
	must(u.t, os.MkdirAll(filepath.Dir(filepath.Join(u.dir, name)), 0700))
	must(u.t, os.WriteFile(filepath.Join(u.dir, name), []byte("x"), 0600))
}

// has compares everything in the folder, by name.
func (u uploads) has(want ...string) {
	u.t.Helper()
	got := []string{}
	must(u.t, filepath.WalkDir(u.dir, func(path string, _ os.DirEntry, err error) error {
		if err == nil && path != u.dir {
			name, _ := filepath.Rel(u.dir, path)
			got = append(got, name)
		}
		return err
	}))
	if slices.Sort(want); !slices.Equal(got, want) {
		u.t.Fatalf("has %q, want %q", got, want)
	}
}

// Docker starts a container again by itself after a crash or a reboot. What its
// earlier run left goes, and what the present one writes stays.
func TestUploadsLeftByACrash(t *testing.T) {
	u := newUploads(t)
	outside := filepath.Join(t.TempDir(), "outside")
	must(t, os.Mkdir(outside, 0700))
	must(t, os.WriteFile(filepath.Join(outside, "kept"), nil, 0600))
	u.put("phpKilled")
	u.put("old/deep/file")
	u.put("used/before")
	must(t, os.Symlink(outside, filepath.Join(u.dir, "link")))
	// A program can give a file any time of change it likes.
	pause := func() { time.Sleep(30 * time.Millisecond) }
	pause()
	u.docker.started = time.Now()
	pause()
	u.put("phpNow")
	u.put("used/now")
	u.put("phpDated")
	past := time.Now().AddDate(-1, 0, 0)
	must(t, os.Chtimes(filepath.Join(u.dir, "phpDated"), past, past))

	all := []string{"link", "old", "old/deep", "old/deep/file", "phpDated", "phpKilled", "phpNow", "used", "used/before", "used/now"}
	later := time.Now().Add(3 * time.Hour)
	sweep := func(now time.Time) { t.Helper(); must(t, u.sweepUploads(t.Context(), now)) }

	// Without the time of the start nothing can be compared.
	started := u.docker.started
	u.docker.started = time.Time{}
	sweep(later)
	u.docker.started, u.docker.inspectErr = started, errors.New("no answer")
	_ = u.sweepUploads(t.Context(), later)
	u.docker.inspectErr, u.docker.missing = nil, true
	sweep(later)
	u.docker.missing = false
	u.has(all...)

	sweep(later)
	u.has("phpDated", "phpNow", "used", "used/now")
	if _, err := os.Stat(filepath.Join(outside, "kept")); err != nil {
		t.Fatal("followed a link", err)
	}
	// The next start makes the rest old. The folder itself stays.
	pause()
	u.docker.started = time.Now()
	sweep(later)
	u.has()
}

// The clock was ahead when the container started, and then it was set back. A
// new upload looks older than the start. One that somebody still sends or uses
// is never an hour old.
func TestUploadsAfterTheClockWasSetBack(t *testing.T) {
	u := newUploads(t)
	u.put("phpNow")
	written := time.Now()
	u.docker.started = written.Add(20 * time.Minute)
	for _, now := range []time.Duration{0, 21 * time.Minute, 59 * time.Minute} {
		must(t, u.sweepUploads(t.Context(), written.Add(now)))
		u.has("phpNow")
	}
	// What an earlier run left waits for that hour and no longer.
	must(t, u.sweepUploads(t.Context(), written.Add(61*time.Minute)))
	u.has()
}

// The start of the agent and site reconcile do it too. A container that cannot
// be read stops neither.
func TestUploadsAreSweptAtTheStart(t *testing.T) {
	u := newUploads(t)
	defer func(was time.Duration) { uploadRest = was }(uploadRest)
	uploadRest = 0
	for _, sweep := range []func(){func() { u.sweepAtStart(t.Context()) }, func() { must(t, u.Reconcile(t.Context())) }} {
		u.put("phpKilled")
		time.Sleep(30 * time.Millisecond)
		u.docker.started = time.Now()
		time.Sleep(30 * time.Millisecond) // The times of files on Linux are a little behind.
		u.put("phpNow")
		sweep()
		u.has("phpNow")
		u.docker.inspectErr = errors.New("no answer")
		sweep()
		u.docker.inspectErr = nil
		u.has("phpNow")
		must(t, os.Remove(filepath.Join(u.dir, "phpNow")))
	}
}

// A version that waits for its activation runs as well, and the agent looks
// again at every tick.
func TestUploadsAreSweptRegularly(t *testing.T) {
	u := newUploads(t)
	two := commitOf(t, u.SiteManager, "two")
	waiting, err := u.launch(two)
	must(t, err)
	online := u.dir
	u.dir = u.mount(waiting, "/keelstead/tmp")
	u.put("phpKilled")
	left := filepath.Join(filepath.Dir(online), uuid.NewString())
	must(t, os.Mkdir(left, 0700))
	time.Sleep(30 * time.Millisecond)
	u.docker.started = time.Now()

	ctx, stop := context.WithCancel(t.Context())
	tick, done := make(chan time.Time), make(chan struct{})
	go func() { defer close(done); u.keepUploadsShort(ctx, tick) }()
	tick <- time.Now()
	u.has("phpKilled")
	tick <- time.Now().Add(2 * time.Hour)
	tick <- time.Now() // The round before is over.
	u.has()
	stop()
	<-done
	must(t, u.cleanVersions(t.Context())) // The other hourly clean-up takes whole folders.
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left a folder that no version has", err)
	}
	if _, err := os.Stat(online); err != nil {
		t.Fatal(err)
	}
}

// The folder of a replaced version goes with its web container, but not while
// something of that version still runs.
func TestUploadsOfAReplacedVersion(t *testing.T) {
	u := newUploads(t)
	gone := func(dir string, want bool) {
		t.Helper()
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) != want {
			t.Fatal(dir, err)
		}
	}
	u.put("phpKilled")
	first := u.dir
	s := u.deploy(commitOf(t, u.SiteManager, "two"))
	gone(first, true)
	second := u.mount(s.Active, "/keelstead/tmp")
	gone(second, false)

	// A cron run of the old version still has its folder.
	run := activity.Run{ID: uuid.NewString(), Job: uuid.NewString(), Site: s.ID, Due: time.Now(), Started: time.Now()}
	must(t, u.host.withActivity(func(a *activity.Store) error { return a.BeginRun(run) }))
	s = u.deploy(commitOf(t, u.SiteManager, "three"))
	gone(second, false)
	must(t, u.host.withActivity(func(a *activity.Store) error { return a.EndRun(run.ID, "ok", "", 0, time.Now()) }))

	// So does a worker that finishes its last work.
	labSQL(t, u.SiteManager, "INSERT INTO schedulers(environment_id,generation,argv,grace_seconds,enabled,draining) VALUES('"+s.ID+"','"+uuid.NewString()+"','[\"php\"]',10,0,1)")
	must(t, u.cleanVersions(t.Context()))
	gone(second, false)
	labSQL(t, u.SiteManager, "DELETE FROM schedulers")
	must(t, u.cleanVersions(t.Context()))
	gone(second, true)
	gone(u.mount(s.Active, "/keelstead/tmp"), false)
	// A rollback gets a new one.
	must(t, u.Rollback(t.Context(), u.domain, s.Revision))
	gone(u.mount(u.now().Active, "/keelstead/tmp"), false)
}

// Requests write, finish and vanish while the sweep goes on, on a clock that
// was set back, so that all of them look older than the container.
func TestSweepBesideAnUpload(t *testing.T) {
	u := newUploads(t)
	u.docker.started = time.Now().Add(20 * time.Minute)
	name := filepath.Join(u.dir, "phpLong")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	must(t, err)
	defer f.Close()
	ended := make(chan error, 1)
	go func() {
		var err error
		for i := 0; err == nil && i < 200; i++ {
			_, err = f.Write(make([]byte, 1000))
			short := filepath.Join(u.dir, uuid.NewString())
			err = errors.Join(err, os.Mkdir(short, 0700), os.WriteFile(filepath.Join(short, "a"), nil, 0600), os.RemoveAll(short))
		}
		ended <- err
	}()
	for rounds := 0; ; rounds++ {
		must(t, u.sweepUploads(t.Context(), time.Now()))
		select {
		case err := <-ended:
			must(t, err)
			i, err := os.Stat(name)
			if err != nil || i.Size() != 200000 || rounds == 0 {
				t.Fatal(rounds, err)
			}
			u.has("phpLong")
			return
		default:
		}
	}
}

// passLimit ends after so many questions, like a pass whose time is over.
type passLimit struct {
	context.Context
	left int
}

func (s *passLimit) Err() error {
	if s.left--; s.left < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// Many new files come before the old ones, in the folder itself and in one
// below it. Every pass looks at a part, and together they reach everything.
func TestPassesReachEveryUpload(t *testing.T) {
	u := newUploads(t)
	old, empty := []string{}, []string{}
	for i := range 40 {
		old = append(old, fmt.Sprintf("old%02d", i), fmt.Sprintf("below/deep/old%02d", i))
		empty = append(empty, fmt.Sprintf("gone%02d/x", i))
	}
	for _, name := range append(slices.Clone(old), empty...) {
		u.put(name)
	}
	time.Sleep(30 * time.Millisecond)
	before := time.Now()
	time.Sleep(30 * time.Millisecond)
	want := []string{"below", "below/deep"}
	for i := range 1500 {
		for _, name := range []string{fmt.Sprintf("new%04d", i), fmt.Sprintf("below/deep/new%04d", i)} {
			u.put(name)
			want = append(want, name)
		}
	}
	walk := &sweepWalk{}
	passes := 0
	// While files are removed, macOS can leave some out of the list of names. So
	// the whole folder is walked more than once.
	for rounds := 0; rounds < 4; passes++ {
		if passes > 60 {
			t.Fatal("no end")
		}
		if len(*walk) == 0 {
			dir, err := os.Open(u.dir)
			must(t, err)
			*walk = sweepWalk{{dir: dir}}
			rounds++
		}
		if err := walk.pass(&passLimit{t.Context(), 400}, before); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		for _, l := range *walk {
			if len(l.names) > readNames {
				t.Fatal("read", len(l.names), "names at once")
			}
		}
	}
	walk.close()
	u.has(want...)
}

// Between two passes the site can use a folder that was old.
func TestFolderUsedBetweenTwoPasses(t *testing.T) {
	for _, used := range []bool{false, true} {
		u := newUploads(t)
		u.put("work/one")
		u.put("work/two")
		time.Sleep(30 * time.Millisecond)
		before := time.Now()
		time.Sleep(30 * time.Millisecond)
		dir, err := os.Open(u.dir)
		must(t, err)
		walk := &sweepWalk{{dir: dir}}
		// Two steps for the names and the folder, two for its names and one file.
		if err := walk.pass(&passLimit{t.Context(), 4}, before); !errors.Is(err, context.DeadlineExceeded) || len(*walk) != 2 {
			t.Fatal(err, len(*walk))
		}
		want := []string{}
		if used {
			u.put("work/three")
			must(t, os.Remove(filepath.Join(u.dir, "work/three")))
			want = append(want, "work")
		}
		must(t, walk.pass(t.Context(), before))
		u.has(want...)
	}
}

// The agent remembers where it stopped until the version is gone.
func TestWalksOfVersions(t *testing.T) {
	u := newUploads(t)
	u.put("phpNow")
	u.docker.started = time.Now()
	s := u.now()
	s.Candidate = s.Active
	dir, err := os.Open(u.dir)
	must(t, err)
	walks := sweepWalks{s.Active.ID: {{dir: dir, names: []string{"gone"}}}}
	d, err := u.connect()
	must(t, err)
	must(t, sweepUsedFolder(&passLimit{t.Context(), 1 << 20}, d, s, u.dir, time.Now().Add(-time.Hour), walks))
	if len(walks) != 0 {
		t.Fatal("a finished walk stays")
	}
	dir, err = os.Open(u.dir)
	must(t, err)
	walks[s.Active.ID] = &sweepWalk{{dir: dir}}
	walks.keep([]site.Site{s})
	if len(walks) != 1 {
		t.Fatal("forgot a walk")
	}
	// A pass that ends early leaves its walk for the next one.
	short, cancel := context.WithCancel(t.Context())
	cancel()
	if err = sweepUsedFolder(short, d, s, u.dir, time.Now(), walks); !errors.Is(err, context.Canceled) || len(*walks[s.Active.ID]) != 1 {
		t.Fatal(err, walks)
	}
	// Here its version is gone.
	walks["gone"] = walks[s.Active.ID]
	delete(walks, s.Active.ID)
	must(t, u.goOnSweeping(t.Context(), time.Now(), walks))
	if err := dir.Close(); len(walks) != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatal(walks, err)
	}
}
