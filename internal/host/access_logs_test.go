// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

var logNow = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

// logLines writes one line for each age in days, as Caddy does.
func logLines(format string, ages ...int) string {
	var b strings.Builder
	for _, age := range ages {
		at := logNow.AddDate(0, 0, -age)
		if format == "json" {
			fmt.Fprintf(&b, `{"level":"info","ts":%d.0471,"logger":"http.log.access","request":{"remote_ip":"192.0.2.%d","uri":"/x\"ts\":1"},"status":200}`+"\n", at.Unix(), age)
		} else {
			fmt.Fprintf(&b, "%s.047\tinfo\thttp.log.access\thandled request\t{\"request\": {\"remote_ip\": \"192.0.2.%d\"}}\n", at.Format("2006/01/02 15:04:05"), age)
		}
	}
	return b.String()
}

type logFolder struct {
	*testing.T
	path string
}

func (f logFolder) add(id, part, text string, age int) string {
	f.Helper()
	path := filepath.Join(f.path, "keelstead-"+id+part)
	must(f.T, os.WriteFile(path, []byte(text), 0640))
	at := logNow.AddDate(0, 0, -age)
	must(f.T, os.Chtimes(path, at, at))
	return path
}

func (f logFolder) names() []string {
	f.Helper()
	list, err := os.ReadDir(f.path)
	must(f.T, err)
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	return out
}

func (f logFolder) open() *logCleaner {
	f.Helper()
	c, err := openAccessLogs(f.path, uint32(os.Geteuid()), logNow)
	must(f.T, err)
	f.Cleanup(func() { c.dir.Close() })
	return c
}

func TestAccessLogNames(t *testing.T) {
	id := uuid.NewString()
	for name, want := range map[string]bool{
		filepath.Base(routing.AccessLog(id)):                       true,
		"keelstead-" + id + "-2026-12-27T10-00-00.000.log":         true,
		"keelstead-" + id + "-2026-12-27T10-00-00.000.log.gz":      true,
		"keelstead-" + id + "-2026-12-27T10-00-00.000-size.log.gz": true,
		"access.log":                    false,
		"keelstead-notes.log":           false,
		"keelstead-" + id + ".log.old":  false,
		"x-keelstead-" + id + ".log":    false,
		"keelstead-" + id + "/../x.log": false,
		"keelstead-" + id + "-a b.log":  false,
		"keelstead-" + id + ".log\n":    false,
	} {
		if accessLogName.MatchString(name) != want {
			t.Errorf("%q", name)
		}
	}
}

func TestRemoveOldLogs(t *testing.T) {
	f := logFolder{t, t.TempDir()}
	on, off, gone := uuid.NewString(), uuid.NewString(), uuid.NewString()
	const full = "-2026-12-01T10-00-00.000.log"
	f.add(on, ".log", "x", 90) // Caddy has it open, however old it is.
	f.add(on, full, "x", 8)
	f.add(on, "-2026-12-02T10-00-00.000.log.gz", "x", 6)
	f.add(off, ".log", "x", 6)
	f.add(off, full, "x", 8)
	f.add(gone, ".log", "x", 0)
	f.add(gone, full, "x", 0)
	must(t, os.WriteFile(filepath.Join(f.path, "access.log"), nil, 0640))
	outside := filepath.Join(t.TempDir(), "outside")
	must(t, os.WriteFile(outside, []byte("keep"), 0600))
	must(t, os.Symlink(outside, filepath.Join(f.path, "keelstead-"+uuid.NewString()+".log")))
	sites := []inventory.SiteLogs{{SiteID: on, Days: 7, Writing: true}, {SiteID: off, Days: 7}}
	c := f.open()
	must(t, c.removeOld(sites))
	want := []string{"access.log", "keelstead-" + on + ".log", "keelstead-" + on + "-2026-12-02T10-00-00.000.log.gz", "keelstead-" + off + ".log"}
	slices.Sort(want)
	if got := f.names(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if raw, err := os.ReadFile(outside); err != nil || string(raw) != "keep" {
		t.Fatal("followed a link", err)
	}
	c.now = logNow.AddDate(0, 0, 2)
	must(t, c.removeOld(sites))
	if got := f.names(); len(got) != 2 {
		t.Fatal(got)
	}
	must(t, c.removeSite(on))
	if got := f.names(); len(got) != 1 || got[0] != "access.log" {
		t.Fatal(got)
	}
}

// The access log and the error log of a site have their own days, and each can
// be off while the other one is written.
func TestRemoveOldErrorLogs(t *testing.T) {
	f := logFolder{t, t.TempDir()}
	id := uuid.NewString()
	const full = "-2026-12-01T10-00-00.000.log.gz"
	f.add(id, ".log", "x", 5)
	f.add(id, full, "x", 5)
	f.add("errors-"+id, ".log", "x", 90)
	f.add("errors-"+id, full, "x", 5)
	c := f.open()
	must(t, c.removeOld([]inventory.SiteLogs{{SiteID: id, Days: 3}, {SiteID: id, Errors: true, Days: 7, Writing: true}}))
	if got := f.names(); !slices.Equal(got, []string{"keelstead-errors-" + id + full, "keelstead-errors-" + id + ".log"}) {
		t.Fatal(got)
	}
	must(t, c.removeOld([]inventory.SiteLogs{{SiteID: id, Days: 3}}))
	if got := f.names(); len(got) != 0 {
		t.Fatal(got)
	}
	f.add("errors-"+id, full, "x", 0)
	must(t, c.removeSite(id))
	if got := f.names(); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestBlankOldLines(t *testing.T) {
	for _, format := range []string{"json", "console"} {
		t.Run(format, func(t *testing.T) {
			f := logFolder{t, t.TempDir()}
			s := inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7, Writing: true}
			old, young := logLines(format, 30, 20, 8), logLines(format, 6, 1, 0)
			path := f.add(s.SiteID, ".log", "no time\n"+old+young, 0)
			// Caddy keeps its place in the file while old lines go.
			caddy, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
			must(t, err)
			defer caddy.Close()
			c := f.open()
			must(t, c.blankOld(s))
			_, err = caddy.WriteString(logLines(format, 0))
			must(t, err)
			raw, err := os.ReadFile(path)
			must(t, err)
			want := strings.Repeat(" ", len("no time\n"+old)-1) + "\n" + young + logLines(format, 0)
			if string(raw) != want {
				t.Fatalf("%q", raw)
			}
			// The next run starts after what is already blank.
			must(t, c.blankOld(s))
			c.now = logNow.AddDate(0, 0, 2)
			must(t, c.blankOld(s))
			if raw, err = os.ReadFile(path); err != nil || strings.Contains(string(raw), "192.0.2.6\"") || !strings.HasSuffix(string(raw), logLines(format, 1, 0, 0)) {
				t.Fatalf("%q", raw)
			}
			c.now = logNow.AddDate(1, 0, 0)
			must(t, c.blankOld(s))
			if raw, err = os.ReadFile(path); err != nil || strings.TrimSpace(string(raw)) != "" {
				t.Fatalf("%q", raw)
			}
			must(t, c.blankOld(s))
		})
	}
}

// Whatever part of the file was overwritten when the agent ended, the next run
// removes the rest and keeps every newer line.
func TestBlankStops(t *testing.T) {
	old, young := logLines("json", 30, 20, 8), logLines("json", 1, 0)
	for cut := range len(old) {
		f := logFolder{t, t.TempDir()}
		s := inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7, Writing: true}
		half := old[:cut] + strings.Repeat(" ", len(old)-1-cut) + "\n"
		path := f.add(s.SiteID, ".log", half+young, 0)
		c := f.open()
		must(t, c.blankOld(s))
		raw, err := os.ReadFile(path)
		must(t, err)
		left, kept := strings.CutSuffix(string(raw), young)
		if !kept || len(left) != len(old) || strings.Contains(left, "192.0.2") || strings.Contains(left, "status") {
			t.Fatalf("%d: %q", cut, raw)
		}
	}
}

func TestBlankLongLines(t *testing.T) {
	f := logFolder{t, t.TempDir()}
	s := inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7}
	long := func(age int) string {
		return strings.Replace(logLines("json", age), "/x", "/"+strings.Repeat("x", 300<<10), 1)
	}
	path := f.add(s.SiteID, ".log", long(20)+long(8)+long(1)+`{"level":"info","ts":1`, 3)
	must(t, f.open().blankOld(s))
	raw, err := os.ReadFile(path)
	must(t, err)
	if string(raw) != strings.Repeat(" ", len(long(20)+long(8))-1)+"\n"+long(1)+`{"level":"info","ts":1` {
		t.Fatal("wrong lines")
	}
	// The log is off, so the time of its last line decides when it goes.
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(logNow.AddDate(0, 0, -3)) {
		t.Fatal(info.ModTime(), err)
	}
}

// Caddy's user can put anything into its folder.
func TestBlankRefusals(t *testing.T) {
	f := logFolder{t, t.TempDir()}
	text := logLines("json", 30)
	outside := filepath.Join(t.TempDir(), "outside")
	must(t, os.WriteFile(outside, []byte(text), 0600))
	c := f.open()
	for name, plant := range map[string]func(string) error{
		"link":      func(p string) error { return os.Symlink(outside, p) },
		"hard link": func(p string) error { return os.Link(outside, p) },
		"folder":    func(p string) error { return os.Mkdir(p, 0755) },
	} {
		s := inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7, Writing: true}
		must(t, plant(filepath.Join(f.path, "keelstead-"+s.SiteID+".log")))
		if c.blankOld(s) == nil {
			t.Error("accepted a", name)
		}
	}
	s := inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7, Writing: true}
	path := f.add(s.SiteID, ".log", text, 0)
	c.owner++
	if c.blankOld(s) == nil {
		t.Error("accepted another owner")
	}
	for _, p := range []string{outside, path} {
		if raw, err := os.ReadFile(p); err != nil || string(raw) != text {
			t.Error("changed", p, err)
		}
	}
	must(t, c.blankOld(inventory.SiteLogs{SiteID: uuid.NewString(), Days: 7}))
}

func TestCleanAccessLogs(t *testing.T) {
	m, lab, s := newRouteLab(t)
	owner := uint32(os.Geteuid())
	must(t, m.cleanAccessLogs(t.Context(), owner, logNow)) // There is no folder yet.
	f := logFolder{t, m.host.accessLogs()}
	must(t, os.MkdirAll(f.path, 0755))
	path := f.add(s.ID, ".log", logLines("json", 30, 1), 0)
	stranger := uuid.NewString()
	f.add(stranger, ".log", "x", 0)

	// An open change may have turned on a log that no record names.
	lab.stop = "after install"
	if _, err := lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing", route: &site.Route{Rules: site.NewRouting(false)}}); err == nil {
		t.Fatal("missed the stop")
	}
	if m.cleanAccessLogs(t.Context(), owner, logNow) == nil || len(f.names()) != 2 {
		t.Fatal("cleaned beside an open change", f.names())
	}
	lab.stop = ""
	must(t, m.Reconcile(t.Context()))
	must(t, m.cleanAccessLogs(t.Context(), owner, logNow))
	raw, err := os.ReadFile(path)
	must(t, err)
	if got := f.names(); len(got) != 1 || strings.Contains(string(raw), "192.0.2.30") || !strings.Contains(string(raw), "192.0.2.1\"") {
		t.Fatalf("%v %q", got, raw)
	}

	// Turned off, the log stays as long as was promised, and then goes.
	_, err = lab.apply(t, m, s.Domain, routeEdit{operation: "site.routing"})
	must(t, err)
	at := logNow.AddDate(0, 0, -1)
	must(t, os.Chtimes(path, at, at))
	must(t, m.cleanAccessLogs(t.Context(), owner, logNow.AddDate(0, 0, 12)))
	if len(f.names()) != 1 {
		t.Fatal("too early")
	}
	must(t, m.cleanAccessLogs(t.Context(), owner, logNow.AddDate(0, 0, 14)))
	if len(f.names()) != 0 {
		t.Fatal("still there")
	}

	f.add(s.ID, ".log", "x", 0)
	f.add(s.ID, "-2026-12-01T10-00-00.000.log.gz", "x", 0)
	f.add(stranger, ".log", "x", 0)
	must(t, m.host.forgetAccessLogs(s.ID))
	if got := f.names(); len(got) != 1 || !strings.Contains(got[0], stranger) {
		t.Fatal(got)
	}
}
