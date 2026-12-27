// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/vault"
)

type fake struct {
	execute   func(context.Context, Job, Request, func() bool) Result
	recovered Result
}

func (f *fake) Prior(Request, []byte, string) (Job, error) { return Job{}, nil }

func (f *fake) Bind(Request) (Binding, error) {
	return Binding{Server: "test", Environment: "one"}, nil
}
func (f *fake) Execute(c context.Context, j Job, r Request, begin func() bool) Result {
	if f.execute != nil {
		return f.execute(c, j, r, begin)
	}
	if !begin() {
		return Result{Failed, "refused"}
	}
	return Result{Success, "ok"}
}
func (f *fake) ReserveRollback() (RollbackTicket, error) { return nil, nil }

func (f *fake) Recover(Job) Result               { return f.recovered }
func (f *fake) CanAcknowledge(Job) error         { return nil }
func (f *fake) CanAcknowledgeRestored(Job) error { return nil }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testQueue(t *testing.T, b Backend) *Queue {
	q, err := Open(filepath.Join(t.TempDir(), "queue.db"), vault.Generate(), b)
	must(t, err)
	t.Cleanup(func() { q.Close() })
	return q
}
func request(op string) Request {
	r := Request{ID: uuid.NewString(), Operation: op, Domain: "one.test", ExpectedRevision: 3}
	if op == "migrate" {
		r.BackupConfirmed = true
		r.MigrationID = "schema-1"
		r.Commands = [][]string{{"apply", "never-save-this-in-plaintext"}}
	}
	if op == "promote" {
		r.Stage = "preview.test"
		r.StageRevision = 1
		r.Baseline = uuid.NewString()
		r.Confirm = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		r.Schema = "unchanged"
	}
	return r
}
func submit(t *testing.T, q *Queue, r Request) Job {
	t.Helper()
	j, e := q.Submit(r)
	must(t, e)
	return j
}
func run(t *testing.T, q *Queue) {
	t.Helper()
	did, e := q.runOne()
	must(t, e)
	if !did {
		t.Fatal("job not dispatched")
	}
}
func state(t *testing.T, q *Queue, id, want string) {
	t.Helper()
	j, e := q.lookup(id)
	must(t, e)
	if j.State != want {
		t.Fatalf("want %s got %+v", want, j)
	}
}
func TestEncryptedIdempotentQueue(t *testing.T) {
	for _, end := range []string{Success, Failed, Review, Cancelled} {
		t.Run(end, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "queue.db")
			key := vault.Generate()
			f := &fake{execute: func(_ context.Context, _ Job, r Request, begin func() bool) Result {
				if !begin() || r.Commands[0][1] != "never-save-this-in-plaintext" {
					t.Fatal("lost command")
				}
				return Result{end, "test"}
			}}
			q, e := Open(path, key, f)
			must(t, e)
			defer q.Close()
			r := request("migrate")
			j := submit(t, q, r)
			if submit(t, q, r) != j {
				t.Fatal("duplicate changed")
			}
			other := r
			other.Commands = [][]string{{"changed"}}
			if _, e = q.Submit(other); e == nil {
				t.Fatal("conflicting request ID")
			}
			var sealed []byte
			must(t, q.store.db.QueryRow("SELECT payload FROM requests").Scan(&sealed))
			raw, e := os.ReadFile(path)
			must(t, e)
			if len(sealed) == 0 || bytes.Contains(raw, []byte(r.Commands[0][1])) {
				t.Fatal("plaintext on disk")
			}
			if end == Cancelled {
				_, e = q.Cancel(r.ID)
				must(t, e)
			} else {
				run(t, q)
			}
			state(t, q, r.ID, end)
			status, err := q.status()
			must(t, err)
			if status.Paused || (len(status.Holds) > 0) != (end == Review) {
				t.Fatal("incorrect hold", status)
			}
			if submit(t, q, r).State != end {
				t.Fatal("duplicate replay")
			}
			var count int
			must(t, q.store.db.QueryRow("SELECT count(*) FROM requests WHERE payload IS NOT NULL").Scan(&count))
			raw, e = os.ReadFile(path)
			must(t, e)
			if count != 0 || bytes.Contains(raw, sealed) {
				t.Fatal("terminal payload retained")
			}
		})
	}
}
func TestNoSecretOrDirectCommands(t *testing.T) {
	q := testQueue(t, &fake{})
	for _, op := range []string{"env", "key", "delete", "restore", "force", "run", "settings", "recovery"} {
		if _, e := q.Submit(request(op)); e == nil {
			t.Fatal(op)
		}
	}
	if Decode([]byte(`{"Operation":"backup","RecoveryKey":"test"}`), new(Request)) == nil {
		t.Fatal("unknown key accepted")
	}
	r := request("backup")
	r.Commands = [][]string{{"x"}}
	if _, e := q.Submit(r); e == nil {
		t.Fatal("unexpected arguments")
	}
}
func TestInterruptions(t *testing.T) {
	for _, phase := range []string{"waiting", "running", "committed"} {
		t.Run(phase, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "queue.db")
			key := vault.Generate()
			f := &fake{recovered: Result{Review, "unknown"}}
			q, e := Open(path, key, f)
			must(t, e)
			j := submit(t, q, request("migrate"))
			status := "running"
			if phase == "waiting" {
				status = "waiting"
			}
			if phase == "committed" {
				f.recovered = Result{Success, "complete"}
			}
			_, e = q.store.db.Exec("UPDATE requests SET state=?", status)
			must(t, e)
			must(t, q.pause(true))
			must(t, q.Close())
			q, e = Open(path, key, f)
			must(t, e)
			defer q.Close()
			if did, e := q.runOne(); did || e != nil {
				t.Fatal("lost pause")
			}
			must(t, q.pause(false))
			if phase == "waiting" {
				run(t, q)
				state(t, q, j.ID, Success)
			} else {
				state(t, q, j.ID, f.recovered.State)
				if did, e := q.runOne(); did || e != nil {
					t.Fatal("replayed")
				}
			}
		})
	}
}
func TestRollbackPreemptionAndStop(t *testing.T) {
	for _, op := range []string{"backup", "migrate", "promote", "rollback"} {
		t.Run(op, func(t *testing.T) {
			running := make(chan context.Context, 1)
			release := make(chan struct{})
			f := &fake{execute: func(c context.Context, j Job, r Request, begin func() bool) Result {
				if !begin() {
					return Result{Failed, "refused"}
				}
				running <- c
				<-release
				if c.Err() != nil {
					return Result{Cancelled, "stopped"}
				}
				return Result{Success, "ok"}
			}}
			q := testQueue(t, f)
			first := submit(t, q, request(op))
			done := make(chan error, 1)
			go func() { _, err := q.runOne(); done <- err }()
			var c context.Context
			select {
			case c = <-running:
			case <-time.After(3 * time.Second):
				t.Fatal("not running")
			}
			ordinary := submit(t, q, request("backup"))
			urgent := submit(t, q, request("rollback"))
			if op != "backup" {
				if _, err := q.Cancel(first.ID); err == nil {
					t.Fatal("accepted unsafe cancellation")
				}
			}
			q.stop()
			// The host, which knows the reserved domains, decides if a
			// rollback needs to stop this capture. Submission alone cannot.
			if c.Err() != nil {
				t.Fatal("submission cancelled running work", op)
			}
			close(release)
			must(t, <-done)
			state(t, q, first.ID, Success)
			state(t, q, ordinary.ID, "queued")
			next, e := q.store.next(blockers{})
			must(t, e)
			if next.ID != urgent.ID {
				t.Fatal("priority")
			}
			if did, e := q.runOne(); did || e != nil {
				t.Fatal("started work after stop")
			}
			if _, e = q.Submit(request("backup")); e == nil {
				t.Fatal("admitted during stop")
			}
		})
	}
}

// systemd reports the agent as started a moment before its socket listens.
func TestCallWaitsForTheSocket(t *testing.T) {
	q := testQueue(t, &fake{})
	dir, err := os.MkdirTemp("/tmp", "ks-")
	must(t, err)
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "agent.sock")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	time.AfterFunc(300*time.Millisecond, func() { done <- q.Serve(ctx, path) })
	_, err = Call(path, Message{Version: Version, Action: "status"})
	stop()
	must(t, <-done)
	must(t, err)
	// A stopped agent still answers with an error, soon.
	began := time.Now()
	if _, err = Call(path, Message{Version: Version, Action: "status"}); err == nil || time.Since(began) > 5*time.Second {
		t.Fatal(err, time.Since(began))
	}
}

func TestSocketVersionAndDisconnect(t *testing.T) {
	q := testQueue(t, &fake{})
	dir, e := os.MkdirTemp("/tmp", "ks-")
	must(t, e)
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "agent.sock")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- q.Serve(ctx, path) }()
	for i := 0; i < 200; i++ {
		if info, e := os.Stat(path); e == nil && info.Mode().Perm() == 0600 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, e = Call(path, Message{Version: "old", Protocol: Protocol + 1, Action: "pause"}); e == nil {
		t.Fatal("old client accepted")
	}
	res, e := Call(path, Message{Version: Version, Action: "status"})
	must(t, e)
	if res.Status.Paused {
		t.Fatal("old client affected state")
	}
	for _, action := range []string{"pause", "status"} {
		res, e = Call(path, Message{Version: "other", Action: action})
		must(t, e)
		if !res.Status.Paused {
			t.Fatal("missing cross-build pause")
		}
	}
	if _, e = Call(path, Message{Version: "other", Action: "resume"}); e == nil {
		t.Fatal("stale resume")
	}
	j := submit(t, q, request("backup"))
	res, e = Call(path, Message{Version: Version, Action: "get", ID: j.ID})
	must(t, e)
	if res.Job.WaitReason != "agent paused" {
		t.Fatal(res.Job)
	}
	res, e = Call(path, Message{Version: "other", Action: "cancel", ID: j.ID})
	must(t, e)
	if res.Job.State != Cancelled {
		t.Fatal(res)
	}
	must(t, q.pause(false))
	r := request("backup")
	c, e := net.Dial("unix", path)
	must(t, e)
	must(t, json.NewEncoder(c).Encode(Message{Version: Version, Protocol: Protocol, Action: "submit", Input: &r}))
	must(t, c.Close())
	for i := 0; i < 200; i++ {
		j, _ := q.lookup(r.ID)
		if j.State == Success {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	state(t, q, r.ID, Success)
	stop()
	must(t, <-done)
}

func TestReviewHoldAndPausedRollback(t *testing.T) {
	f := &fake{execute: func(c context.Context, j Job, r Request, begin func() bool) Result {
		if !begin() {
			return Result{Failed, "refused"}
		}
		if j.Operation == "migrate" {
			return Result{Review, "inspect"}
		}
		return Result{Success, "done"}
	}}
	q := testQueue(t, f)
	m := submit(t, q, request("migrate"))
	run(t, q)
	b := submit(t, q, request("backup"))
	must(t, q.pause(true))
	if _, err := q.Submit(request("rollback")); err == nil || !strings.Contains(err.Error(), "keelstead site rollback one.test --expected-revision=3") {
		t.Fatal(err)
	}
	must(t, q.pause(false))
	if did, e := q.runOne(); did || e != nil {
		t.Fatal("resume bypassed review")
	}
	rb := submit(t, q, request("rollback"))
	run(t, q)
	state(t, q, rb.ID, Success)
	state(t, q, b.ID, "queued")
	st, e := q.status()
	must(t, e)
	if st.Paused || len(st.Holds) != 1 || st.Holds[0].ID != m.ID || st.Holds[0].Domain != "one.test" {
		t.Fatal(st)
	}
	if _, e = q.acknowledge(rb.ID, false); e == nil {
		t.Fatal("wrong acknowledgement")
	}
	_, e = q.acknowledge(m.ID, false)
	must(t, e)
	run(t, q)
	state(t, q, b.ID, Success)
}

func TestPausedRollbackPreservesRunningBackup(t *testing.T) {
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	f := &fake{execute: func(c context.Context, j Job, r Request, begin func() bool) Result {
		if !begin() {
			return Result{Failed, "refused"}
		}
		started <- c
		<-release
		return Result{Success, "done"}
	}}
	q := testQueue(t, f)
	b := submit(t, q, request("backup"))
	done := make(chan error, 1)
	go func() { _, e := q.runOne(); done <- e }()
	c := <-started
	must(t, q.pause(true))
	_, e := q.Submit(request("rollback"))
	cancelled := c.Err()
	close(release)
	must(t, <-done)
	if e == nil || cancelled != nil {
		t.Fatal("paused rollback stopped backup")
	}
	state(t, q, b.ID, Success)
}

func TestOldBuildDoesNotBlockDispatch(t *testing.T) {
	q := testQueue(t, &fake{})
	for i := 0; i < 3; i++ {
		submit(t, q, request("backup"))
	}
	_, e := q.store.db.Exec("UPDATE requests SET version='old'")
	must(t, e)
	must(t, q.recover())
	j := submit(t, q, request("backup"))
	run(t, q)
	state(t, q, j.ID, Success)
	for i := 3; i > 0; i-- {
		st, e := q.status()
		must(t, e)
		if st.Paused || len(st.Holds) != 0 || st.Incompatible != i {
			t.Fatal(st)
		}
		_, e = q.Cancel(st.OldestIncompatible)
		must(t, e)
	}
}
