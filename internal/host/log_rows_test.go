// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const secretValue = "pa55 word/longer"

// logLab has a live site with both logs on, and a neighbor whose name contains
// the name of the site.
type logLab struct {
	*testing.T
	SiteManager
	site, near site.Site
	files      logFolder
	docker     *testDocker
	journal    string
}

func newLogLab(t *testing.T) *logLab {
	t.Helper()
	m, _, s := newDraftLabAt(t, 35)
	_, err := m.ChangeSettings(s.Domain, map[string]site.Setting{"KEY": {Value: secretValue, Secret: true}})
	must(t, err)
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	_, err = db.Exec("UPDATE sites SET created_at='2026-12-01 00:00:00'")
	must(t, errors.Join(err, db.Close()))
	h := &logLab{T: t, SiteManager: m, near: liveSite(t, m, "my.shop.test")}
	h.site, err = m.recorded(s.Domain)
	must(t, err)
	d, err := m.connect()
	must(t, err)
	h.docker = d.(*processDocker).testDocker
	h.files = logFolder{t, m.host.accessLogs()}
	must(t, os.MkdirAll(h.files.path, 0750))
	owner, open := logOwner, openJournal
	logOwner = func() (uint32, error) { return uint32(os.Geteuid()), nil }
	openJournal = func(_ context.Context, _, _ time.Time, newestFirst bool) (io.ReadCloser, error) {
		lines := strings.SplitAfter(h.journal, "\n")
		if newestFirst {
			slices.Reverse(lines)
		}
		return io.NopCloser(strings.NewReader(strings.Join(lines, ""))), nil
	}
	t.Cleanup(func() { logOwner, openJournal = owner, open })
	return h
}

func request(at time.Time, uri string, status int) string {
	raw, _ := json.Marshal(uri)
	return fmt.Sprintf(`{"level":"info","ts":%d.%06d,"logger":"http.log.access.x","msg":"handled request","request":{"remote_ip":"192.0.2.9","client_ip":"192.0.2.4","method":"GET","host":"shop.test","uri":%s},"duration":0.0081,"size":360,"status":%d}`+"\n",
		at.Unix(), at.Nanosecond()/1000, raw, status)
}

func console(at time.Time, uri string, status int) string {
	raw, _ := json.Marshal(uri)
	return fmt.Sprintf("%s\tINFO\thttp.log.access.x\thandled request\t"+`{"request": {"remote_ip": "192.0.2.9", "client_ip": "192.0.2.4", "method": "GET", "uri": %s}, "duration": 0.0081, "size": 360, "status": %d}`+"\n",
		at.Format("2006/01/02 15:04:05.000"), raw, status)
}

func packed(text string) string {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(text))
	_ = z.Close()
	return b.String()
}

func (h *logLab) journalLine(at time.Time, message string) {
	raw, _ := json.Marshal(message)
	h.journal += fmt.Sprintf(`{"__REALTIME_TIMESTAMP":"%d","MESSAGE":%s}`+"\n", at.UnixMicro(), raw)
}

func (h *logLab) search(source, search string, lines int, until time.Time) (management.LogRows, time.Time) {
	h.Helper()
	q := management.LogQuery{Source: source, Day: logNow.Format(time.DateOnly), Search: search, Lines: lines}
	out, before, err := h.ManagementLogSearch(h.Context(), h.site.ID, q, until, logNow)
	must(h.T, err)
	return out, before
}

func texts(rows []management.LogRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimSpace(r.Status+" "+r.Text))
	}
	return strings.Join(out, "\n")
}

func (h *logLab) export(source, format string) (string, error) {
	h.Helper()
	q := management.LogQuery{Source: source, Day: logNow.Format(time.DateOnly), Format: format}
	f, size, err := h.ManagementLogExport(h.Context(), h.site.ID, q, logNow)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, size+1))
	must(h.T, err)
	if int64(len(raw)) != size {
		h.Fatal(len(raw), size)
	}
	return string(raw), nil
}

func TestAccessRows(t *testing.T) {
	h := newLogLab(t)
	at := func(minutes int) time.Time { return logNow.Add(time.Duration(minutes-60) * time.Minute) }
	old := request(logNow.AddDate(0, 0, -1), "/yesterday", 200) + console(at(1), "/password-reset", 200) + console(at(2), "/pa55%20word%2Flonger", 404)
	h.files.add(h.site.ID, "-2026-12-27T11-05-00.000.log.gz", packed(old), 0)
	// Caddy is still packing this one. The original has every line.
	h.files.add(h.site.ID, "-2026-12-27T11-10-00.000.log", request(at(3), "/one?token=x", 200), 0)
	h.files.add(h.site.ID, "-2026-12-27T11-10-00.000.log.gz", packed("")[:5], 0)
	live := "       \n" + request(at(4), "/tab\t\x1b[31m\u202egnp", 200) + `{"level":"info","ts":` + fmt.Sprint(at(5).Unix()) + `.5,"request":{"uri` + "\n" + request(at(6), "/"+secretValue+"/x", 200) + `{"level":"info","ts":17`
	h.files.add(h.site.ID, ".log", live, 0)
	h.files.add(h.near.ID, ".log", request(at(3), "/neighbor", 200), 0)
	const tail = " · 360 B · 8.1ms"
	want := []string{"200 192.0.2.4 GET /password-reset" + tail, "404 192.0.2.4 GET /[redacted]" + tail, "200 192.0.2.4 GET /one" + tail,
		"200 192.0.2.4 GET /tab [31mgnp" + tail, "[unreadable line]", "200 192.0.2.4 GET /[redacted]/x" + tail}
	page, before := h.search(management.AccessLogs, "", 100, logNow)
	if got := texts(page.Rows); got != strings.Join(want, "\n") || !before.IsZero() || page.Status != "ok" {
		t.Fatalf("%s\n%v", got, before)
	}
	if page.Rows[0].Time != "2026-12-27T11:01:00Z" || page.Rows[0].Source != "access" || page.Sources["access"] != 14 || page.Sources["errors"] != 14 {
		t.Fatalf("%+v", page)
	}
	// Every line once, whatever the size of a page.
	for _, size := range []int{1, 2, 5} {
		var got []string
		for until := logNow; ; {
			part, next := h.search(management.AccessLogs, "", size, until)
			got = append([]string{texts(part.Rows)}, got...)
			if until = next; next.IsZero() {
				break
			}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Error(size, got)
		}
	}
	// A slow server gives a part of the day, and the next page goes on.
	limit := pageTime
	pageTime = 0
	var got []string
	for until, n := logNow, 0; ; n++ {
		part, next := h.search(management.AccessLogs, "", 100, until)
		if len(part.Rows) > 0 {
			got = append([]string{texts(part.Rows)}, got...)
		}
		if until = next; next.IsZero() || n > 20 {
			break
		}
	}
	pageTime = limit
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Error("slow:", got)
	}
	if page, _ = h.search(management.AccessLogs, "GET /ONE", 100, logNow); len(page.Rows) != 1 {
		t.Fatalf("%+v", page)
	}
	// A search must not tell whether a hidden secret is there.
	if page, _ = h.search(management.AccessLogs, "pa55", 100, logNow); len(page.Rows) != 0 {
		t.Fatalf("%+v", page)
	}
	text, err := h.export(management.AccessLogs, "text")
	must(t, err)
	if lines := strings.Split(text, "\n"); len(lines) != len(want)+1 || lines[0] != "2026-12-27 11:01:00.000 UTC Access "+want[0] {
		t.Fatal(text)
	}
	// A link in place of a file, and a file that is damaged, end the export.
	path := h.files.add(h.site.ID, "-2026-12-27T11-10-00.000.log.gz", packed(old)[:40], 0)
	must(t, os.Remove(filepath.Join(h.files.path, "keelstead-"+h.site.ID+"-2026-12-27T11-10-00.000.log")))
	if text, err = h.export(management.AccessLogs, "text"); err == nil {
		t.Fatal(text)
	}
	must(t, os.Remove(path))
	must(t, os.Symlink("/etc/hosts", path))
	if text, err = h.export(management.AccessLogs, "text"); err == nil {
		t.Fatal(text)
	}
}

func TestErrorRows(t *testing.T) {
	h := newLogLab(t)
	line := strings.Replace(request(logNow.Add(-time.Hour), "/store?key=1", 502), "handled request", `dial tcp 172.18.0.2:8080: connect: connection refused http://a/b?key=1 `+secretValue, 1)
	h.files.add("errors-"+h.site.ID, ".log", line, 0)
	page, _ := h.search(management.ErrorLogs, "", 10, logNow)
	if got := texts(page.Rows); got != "502 GET /store · dial tcp 172.18.0.2:8080: connect: connection refused http://a/b? [redacted] · 8.1ms" {
		t.Fatal(got)
	}
	if page, _ = h.search(management.AccessLogs, "", 10, logNow); len(page.Rows) != 0 {
		t.Fatalf("%+v", page)
	}
}

func TestCaddyRows(t *testing.T) {
	h := newLogLab(t)
	// The name may have belonged to another site then. The days begin with the site.
	h.journalLine(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), `{"level":"info","msg":"old line of shop.test"}`)
	at := logNow.Add(-time.Hour)
	line := func(message string) { at = at.Add(time.Minute); h.journalLine(at, message) }
	line(`{"level":"error","ts":1,"logger":"tls.obtain","msg":"will retry","error":"[shop.test] Obtain: https://acme.test/x?key=1 ` + secretValue + `","token":"never"}`)
	line(`{"level":"info","logger":"tls.obtain","msg":"certificate obtained","identifier":"SHOP.test"}`)
	line(`{"level":"info","logger":"tls","msg":"near","identifier":"my.shop.test"}`)
	line(`{"level":"info","logger":"tls","msg":"both","identifiers":["shop.test","my.shop.test"]}`)
	line(`{"level":"info","logger":"tls","msg":"a file of the other","file":"/my.shop.test.key","identifier":"shop.test"}`)
	line(`{"level":"info","logger":"tls","msg":"another name","identifier":"shop.test.example"}`)
	line(`{"level":"info","logger":"tls","msg":"another name","identifier":"myshop.test"}`)
	line(`{"level":"info","logger":"tls","msg":"many","identifier":"*.shop.test"}`)
	line(`{"level":"info","logger":"admin","msg":"none"}`)
	line(`{"level":"warn","logger":"http","msg":"by its number","server":"keelstead-` + h.site.ID + `"}`)
	line(`{"level":"warn","logger":"http","msg":"two numbers","a":"keelstead-` + h.site.ID + `","b":"` + h.near.ID + `"}`)
	line(`shop.test is no JSON`)
	h.journal += `{"__REALTIME_TIMESTAMP":"` + fmt.Sprint(at.UnixMicro()) + `","MESSAGE":[115,104]}` + "\n"
	want := "ERROR tls.obtain · will retry · [shop.test] Obtain: https://acme.test/x? [redacted]\nINFO tls.obtain · certificate obtained · SHOP.test\nWARN http · by its number"
	page, _ := h.search(management.CaddyLogs, "", 10, logNow)
	if got := texts(page.Rows); got != want || page.Sources["caddy"] != 27 {
		t.Fatal(got, page.Sources)
	}
	if page, _ = h.search(management.CaddyLogs, "", 1, logNow); len(page.Rows) != 1 || page.Rows[0].Status != "WARN" {
		t.Fatalf("%+v", page)
	}
}

func TestAllRows(t *testing.T) {
	h := newLogLab(t)
	at := func(minutes int) time.Time { return logNow.Add(time.Duration(minutes-60) * time.Minute) }
	h.docker.logLines = []engine.LogLine{{Time: at(1), Text: "booted"}, {Time: at(4), Stderr: true, Text: "late <b>"}}
	h.files.add(h.site.ID, ".log", request(at(2), "/a", 200), 0)
	h.files.add("errors-"+h.site.ID, ".log", request(at(3), "/b", 502), 0)
	h.journalLine(at(5), `{"level":"info","msg":"for shop.test"}`)
	page, _ := h.search(management.AllLogs, "", 100, logNow)
	var order []string
	for _, r := range page.Rows {
		order = append(order, r.Source)
	}
	if strings.Join(order, " ") != "application access errors application caddy" || page.Status != "ok" {
		t.Fatalf("%+v", page)
	}
	if s := page.Sources; s["application"] != 1 || s["caddy"] != 1 || s["worker"] != 0 || s["cron"] != 0 && s["cron"] != 1 {
		t.Fatal(page.Sources)
	}
	raw, err := h.export(management.AllLogs, "json")
	must(t, err)
	var rows []management.LogRow
	must(t, json.Unmarshal([]byte(raw), &rows))
	if len(rows) != 5 || rows[3].Text != "late <b>" || rows[2].Source != "Error logs" {
		t.Fatalf("%+v", rows)
	}
	if raw, err = h.export(management.WorkerLogs, "json"); err != nil || raw != "[]\n" {
		t.Fatal(raw, err)
	}
	// Half a source is no export, and nothing stays in the folder.
	h.docker.logErr = errors.New("gone")
	if _, err = h.export(management.AllLogs, "text"); err == nil {
		t.Fatal("half an export")
	}
	h.docker.logErr, h.docker.missing = nil, true
	if page, _ = h.search(management.ApplicationLogs, "", 10, logNow); page.Status != "missing" {
		t.Fatal(page.Status)
	}
	if left, _ := filepath.Glob(filepath.Join(h.host.data, "log-export-*")); len(left) != 0 {
		t.Fatal(left)
	}
	if _, _, err = h.ManagementLogSearch(t.Context(), uuid.NewString(), management.LogQuery{Source: "all", Day: "2026-12-27", Lines: 5}, logNow, logNow); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

func TestWorkerRows(t *testing.T) {
	h := newLogLab(t)
	at := logNow.Add(-time.Hour)
	h.docker.logLines = []engine.LogLine{{Time: at, Text: "not a worker"}}
	h.docker.workerLines = map[int][]engine.LogLine{1: {{Time: at.Add(2), Text: "second"}}, 2: {{Time: at.Add(1), Stderr: true, Text: "first"}}}
	r, err := h.siteReader(t.Context(), h.site.ID)
	must(t, err)
	r.workers = []site.Process{{Role: "worker", Group: "mail", Slot: 1, Replicas: 2}, {Role: "worker", Group: "mail", Slot: 2, Replicas: 2}, {Role: "scheduler"}}
	sources, status := r.sources(management.WorkerLogs)
	var got []string
	for row, err := range merged(t.Context(), sources, logWindow{since: at, until: logNow}) {
		must(t, err)
		got = append(got, row.status+" "+row.text)
	}
	if strings.Join(got, ", ") != "err mail 2 · first, out mail 1 · second" || status != "ok" || workerName(r.workers[2]) != "scheduler · " {
		t.Fatal(got, status)
	}
}

func TestExportLimit(t *testing.T) {
	e := &exportSize{out: io.Discard, n: management.MaxLogExport - 1}
	if _, err := e.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Write([]byte{1}); !errors.Is(err, agent.Refusal("export_too_large")) {
		t.Fatal(err)
	}
}

// Caddy writes, renames, packs and removes while the log is read again and
// again. Every line that was there before a read is in it once.
func TestRotatingLog(t *testing.T) {
	h := newLogLab(t)
	day := logNow.Truncate(24 * time.Hour)
	live := filepath.Join(h.files.path, "keelstead-"+h.site.ID+".log")
	written := make(chan int, 10000)
	stop := make(chan struct{})
	finished := make(chan struct{})
	defer func() { close(stop); <-finished }()
	go func() {
		defer close(finished)
		n := 0
		for round := 0; ; round++ {
			f, err := os.OpenFile(live, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0640)
			if err != nil {
				t.Error(err)
				return
			}
			for range 40 {
				_, _ = f.WriteString(request(day.Add(time.Duration(n)*time.Millisecond), fmt.Sprintf("/n%d", n), 200))
				n++
				written <- n
			}
			f.Close()
			full := strings.TrimSuffix(live, ".log") + fmt.Sprintf("-2026-12-27T%06d.log", round)
			_ = os.Rename(live, full)
			text, _ := os.ReadFile(full)
			_ = os.WriteFile(full+".gz", []byte(packed(string(text))), 0640)
			_ = os.Remove(full)
			select {
			case <-stop:
				return
			default:
				time.Sleep(30 * time.Millisecond)
			}
		}
	}()
	for range 40 {
		least := 0
		for len(written) > 0 {
			least = <-written
		}
		text, err := h.export(management.AccessLogs, "text")
		must(t, err)
		lines := strings.Split(strings.TrimSpace(text), "\n")
		if text == "" {
			lines = nil
		}
		if len(lines) < least {
			t.Fatal("lost lines:", len(lines), least)
		}
		for i, l := range lines {
			if !strings.Contains(l, fmt.Sprintf(" /n%d ", i)) {
				t.Fatal(i, l)
			}
		}
	}
}
