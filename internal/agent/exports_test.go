// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

// exportFixture keeps its files like the real host. Everything about who may
// read them is real.
type exportFixture struct {
	*actionFixture
	dir     string
	content []byte
	result  Result
	// Called while the copy is being made.
	during func()
	runs   int
}

func (f *exportFixture) OpenExport(id string) (*os.File, error) {
	return os.Open(filepath.Join(f.dir, id))
}

func (f *exportFixture) SweepExports(keep []string) error {
	for _, id := range f.files() {
		if !slices.Contains(keep, id) {
			if e := os.Remove(filepath.Join(f.dir, id)); e != nil {
				return e
			}
		}
	}
	return nil
}

func (f *exportFixture) files() (out []string) {
	entries, _ := os.ReadDir(f.dir)
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return
}

const exportFields = `"database":"shop"`

func exportLab(t *testing.T) (*authLab, *exportFixture, management.Request) {
	t.Helper()
	l, h, r := actionLab(t)
	f := &exportFixture{actionFixture: h, dir: t.TempDir(), content: bytes.Repeat([]byte("export-!"), (2*management.PartSize+800)/8), result: Result{Success, "shop"}}
	h.execute = func(_ context.Context, j Job, r Request, start func() bool) Result {
		if !start() {
			return Result{"waiting", ""}
		}
		f.runs++
		if r.Selection.Database != "shop" {
			t.Error("another database", r.Selection)
		}
		must(t, os.WriteFile(filepath.Join(f.dir, j.ID), f.content, 0600))
		if f.during != nil {
			f.during()
		}
		return f.result
	}
	l.queue.host = f
	l.queue.exports.now = func() time.Time { return l.at }
	return l, f, r
}

func (l *authLab) work() {
	l.t.Helper()
	for {
		did, e := l.queue.runLane(l.t.Context(), "capture")
		must(l.t, e)
		if !did {
			return
		}
	}
}

// prepared makes a finished export and gives its job.
func (l *authLab) prepared(r management.Request) string {
	l.t.Helper()
	_, res := l.confirmUser(r, "database-export", exportFields, true)
	l.work()
	state(l.t, l.queue, res.Submission.JobID, Success)
	return res.Submission.JobID
}

func (l *authLab) part(r management.Request, job, number, code string) []byte {
	l.t.Helper()
	r.Action, r.Target, r.Cursor, r.Key, r.Body = "database_part", job, number, "", nil
	res, file := l.exportPart(l.t.Context(), r)
	if res.Code != code || res.ID == "" || (file != nil) != (code == "database_part") {
		l.t.Fatalf("part %s: want %s got %s", number, code, res.Code)
	}
	if file == nil {
		return nil
	}
	defer file.Close()
	b, e := io.ReadAll(file)
	must(l.t, e)
	if int64(len(b)) != res.Part.Size {
		l.t.Fatal(len(b), res.Part)
	}
	return b
}

func (l *authLab) done(r management.Request, job, code string) {
	l.t.Helper()
	r.Action, r.Target, r.Cursor, r.Key, r.Body = "database_done", job, "", "", nil
	l.check(r, code)
}

func (l *authLab) stop(r management.Request, job, code string) {
	l.t.Helper()
	r.Action, r.Target, r.Cursor, r.Key, r.Body = "database_stop", job, "", "", nil
	l.check(r, code)
}

const (
	downloadStarted   = "audit WHERE event='database-export.download-started'"
	downloadCompleted = "audit WHERE event='database-export.download-completed'"
)

// another gives a second session of the same operator.
func (l *authLab) another(r management.Request) management.Request {
	l.t.Helper()
	session := l.check(l.credentials(), "login_ok")
	r.Session, r.Proof = session.Token, session.Proof
	return r
}

func (l *authLab) logout(r management.Request) {
	l.t.Helper()
	v := req("logout")
	v.Session, v.Proof = r.Session, r.Proof
	l.check(v, "logout_ok")
}

func TestExportDownload(t *testing.T) {
	l, f, r := exportLab(t)
	_, res := l.confirmUser(r, "database-export", exportFields, true)
	job := res.Submission.JobID
	l.part(r, job, "0", "not_found")
	l.work()
	assertCount(t, l.s.db, 0, downloadStarted)
	first := l.part(r, job, "0", "database_part")
	assertCount(t, l.s.db, 1, downloadStarted+" AND job=? AND target=? AND actor<>'' AND outcome='success'", job, r.Target)
	got := slices.Concat(first, l.part(r, job, "1", "database_part"))
	// A part that failed is asked for again.
	l.part(r, job, "1", "database_part")
	got = append(got, l.part(r, job, "2", "database_part")...)
	if !bytes.Equal(got, f.content) {
		t.Fatal("another file")
	}
	l.part(r, job, "3", "invalid")
	assertCount(t, l.s.db, 0, downloadCompleted)
	l.done(r, job, "database_done")
	assertCount(t, l.s.db, 1, downloadStarted)
	assertCount(t, l.s.db, 1, downloadCompleted+" AND job=? AND target=? AND actor<>'' AND outcome='success'", job, r.Target)
	if left := f.files(); len(left) > 0 {
		t.Fatal("kept", left)
	}
	l.part(r, job, "0", "not_found")
	l.done(r, job, "not_found")
	// Nobody asked for the content or the size to be written down.
	j, e := l.s.lookup(job)
	must(t, e)
	if j.Result != "shop" {
		t.Fatal("the job does not name the database", j.Result)
	}
}

// Knowing the job is not enough: only the session that began it may read.
func TestExportBelongsToItsSession(t *testing.T) {
	l, f, r := exportLab(t)
	job := l.prepared(r)
	other := l.another(r)
	l.part(other, job, "0", "not_found")
	l.done(other, job, "not_found")
	l.part(r, uuid.NewString(), "0", "not_found")
	for field, change := range map[string]func(*management.Request){
		"session": func(r *management.Request) { r.Session = token() },
		"csrf":    func(r *management.Request) { r.Proof = other.Proof },
		"origin":  func(r *management.Request) { r.Origin = "https://other.test" },
		"invalid": func(r *management.Request) { r.Password = []byte("x") },
	} {
		bad := r
		change(&bad)
		l.part(bad, job, "0", field)
	}
	bad := r
	bad.Origin = ""
	l.part(bad, job, "0", "origin")
	bad = r
	bad.Host = "other.test"
	l.part(bad, job, "0", "origin")
	for _, number := range []string{"", "-1", "01", "x", "99999999999999999999"} {
		l.part(r, job, number, "invalid")
	}
	assertCount(t, l.s.db, 0, downloadStarted)
	if len(f.files()) != 1 {
		t.Fatal("a refused request removed the file")
	}
	l.part(r, job, "0", "database_part")
}

func TestSignOutEndsExport(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		l, f, r := exportLab(t)
		job := l.prepared(r)
		ask := r
		ask.Action, ask.Target, ask.Cursor, ask.Key, ask.Body = "database_part", job, "0", "", nil
		_, open := l.exportPart(t.Context(), ask)
		defer open.Close()
		// Another session of the same operator changes nothing.
		l.logout(l.another(r))
		l.part(r, job, "1", "database_part")
		_, open = l.exportPart(t.Context(), ask)
		defer open.Close()
		l.logout(r)
		if len(f.files()) != 0 {
			t.Fatal("kept the file")
		}
		if n, e := io.Copy(io.Discard, open); e == nil {
			t.Fatal("the part that was being read went on", n)
		}
		l.part(r, job, "0", "session")
	})
	t.Run("queued", func(t *testing.T) {
		l, f, r := exportLab(t)
		_, res := l.confirmUser(r, "database-export", exportFields, true)
		l.logout(r)
		l.work()
		state(t, l.queue, res.Submission.JobID, Cancelled)
		if f.runs != 0 {
			t.Fatal("made a copy for nobody")
		}
	})
	t.Run("running", func(t *testing.T) {
		l, f, r := exportLab(t)
		f.during = func() { l.logout(r) }
		_, res := l.confirmUser(r, "database-export", exportFields, true)
		l.work()
		if len(f.files()) != 0 {
			t.Fatal("kept the file")
		}
		state(t, l.queue, res.Submission.JobID, Success)
	})
}

// A session also ends without a sign-out. Within a minute its copy is gone.
func TestEndedSessionEndsExport(t *testing.T) {
	ends := map[string]func(l *authLab){
		"revoked":  func(l *authLab) { must(l.t, l.admin.Control(l.t.Context(), "operator.revoke")) },
		"disabled": func(l *authLab) { must(l.t, l.admin.Control(l.t.Context(), "api.disable")) },
		"expired":  func(l *authLab) { l.at = l.at.Add(31 * time.Minute) },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			l, f, r := exportLab(t)
			job := l.prepared(r)
			l.queue.sweepExports(l.at)
			if len(f.files()) != 1 {
				t.Fatal("deleted the copy of a live session")
			}
			end(l)
			l.queue.sweepExports(l.at)
			if len(f.files()) != 0 || l.queue.ownedExport(job) {
				t.Fatal("kept the copy")
			}
		})
		t.Run(name+" while running", func(t *testing.T) {
			l, f, r := exportLab(t)
			f.during = func() { end(l); l.queue.sweepExports(l.at) }
			l.confirmUser(r, "database-export", exportFields, true)
			l.work()
			if f.runs != 1 || len(f.files()) != 0 {
				t.Fatal("kept the copy")
			}
		})
	}
	t.Run("expired while queued", func(t *testing.T) {
		l, f, r := exportLab(t)
		_, res := l.confirmUser(r, "database-export", exportFields, true)
		l.at = l.at.Add(31 * time.Minute)
		l.work()
		state(t, l.queue, res.Submission.JobID, Cancelled)
		if f.runs != 0 {
			t.Fatal("made a copy for nobody")
		}
	})
}

func TestExportLimits(t *testing.T) {
	l, f, r := exportLab(t)
	refused := func(r management.Request, code string) {
		t.Helper()
		r.Action, r.Key, r.Body = "database-export_preview", "", []byte("{"+exportFields+"}")
		l.check(r, "deployment_preview")
		v := r
		v.Action, v.Target, v.Body, v.Key = "reauth", "", nil, uuid.NewString()
		v.Verification = &management.Verification{Environment: r.Target, Operation: "database-export", Plan: testDigest}
		v.Password = []byte(testPassword)
		l.check(v, "verified")
		r.Action, r.Key = "database-export", v.Key
		r.Body = []byte(`{` + exportFields + `,"expectedRevision":3,"planDigest":"` + testDigest + `"}`)
		l.check(r, code)
	}
	one := l.prepared(r)
	refused(r, "transfer_busy")
	other := r
	other.Target = uuid.NewString()
	two := l.prepared(other)
	third := r
	third.Target = uuid.NewString()
	refused(third, "transfer_busy")
	if len(f.files()) != 2 {
		t.Fatal("a refusal ended another transfer")
	}
	// A copy that nobody has read for a minute makes room, the oldest first.
	l.at = l.at.Add(50 * time.Second)
	l.part(other, two, "0", "database_part")
	l.at = l.at.Add(20 * time.Second)
	three := l.prepared(third)
	l.part(r, one, "0", "not_found")
	l.part(other, two, "1", "database_part")
	l.part(third, three, "0", "database_part")
	// Asking again for the same site replaces only its own copy.
	l.at = l.at.Add(2 * time.Minute)
	l.part(other, two, "1", "database_part")
	four := l.prepared(third)
	l.part(third, three, "0", "not_found")
	l.part(third, four, "0", "database_part")
	l.part(other, two, "2", "database_part")

	// A failed or withdrawn export counts no more.
	l.stop(third, four, "database_done")
	l.stop(other, two, "database_done")
	f.result = Result{Failed, "storage"}
	_, res := l.confirmUser(r, "database-export", exportFields, true)
	l.work()
	state(t, l.queue, res.Submission.JobID, Failed)
	l.part(r, res.Submission.JobID, "0", "not_found")
	if len(f.files()) != 0 {
		t.Fatal("kept the file of a failed export")
	}
	f.result = Result{Success, "shop"}
	_, res = l.confirmUser(r, "database-export", exportFields, true)
	cancel := req("job_cancel")
	cancel.Session, cancel.Proof, cancel.Target = r.Session, r.Proof, res.Submission.JobID
	l.check(cancel, "job_cancelled")
	l.prepared(r)
}

func TestExportExpires(t *testing.T) {
	l, f, r := exportLab(t)
	sweep := func(after time.Duration) int {
		l.at = l.at.Add(after)
		l.renewed(r)
		l.queue.sweepExports(l.at)
		return len(f.files())
	}
	// The time to make the copy does not count.
	f.during = func() { sweep(3 * time.Hour) }
	job := l.prepared(r)
	f.during = nil
	if sweep(59*time.Minute) != 1 || sweep(2*time.Minute) != 0 {
		t.Fatal("not one hour after the copy was ready")
	}
	r = l.another(r)
	l.part(r, job, "0", "not_found")

	job = l.prepared(r)
	begin := l.at
	for l.at.Sub(begin) < 6*time.Hour {
		l.part(r, job, "0", "database_part")
		if sweep(20*time.Minute) != 1 && l.at.Sub(begin) < 6*time.Hour {
			t.Fatal("ended after", l.at.Sub(begin))
		}
	}
	if sweep(time.Second) != 0 {
		t.Fatal("kept longer than six hours after the first part")
	}
	job = l.prepared(r)
	l.at = l.at.Add(61 * time.Minute)
	l.part(l.renewed(r), job, "0", "not_found")
}

// renewed keeps a session alive that a test has moved past its idle limit.
func (l *authLab) renewed(r management.Request) management.Request {
	l.t.Helper()
	d := digest(r.Session)
	_, e := l.s.db.Exec("UPDATE sessions SET seen=? WHERE digest=?", l.at.Unix(), d[:])
	must(l.t, e)
	return r
}

// After a restart nobody can say any more who began a transfer.
func TestRestartEndsExports(t *testing.T) {
	l, f, r := exportLab(t)
	ready := l.prepared(r)
	other := r
	other.Target = uuid.NewString()
	_, res := l.confirmUser(other, "database-export", exportFields, true)
	must(t, os.WriteFile(filepath.Join(f.dir, uuid.NewString()), []byte("left behind"), 0600))
	l.queue.exports = exports{}
	must(t, l.queue.recover())
	if len(f.files()) != 0 {
		t.Fatal("kept", f.files())
	}
	l.part(r, ready, "0", "not_found")
	l.work()
	state(t, l.queue, res.Submission.JobID, Cancelled)
	if f.runs != 1 {
		t.Fatal("ran without its session")
	}
}

// A download is complete when every byte was sent and the browser says that it
// has them. Neither alone is enough.
func TestExportIsNotCompleteBefore(t *testing.T) {
	l, f, r := exportLab(t)
	job := l.prepared(r)
	l.done(r, job, "invalid")
	assertCount(t, l.s.db, 0, downloadStarted)
	ask := r
	ask.Action, ask.Target, ask.Key, ask.Body = "database_part", job, "", nil
	// Every part is asked for, and the second one is closed too early.
	for number, all := range []bool{true, false, true} {
		ask.Cursor = strconv.Itoa(number)
		_, file := l.exportPart(t.Context(), ask)
		n := int64(800)
		if !all || number == 0 {
			n = management.PartSize
		}
		if !all {
			n--
		}
		if got, e := io.CopyN(io.Discard, file, n); got != n || e != nil {
			t.Fatal(got, e)
		}
		file.Close()
	}
	assertCount(t, l.s.db, 1, downloadStarted)
	l.done(r, job, "invalid")
	l.part(r, job, "1", "database_part")
	assertCount(t, l.s.db, 0, downloadCompleted)
	// All of it was sent, but the browser gives up.
	l.stop(l.another(r), job, "not_found")
	l.stop(r, job, "database_done")
	assertCount(t, l.s.db, 0, downloadCompleted)
	assertCount(t, l.s.db, 1, downloadStarted)
	if left := f.files(); len(left) > 0 {
		t.Fatal("kept", left)
	}
	l.done(r, job, "not_found")
}

// The end is on record before the file goes, so the browser can repeat it.
func TestExportEndNeedsItsRecord(t *testing.T) {
	l, f, r := exportLab(t)
	job := l.prepared(r)
	for _, number := range []string{"0", "1", "2"} {
		l.part(r, job, number, "database_part")
	}
	_, e := l.s.db.Exec("CREATE TRIGGER broken BEFORE INSERT ON audit WHEN NEW.event='database-export.download-completed' BEGIN SELECT RAISE(ABORT,'full'); END")
	must(t, e)
	l.done(r, job, "unavailable")
	if len(f.files()) != 1 {
		t.Fatal("deleted without a record")
	}
	_, e = l.s.db.Exec("DROP TRIGGER broken")
	must(t, e)
	l.done(r, job, "database_done")
	assertCount(t, l.s.db, 1, downloadCompleted)
}

// The dashboard says what an export cannot carry.
func TestExportNamesItsObstacle(t *testing.T) {
	l, f, r := exportLab(t)
	for info, want := range map[string][2]string{
		"export_own_name: procedure a: b":  {"export_own_name", "procedure a: b"},
		"export_built_name: procedure it":  {"export_built_name", "procedure it"},
		"export_same_name: view it":        {"export_same_name", "view it"},
		"export_needs_account: policy it":  {"export_needs_account", "policy it"},
		"export_failed":                    {"export_failed", ""},
		"export_failed: something secret":  {"failed", ""},
		"something else: with more to say": {"failed", ""},
	} {
		f.result = Result{Failed, info}
		_, res := l.confirmUser(r, "database-export", exportFields, true)
		l.work()
		ask := req("job")
		ask.Session, ask.Origin, ask.Target = r.Session, "", res.Submission.JobID
		got := l.check(ask, "job").Job
		if got.ResultCode != want[0] || got.ResultDetail != want[1] {
			t.Errorf("%s: %q %q", info, got.ResultCode, got.ResultDetail)
		}
	}
}

// Nothing leaves the server that is not on record.
func TestExportNeedsItsRecord(t *testing.T) {
	l, _, r := exportLab(t)
	job := l.prepared(r)
	_, e := l.s.db.Exec("CREATE TRIGGER broken BEFORE INSERT ON audit WHEN NEW.event='database-export.download-started' BEGIN SELECT RAISE(ABORT,'full'); END")
	must(t, e)
	l.part(r, job, "0", "unavailable")
	_, e = l.s.db.Exec("DROP TRIGGER broken")
	must(t, e)
	l.part(r, job, "0", "database_part")
}
