// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const day = 24 * time.Hour

// scheduleLab has a site with a schedule and lets a test place backups of any
// age beside it.
type scheduleLab struct {
	*testing.T
	SiteManager
	s   site.Site
	row inventory.BackupSchedule
	raw []byte
	r   Receipt
	now time.Time
}

func scheduled(t *testing.T, calendar string, keep int) *scheduleLab {
	t.Helper()
	m, _ := newServer(t)
	s, err := m.Create(site.Spec{Domain: "shop.test", Type: "static", Health: "/"})
	must(t, err)
	_, stop := labAgent(t, m)
	stop()
	return scheduledOn(t, m, s, s.ID, calendar, keep)
}

func scheduledOn(t *testing.T, m SiteManager, s site.Site, scope, calendar string, keep int) *scheduleLab {
	t.Helper()
	before := scheduleDir
	t.Cleanup(func() { scheduleDir = before })
	scheduleDir = t.TempDir()
	l := &scheduleLab{T: t, SiteManager: m, s: s, now: time.Now().UTC()}
	domain := s.Domain
	if scope == "host" {
		domain = ""
	}
	var err error
	l.r, err = m.Backup(t.Context(), domain, "test")
	must(t, err)
	l.raw = read(t, filepath.Join(m.host.backups(), l.r.ID, backup.Archive))
	must(t, os.RemoveAll(filepath.Join(m.host.backups(), l.r.ID)))
	must(t, os.RemoveAll(m.host.attempts()))
	l.units(calendar)
	l.save(calendar, keep)
	return l
}

func (l *scheduleLab) units(calendar string) {
	l.Helper()
	target := timerFor(l.s.ServerID, rowSite(l.r.Scope))
	must(l.T, os.WriteFile(target.path(".timer"), timerFile(calendar), 0644))
	must(l.T, os.WriteFile(target.path(".service"), serviceFile(l.s.ServerID, l.r.Scope, false), 0644))
	wants := filepath.Join(scheduleDir, "timers.target.wants")
	must(l.T, os.MkdirAll(wants, 0755))
	if err := os.Symlink(target.path(".timer"), filepath.Join(wants, target.name(".timer"))); !os.IsExist(err) {
		must(l.T, err)
	}
}

func (l *scheduleLab) save(calendar string, keep int) {
	l.Helper()
	kind := map[bool]string{true: "daily"}[len(calendar) == 5]
	if calendar[0] == '*' {
		kind = "hourly"
	} else if len(calendar) > 5 {
		kind = "weekly"
	}
	must(l.T, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) (err error) {
		l.row, err = db.SaveBackupSchedule(rowSite(l.r.Scope), kind, keep, "")
		return
	}))
}

// put adds a backup of this schedule. change can make it another one.
func (l *scheduleLab) put(age time.Duration, change ...func(*Receipt)) string {
	l.Helper()
	r := l.r
	r.ID, r.Completed, r.Schedule = uuid.NewString(), l.now.Add(-age), l.row.ID
	for _, f := range change {
		f(&r)
	}
	dir := filepath.Join(l.host.backups(), r.ID)
	must(l.T, os.Mkdir(dir, 0700))
	must(l.T, os.WriteFile(filepath.Join(dir, backup.Archive), l.raw, 0600))
	data, _ := json.Marshal(r)
	must(l.T, os.WriteFile(filepath.Join(dir, "receipt.json"), data, 0600))
	return r.ID
}

func (l *scheduleLab) daily(from, to int) (ids []string) {
	l.Helper()
	for n := from; n <= to; n++ {
		ids = append(ids, l.put(time.Duration(n)*day))
	}
	return
}

func (l *scheduleLab) left() map[string]bool {
	l.Helper()
	entries, err := os.ReadDir(l.host.backups())
	must(l.T, err)
	out := map[string]bool{}
	for _, e := range entries {
		out[e.Name()] = true
	}
	return out
}

// run deletes what is due and compares it with the names that must go.
func (l *scheduleLab) run(gone ...string) error {
	l.Helper()
	before := l.left()
	done, err := l.retain(l.Context(), l.s.ServerID, l.r.Scope, l.now)
	after := l.left()
	var removed, told []string
	for id := range before {
		if !after[id] {
			removed = append(removed, id)
		}
	}
	for _, r := range done {
		told = append(told, r.ID)
	}
	for _, list := range [][]string{removed, told, gone} {
		slices.Sort(list)
	}
	if !slices.Equal(removed, gone) {
		for id := range maps.Keys(before) {
			if slices.Contains(removed, id) != slices.Contains(gone, id) {
				l.Errorf("%s: deleted %t", id, slices.Contains(removed, id))
			}
		}
	}
	if !slices.Equal(removed, told) {
		l.Error("deleted", len(removed), "and reported", len(told))
	}
	return err
}

func (l *scheduleLab) damage(id string) {
	l.Helper()
	path := filepath.Join(l.host.backups(), id, backup.Archive)
	data := bytes.Clone(read(l.T, path))
	data[len(data)/2] ^= 1
	must(l.T, os.WriteFile(path, data, 0600))
}

// deletions are the entries in the log of the dashboard.
func (l *scheduleLab) deletions() (ids []string) {
	l.Helper()
	a, err := agent.OpenAdmin(filepath.Join(l.host.data, "queue.db"))
	must(l.T, err)
	defer a.Close()
	var out bytes.Buffer
	must(l.T, a.Export(l.Context(), &out))
	for line := range strings.Lines(out.String()) {
		var row struct{ Event, Actor, Target, Backup, RequestID, Outcome string }
		must(l.T, json.Unmarshal([]byte(line), &row))
		if row.Event != "backup.deleted" {
			continue
		}
		if row.Actor != "local-root" || row.RequestID != "" || row.Outcome != "success" || row.Target != l.s.ID && row.Target != l.s.ServerID {
			l.Error(line)
		}
		ids = append(ids, row.Backup)
	}
	return
}

func TestScheduleDeletesItsOld(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	l.daily(0, 6)
	old := l.daily(7, 9)
	must(t, l.run(old...))
	got := l.deletions()
	slices.Sort(got)
	if !slices.Equal(got, old) {
		t.Error("the activity list has", got)
	}
	must(t, l.run())
}

// Every rule of what a schedule may never delete.
func TestScheduleNeverDeletes(t *testing.T) {
	alter := func(f func(*Receipt)) func(*testing.T) {
		return func(t *testing.T) {
			l := scheduled(t, "02:00", 7)
			l.daily(0, 6)
			for n := range 4 {
				l.put(time.Duration(20+n)*day, f)
			}
			must(t, l.run(l.put(8*day)))
		}
	}
	t.Run("one made by hand", alter(func(r *Receipt) { r.Schedule = "" }))
	t.Run("one of an earlier schedule", alter(func(r *Receipt) { r.Schedule = uuid.NewString() }))
	t.Run("one of another server", alter(func(r *Receipt) { r.ServerID = uuid.NewString() }))
	t.Run("the newest two", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.put(400 * day)
		l.put(401 * day)
		must(t, l.run())
		// Newer ones by hand do not count.
		l.put(day, func(r *Receipt) { r.Schedule = "" })
		l.put(2*day, func(r *Receipt) { r.Schedule = "" })
		must(t, l.run())
	})
	for name, damaged := range map[string]int{"newest": 0, "second": 1} {
		t.Run("anything while the "+name+" is damaged", func(t *testing.T) {
			l := scheduled(t, "02:00", 7)
			ids := l.daily(0, 7)
			l.damage(ids[damaged])
			if l.run() == nil {
				t.Fatal("no error")
			}
			_, checks, err := l.backupResults()
			must(t, err)
			if checks[ids[damaged]] != "failed" {
				t.Error("the page does not say that the check failed")
			}
			// It is known now, so the next two good ones stay instead.
			must(t, l.run(ids[7]))
		})
	}
	t.Run("the next two after damaged ones", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		ids := l.daily(0, 12)
		for _, id := range ids[:9] {
			l.damage(id)
			_, _ = l.CheckBackup(id)
		}
		// 9 and 10 are far over the period, and nothing else is good.
		must(t, l.run(append(slices.Clone(ids[7:9]), ids[11:]...)...))
	})
	t.Run("one that is cut short", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		ids := l.daily(0, 7)
		must(t, os.Truncate(filepath.Join(l.host.backups(), ids[0], backup.Archive), 5))
		if l.run() == nil {
			t.Fatal("no error")
		}
	})
	t.Run("one in use", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 6)
		old := l.daily(7, 9)
		f, err := lock(filepath.Join(l.host.backups(), old[1]))
		must(t, err)
		must(t, l.run(old[0], old[2]))
		must(t, f.Close())
		must(t, l.run(old[1]))
	})
	t.Run("a folder with another file", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 6)
		old := l.daily(7, 9)
		must(t, os.WriteFile(filepath.Join(l.host.backups(), old[1], "notes.txt"), nil, 0600))
		if l.run(old[0], old[2]) == nil {
			t.Fatal("not told")
		}
	})
	t.Run("with Manual", func(t *testing.T) {
		l := scheduled(t, "02:00", 0)
		l.daily(0, 100)
		must(t, l.run())
	})
	t.Run("without a schedule", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 9)
		must(t, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RemoveBackupSchedule(l.s.ID) }))
		must(t, l.run())
	})
	t.Run("while it is turned off", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 9)
		must(t, os.RemoveAll(filepath.Join(scheduleDir, "timers.target.wants")))
		must(t, l.run())
	})
	t.Run("with another timer than the inventory says", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 9)
		l.units("*:00")
		if l.run() == nil {
			t.Fatal("not told")
		}
	})
	t.Run("without an entry in the activity list", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.daily(0, 9)
		must(t, os.Chmod(filepath.Join(l.host.data, "queue.db"), 0000))
		if l.run() == nil {
			t.Fatal("not told")
		}
	})
}

// The clock of the server is wrong at times.
func TestScheduleClock(t *testing.T) {
	t.Run("a year ahead", func(t *testing.T) {
		l := scheduled(t, "02:00", 30)
		ids := l.daily(1, 30)
		l.now = l.now.Add(365 * day)
		l.put(0)
		// Each run still replaces one. Without this rule all but two were gone.
		must(t, l.run(ids[29]))
	})
	t.Run("back", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		// These come from the time ahead. They are not old and not the newest.
		l.daily(-9, -1)
		l.put(0)
		old := l.put(8 * day)
		must(t, l.run())
		l.daily(1, 6)
		must(t, l.run(old))
	})
	t.Run("a long pause", func(t *testing.T) {
		l := scheduled(t, "02:00", 7)
		l.put(0)
		ids := l.daily(60, 66)
		must(t, l.run(ids[6]))
	})
}

// Saving can start one more run on the same day, and none of them is old.
func TestScheduleKeepsYoung(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	for n := range 20 {
		l.put(time.Duration(n) * time.Hour)
	}
	must(t, l.run())
}

// A run of the whole server that fails saves the sites one by one. They belong
// to the schedule, and each site keeps its own newest two.
func TestScheduleFallbacks(t *testing.T) {
	m, _ := newServer(t)
	s, err := m.Create(site.Spec{Domain: "shop.test", Type: "static", Health: "/"})
	must(t, err)
	l := scheduledOn(t, m, s, "host", "02:00", 7)
	at := func(age time.Duration, scope string) string {
		return l.put(age, func(r *Receipt) { r.Scope = scope })
	}
	other := uuid.NewString()
	at(40*day, s.ID)
	at(41*day, s.ID)
	var due []string
	for n := range 9 {
		id := at(time.Duration(30+n)*day, other)
		if n >= 7 {
			due = append(due, id)
		}
	}
	// Nothing goes before the server itself has two.
	l.put(0)
	must(t, l.run())
	l.put(day)
	must(t, l.run(due...))
}

func TestScheduledReceipt(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	ctx := t.Context()
	r, err := l.ScheduledBackup(ctx, l.s.ServerID, l.s.ID, "test")
	must(t, err)
	saved, err := l.readReceipt(r.ID)
	must(t, err)
	if r.Schedule != l.row.ID || saved.Schedule != l.row.ID {
		t.Error("the backup does not name its schedule", r, saved)
	}
	hand, err := l.Backup(ctx, l.s.Domain, "test")
	must(t, err)
	server, err := l.ScheduledBackup(ctx, l.s.ServerID, "host", "test")
	must(t, err)
	if hand.Schedule != "" || server.Schedule != "" {
		t.Error("another backup got the name of this schedule")
	}
	// A server from before schema 35 makes the same receipts as before.
	old, _ := backupFixture(t)
	s, err := old.Create(site.Spec{Domain: "old.test", Type: "static", Health: "/"})
	must(t, err)
	r, err = old.ScheduledBackup(ctx, s.ServerID, s.ID, "test")
	must(t, err)
	releasedReceipt(t, old, r.ID)
}

func TestHourlyKeeps(t *testing.T) {
	for _, hour := range []int{0, 5, 23} {
		l := scheduled(t, "*:00", 7)
		l.now = time.Date(2026, 12, 20, hour, 3, 0, 0, time.UTC)
		var gone []string
		last := map[string]bool{}
		// 20 days without a single deletion.
		for n := range 20 * 24 {
			at := l.now.Add(-time.Duration(n) * time.Hour)
			key := at.Format(time.DateOnly)
			id := l.put(time.Duration(n) * time.Hour)
			if n >= 24 && (last[key] || l.now.Sub(at) >= 7*day-time.Hour) {
				gone = append(gone, id)
			}
			last[key] = true
		}
		must(t, l.run(gone...))
		if n := len(l.left()); n > 24+7-1 || n < 24+7-2 {
			t.Error(hour, "keeps", n)
		}
		must(t, l.run())
	}
	t.Run("damaged last of the day", func(t *testing.T) {
		l := scheduled(t, "*:00", 7)
		l.now = time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
		for n := range 24 {
			l.put(time.Duration(n) * time.Hour)
		}
		bad, good, other := l.put(24*time.Hour), l.put(25*time.Hour), l.put(26*time.Hour)
		l.damage(bad)
		_, _ = l.CheckBackup(bad)
		must(t, l.run(bad, other))
		_ = good
	})
}

func TestWeeklyKeeps(t *testing.T) {
	l := scheduled(t, "Mon 02:00", 30)
	for n := range 5 {
		l.put(time.Duration(n) * 7 * day)
	}
	must(t, l.run(l.put(35*day), l.put(42*day)))
}

// A deleted site still needs the backups that prove its data is saved.
func TestSchedulePins(t *testing.T) {
	x, key := purgeLabAt(t, inventory.NewestVersion)
	m := x.manager
	gone := retiredStatic(t, x)
	keep, _, _ := openBackup(t, m, key, "")
	l := scheduledOn(t, m, gone, "host", "02:00", 7)
	// Three weeks later. A real backup only gets the mark of the schedule,
	// because the proof names its time and its checksum.
	l.now = l.now.Add(21 * day)
	mark := func(id string) {
		t.Helper()
		path := filepath.Join(m.host.backups(), id, "receipt.json")
		var r Receipt
		must(t, json.Unmarshal(read(t, path), &r))
		r.Schedule = l.row.ID
		data, _ := json.Marshal(r)
		must(t, os.WriteFile(path, data, 0600))
	}
	l.daily(0, 6)
	mark(keep.ID)
	old := l.put(23 * day)
	must(t, l.run(old))

	// Now its removal begins with this backup as proof, and stops halfway.
	newer, _, _ := openBackup(t, m, key, "")
	check, err := x.check(t.Context(), gone.ID, keep.ID)
	must(t, err)
	x.checkpoint = func(at string) error {
		if strings.HasPrefix(at, "after ") {
			return errors.New("power off")
		}
		return nil
	}
	if _, err = x.confirm(t.Context(), gone.ID, check.Token, approvePurge); err == nil {
		t.Fatal("no interruption")
	}
	mark(newer.ID)
	must(t, l.run())
	x.checkpoint = nil
	check, err = x.check(t.Context(), gone.ID, keep.ID)
	must(t, err)
	_, err = x.confirm(t.Context(), gone.ID, check.Token, approvePurge)
	must(t, err)
	// The one that proves a finished removal stays as well.
	must(t, l.run(newer.ID))
}

// Something else happens between the check and the deletion.
func TestScheduleChangedMeanwhile(t *testing.T) {
	for name, change := range map[string]func(*scheduleLab, []string){
		"longer period": func(l *scheduleLab, _ []string) { l.save("02:00", 90) },
		"removed": func(l *scheduleLab, _ []string) {
			must(l.T, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RemoveBackupSchedule(l.s.ID) }))
		},
		"newest is gone":    func(l *scheduleLab, ids []string) { must(l.T, os.RemoveAll(filepath.Join(l.host.backups(), ids[0]))) },
		"newest is changed": func(l *scheduleLab, ids []string) { l.damage(ids[0]) },
		"receipt changed": func(l *scheduleLab, ids []string) {
			path := filepath.Join(l.host.backups(), ids[1], "receipt.json")
			must(l.T, os.WriteFile(path, bytes.Replace(read(l.T, path), []byte(l.r.SHA256), []byte(strings.Repeat("a", 64)), 1), 0600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := scheduled(t, "02:00", 7)
			ids := l.daily(0, 9)
			ctx := context.WithValue(t.Context(), retentionProbe{}, func(at string) error {
				if at == "checked" {
					change(l, ids)
				}
				return nil
			})
			_, _ = l.retain(ctx, l.s.ServerID, l.r.Scope, l.now)
			left := l.left()
			for _, id := range ids[2:] {
				if !left[id] {
					t.Error("deleted", id)
				}
			}
		})
	}
}

// The power goes off at any point. Nothing stays half deleted, and each
// deletion has one entry in the activity list.
// A deletion that was cut off ends at the next run, also when this schedule
// keeps everything now or is another one.
func TestScheduleEndsCutDeletion(t *testing.T) {
	stop := func(at string) context.Context {
		return context.WithValue(t.Context(), retentionProbe{}, func(now string) error {
			if now == at {
				return errPowerOff
			}
			return nil
		})
	}
	for name, change := range map[string]func(*scheduleLab){
		"manual": func(l *scheduleLab) { l.save("02:00", 0) },
		"new row": func(l *scheduleLab) {
			must(t, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RemoveBackupSchedule(l.s.ID) }))
			l.save("02:00", 0)
		},
		"no row": func(l *scheduleLab) {
			must(t, l.withInventory(true, func(db *inventory.Store, _ inventory.Server) error { return db.RemoveBackupSchedule(l.s.ID) }))
		},
		"too few": func(l *scheduleLab) {
			for id := range l.left() {
				if !strings.HasPrefix(id, pruning) {
					must(t, os.RemoveAll(filepath.Join(l.host.backups(), id)))
				}
			}
		},
	} {
		for _, at := range []string{"moved", "no receipt"} {
			t.Run(name+" "+at, func(t *testing.T) {
				l := scheduled(t, "02:00", 7)
				l.daily(0, 6)
				old := l.daily(7, 7)
				if _, err := l.retain(stop(at), l.s.ServerID, l.r.Scope, l.now); !errors.Is(err, errPowerOff) {
					t.Fatal(err)
				}
				change(l)
				gone, err := l.retain(t.Context(), l.s.ServerID, l.r.Scope, l.now)
				if err != nil || len(gone) != 0 {
					t.Fatal(gone, err)
				}
				for id := range l.left() {
					if strings.HasPrefix(id, pruning) {
						t.Error("still there:", id)
					}
				}
				if got := l.deletions(); !slices.Equal(got, old) {
					t.Errorf("entries %q, deleted %q", got, old)
				}
			})
		}
	}
}

// Other changes get their turn between two parts of a long deletion.
func TestScheduleDeletesInParts(t *testing.T) {
	l := scheduled(t, "02:00", 7)
	l.daily(0, 6)
	old := l.daily(7, 6+2*removalPart+3)
	parts := 0
	ctx := context.WithValue(t.Context(), retentionProbe{}, func(now string) error {
		if now == "part" {
			parts++
			// It is free now.
			return l.withInventory(true, func(*inventory.Store, inventory.Server) error { return nil })
		}
		return nil
	})
	gone, err := l.retain(ctx, l.s.ServerID, l.r.Scope, l.now)
	if err != nil || len(gone) != len(old) || parts != 2 || len(l.left()) != 7 {
		t.Fatal(len(gone), parts, len(l.left()), err)
	}
	if gone[0].ID != old[len(old)-1] {
		t.Error("the oldest was not the first")
	}
}

func TestScheduleCutWhileDeleting(t *testing.T) {
	child := os.Getenv("KS_RETAIN_CHILD")
	for _, at := range []string{"moved", "recorded", "no archive", "no receipt", "done"} {
		stop := context.WithValue(t.Context(), retentionProbe{}, func(now string) error {
			if now == at && child != "" {
				killCrashChild()
			} else if now == at {
				return errPowerOff
			}
			return nil
		})
		if child != "" {
			if at == os.Getenv("KS_POINT") {
				scheduleDir = os.Getenv("KS_UNITS")
				m := SiteManager{host: layout{child + "/etc", child + "/state", child + "/log", child + "/run", child + "/srv/sites"}, supported: func() error { return nil }}
				_, err := m.retain(stop, os.Getenv("KS_SERVER"), os.Getenv("KS_SCOPE"), time.Now())
				t.Fatal("not killed", err)
			}
			continue
		}
		t.Run(at+" killed", func(t *testing.T) {
			l := scheduled(t, "02:00", 7)
			l.daily(0, 6)
			old := l.daily(7, 9)
			c := exec.Command(os.Args[0], "-test.run=^TestScheduleCutWhileDeleting$")
			c.Env = append(os.Environ(), "KS_RETAIN_CHILD="+filepath.Dir(l.host.data), "KS_POINT="+at, "KS_UNITS="+scheduleDir, "KS_SERVER="+l.s.ServerID, "KS_SCOPE="+l.r.Scope)
			out, err := c.CombinedOutput()
			if err == nil || c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("%v %s", err, out)
			}
			if _, err := l.retain(t.Context(), l.s.ServerID, l.r.Scope, l.now); err != nil {
				t.Fatal(err)
			}
			got := l.deletions()
			slices.Sort(got)
			slices.Sort(old)
			if n := len(l.left()); n != 7 || !slices.Equal(got, old) {
				t.Errorf("%d stay, entries %q, deleted %q", n, got, old)
			}
		})
		t.Run(at, func(t *testing.T) {
			l := scheduled(t, "02:00", 7)
			l.daily(0, 6)
			old := l.daily(7, 9)
			if _, err := l.retain(stop, l.s.ServerID, l.r.Scope, l.now); !errors.Is(err, errPowerOff) {
				t.Fatal(err)
			}
			if _, err := l.retain(t.Context(), l.s.ServerID, l.r.Scope, l.now); err != nil {
				t.Fatal(err)
			}
			if n := len(l.left()); n != 7 {
				t.Error(n, "entries stay:", l.left())
			}
			got := l.deletions()
			slices.Sort(got)
			slices.Sort(old)
			if !slices.Equal(got, old) {
				t.Errorf("entries %q, deleted %q", got, old)
			}
		})
	}
}

var errPowerOff = errors.New("power off")
