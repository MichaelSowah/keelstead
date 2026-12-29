// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
)

// SQLite can save a change and still answer that its time was over. A job that
// was claimed that way had nobody working on it, and no other deployment
// started until the agent did. So a claim that takes the last moment of the
// wait has to be answered with what is saved, and what follows it runs to its
// end although the wait is over.
func TestClaimInTheLastMoment(t *testing.T) {
	l, h, r := actionLab(t)
	claimed := 0
	for i := range 200 {
		r = updateBody(r)
		r.Key = uuid.NewString()
		id := l.check(r, "accepted").Submission.JobID
		started := false
		h.execute = func(wait context.Context, _ Job, _ Request, start func() bool) Result {
			end, _ := wait.Deadline()
			time.Sleep(time.Until(end) - time.Duration(50+i*137%3000)*time.Microsecond)
			started = start()
			<-wait.Done()
			if !started {
				return Result{State: "waiting"}
			}
			return Result{Success, "complete"}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		_, err := l.queue.runLane(ctx, "update")
		cancel()
		if err != nil && ctx.Err() == nil {
			t.Fatal(err)
		}
		j, err := l.s.lookup(id)
		must(t, err)
		if started {
			claimed++
			state(t, l.queue, id, Success)
			continue
		}
		if j.State != "queued" {
			t.Fatalf("round %d: the job is %s, but the claim was answered with no", i, j.State)
		}
		must(t, l.s.finish(id, Result{Cancelled, "next round"}))
	}
	if claimed == 0 {
		t.Fatal("no claim was in time")
	}
	t.Logf("%d of 200 claimed", claimed)
}

// The same for a page that stops waiting: what it is told is what is saved.
// The key of a submission finds the job again.
func TestRequestInTheLastMoment(t *testing.T) {
	l, _, r := actionLab(t)
	short := func(i int, r management.Request) string {
		ctx, cancel := context.WithTimeout(t.Context(), time.Duration(20+i*271%6000)*time.Microsecond)
		defer cancel()
		return l.handle(ctx, r).Code
	}
	accepted, cancelled := 0, 0
	for i := range 300 {
		r = updateBody(r)
		r.Key = uuid.NewString()
		told := short(i, r)
		again := l.handle(t.Context(), r)
		if again.Code != "accepted" && again.Code != "replayed" || (told == "accepted") != (again.Code == "replayed") {
			t.Fatalf("round %d: %s, and then %s", i, told, again.Code)
		}
		id := again.Submission.JobID
		assertCount(t, l.s.db, i+1, "requests")

		end := r
		end.Action, end.Target, end.Key, end.Revision, end.Body = "job_cancel", id, "", nil, nil
		told = short(i, end)
		j, err := l.s.lookup(id)
		must(t, err)
		if (told == "job_cancelled") != (j.State == Cancelled) {
			t.Fatalf("round %d: %s, but the job is %s", i, told, j.State)
		}
		if again.Code == "replayed" {
			accepted++
		}
		if j.State == Cancelled {
			cancelled++
		} else {
			l.check(end, "job_cancelled")
		}
	}
	if accepted == 0 || cancelled == 0 {
		t.Fatal("no request was in time")
	}
	t.Logf("%d of 300 accepted, %d cancelled", accepted, cancelled)
}

// Another program can read the queue for longer than the claim may wait.
// Nothing is saved then, and the agent goes on and tries again.
func TestClaimWaitsForReader(t *testing.T) {
	l, h, r := actionLab(t)
	id := l.check(updateBody(r), "accepted").Submission.JobID
	h.execute = func(_ context.Context, _ Job, _ Request, start func() bool) Result {
		if !start() {
			return Result{State: "waiting"}
		}
		return Result{Success, "complete"}
	}
	var path string
	must(t, l.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path))
	other, err := sql.Open("sqlite", path)
	must(t, err)
	defer other.Close()
	reader, err := other.Begin()
	must(t, err)
	defer reader.Rollback()
	var n int
	must(t, reader.QueryRow("SELECT count(*) FROM requests").Scan(&n))
	if did, err := l.queue.runLane(t.Context(), "update"); err != nil || did {
		t.Fatal(did, err)
	}
	must(t, reader.Rollback())
	if did, err := l.queue.runLane(t.Context(), "update"); err != nil || !did {
		t.Fatal(did, err)
	}
	state(t, l.queue, id, Success)
}
