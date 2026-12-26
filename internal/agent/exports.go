// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

const (
	exportIdle = time.Hour
	exportLife = 6 * time.Hour
	// After this long without a reader a copy makes room for a new one, so
	// nobody waits an hour because a browser was closed.
	exportYield = time.Minute
	exportLimit = 2
)

// ExportHost has the files of finished exports, each under the ID of its job.
type ExportHost interface {
	OpenExport(job string) (*os.File, error)
	// SweepExports deletes every other file, unfinished ones included.
	SweepExports(keep []string) error
}

// export is one copy of a database on its way to the browser that asked for it.
type export struct {
	session            [32]byte
	actor, environment string
	ready, recorded    bool
	first, used        time.Time
	reading            io.Closer
	sent               sentParts
	parts              int64
}

// sentParts are the parts that were read to their end. It has its own lock,
// because a part is read long after the request for it was decided.
type sentParts struct {
	mu   sync.Mutex
	list map[int64]bool
}

func (s *sentParts) add(number int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.list == nil {
		s.list = map[int64]bool{}
	}
	s.list[number] = true
}

func (s *sentParts) count() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.list))
}

func (x *export) expired(now time.Time) bool {
	return x.ready && (now.Sub(x.used) >= exportIdle || !x.first.IsZero() && now.Sub(x.first) >= exportLife)
}

// exports exist in memory only. After a restart nobody can say any more which
// session began one, so all of them end.
type exports struct {
	mu   sync.Mutex
	jobs map[string]*export
	now  func() time.Time
}

func (e *exports) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// end forgets an export and stops the part that is being read. The caller
// holds the lock and sweeps the files afterwards.
func (e *exports) end(job string) {
	if x := e.jobs[job]; x != nil && x.reading != nil {
		x.reading.Close()
	}
	delete(e.jobs, job)
}

// sweepLocked deletes the files of ended exports. What it cannot delete now it
// tries again every minute.
func (q *Queue) sweepLocked() {
	h, ok := q.host.(ExportHost)
	if !ok {
		return
	}
	keep := make([]string, 0, len(q.exports.jobs))
	for job := range q.exports.jobs {
		keep = append(keep, job)
	}
	_ = h.SweepExports(keep)
}

// sweepExports ends what is too old, and what belongs to a session that has
// ended in any way: expired, or ended by a command in the terminal.
func (q *Queue) sweepExports(now time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), management.Deadline)
	defer cancel()
	e := &q.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	for job, x := range e.jobs {
		_, _, _, err := q.store.session(ctx, x.session, now.Unix())
		if x.expired(now) || errors.Is(err, sql.ErrNoRows) {
			e.end(job)
		}
	}
	q.sweepLocked()
}

func (q *Queue) exportLoop(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Minute):
			q.sweepExports(q.exports.clock())
		}
	}
}

// exportRoom says whether a site may begin an export, and which copies that
// nobody reads any more it takes the place of.
func (q *Queue) exportRoom(ctx context.Context, environment string, now time.Time) (yield []string, ok bool, err error) {
	e := &q.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	oldest := ""
	others := 0
	for job, x := range e.jobs {
		idle := x.ready && now.Sub(x.used) >= exportYield
		if !x.ready {
			// A withdrawn job never ran, so nothing else ended it.
			if err = q.store.db.QueryRowContext(ctx, "SELECT finished<>'' FROM requests WHERE id=?", job).Scan(&idle); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, false, err
			}
		}
		switch {
		case x.environment == environment && !idle:
			return nil, false, nil
		case x.environment == environment:
			yield = append(yield, job)
		default:
			others++
			if idle && (oldest == "" || x.used.Before(e.jobs[oldest].used)) {
				oldest = job
			}
		}
	}
	if others >= exportLimit {
		if oldest == "" {
			return nil, false, nil
		}
		yield = append(yield, oldest)
	}
	return yield, true, nil
}

func (q *Queue) beginExport(job, actor, environment string, session [32]byte, yield []string) {
	e := &q.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, old := range yield {
		e.end(old)
	}
	if e.jobs == nil {
		e.jobs = map[string]*export{}
	}
	e.jobs[job] = &export{session: session, actor: actor, environment: environment}
	q.sweepLocked()
}

func (q *Queue) ownedExport(job string) bool {
	q.sweepExports(q.exports.clock())
	q.exports.mu.Lock()
	defer q.exports.mu.Unlock()
	return q.exports.jobs[job] != nil
}

// finishExport offers the copy, or deletes it when there is none or nobody to
// offer it to.
func (q *Queue) finishExport(job string, made bool) {
	e := &q.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	if x := e.jobs[job]; made && x != nil {
		x.ready, x.used = true, e.clock()
		return
	}
	e.end(job)
	q.sweepLocked()
}

func (q *Queue) endSession(session [32]byte) {
	e := &q.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	for job, x := range e.jobs {
		if x.session == session {
			e.end(job)
		}
	}
	q.sweepLocked()
}

var partNumber = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})$`)

// exportPart decides on one part of a file before any of it leaves.
func (a *authenticator) exportPart(ctx context.Context, r management.Request) (management.Response, io.ReadCloser) {
	res, file, err := a.readExport(ctx, r)
	if err != nil {
		res = a.deny(ctx, "unavailable")
	}
	res.ID = uuid.NewString()
	if file == nil {
		return res, nil
	}
	return res, file
}

// exportReader reads one part and notes when all of it was read.
type exportReader struct {
	io.Closer
	from   io.Reader
	left   int64
	number int64
	sent   *sentParts
}

func (r *exportReader) Read(p []byte) (int, error) {
	n, err := r.from.Read(p)
	if r.left -= int64(n); n > 0 && r.left == 0 {
		r.sent.add(r.number)
	}
	return n, err
}

func (a *authenticator) readExport(ctx context.Context, r management.Request) (out management.Response, file io.ReadCloser, err error) {
	if r.Action != "database_part" {
		return a.deny(ctx, "invalid"), nil, nil
	}
	d, refusal, err := a.exportSession(ctx, r)
	if err != nil {
		return out, nil, err
	}
	if refusal != "" {
		return a.deny(ctx, refusal), nil, nil
	}
	if !partNumber.MatchString(r.Cursor) {
		return a.deny(ctx, "invalid"), nil, nil
	}
	h, ok := a.queue.host.(ExportHost)
	e := &a.queue.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	now := a.now()
	x := e.jobs[r.Target]
	if !ok || x == nil || x.session != d || !x.ready || x.expired(now) {
		return a.deny(ctx, "not_found"), nil, nil
	}
	f, err := h.OpenExport(r.Target)
	if err != nil {
		return out, nil, err
	}
	defer func() {
		if file == nil {
			f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return out, nil, err
	}
	number, _ := strconv.ParseInt(r.Cursor, 10, 64)
	from := number * management.PartSize
	if from >= info.Size() {
		return a.deny(ctx, "invalid"), nil, nil
	}
	if !x.recorded {
		if err = a.recordExport(ctx, x, r.Target, "database-export.download-started"); err != nil {
			return out, nil, err
		}
		x.recorded, x.first = true, now
		x.parts = (info.Size() + management.PartSize - 1) / management.PartSize
	}
	// The browser asks for one part at a time. A new request means that it
	// gave up the one before.
	if x.reading != nil {
		x.reading.Close()
	}
	x.used, x.reading = now, f
	part := management.Part{Size: min(management.PartSize, info.Size()-from), Total: info.Size()}
	return management.Response{Code: "database_part", Part: &part}, &exportReader{Closer: f, from: io.NewSectionReader(f, from, part.Size), left: part.Size, number: number, sent: &x.sent}, nil
}

func (a *authenticator) recordExport(ctx context.Context, x *export, job, event string) error {
	_, err := a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,job,outcome) VALUES(?,?,?,?,?,'success')", x.actor, event, x.environment, job, job)
	return err
}

// exportSession checks a request about a prepared file like any other change.
func (a *authenticator) exportSession(ctx context.Context, r management.Request) (d [32]byte, refusal string, err error) {
	if host := a.authority(); host == "" || r.Host != host || r.Origin != "https://"+host {
		return d, "origin", nil
	}
	d = digest(r.Session)
	if _, _, err = a.authenticated(ctx, d, true); errors.Is(err, sql.ErrNoRows) {
		return d, "session", nil
	}
	if err != nil {
		return d, "", err
	}
	if !hmac.Equal([]byte(a.proof("session", r.Session)), []byte(r.Proof)) {
		return d, "csrf", nil
	}
	if !backup.ValidID(r.Target) || r.Key != "" || r.View != "" || len(r.Body) > 0 || len(r.Password) > 0 || r.Revision != nil {
		return d, "invalid", nil
	}
	return d, "", nil
}

// closeExport is the browser saying that it has the whole file, or that it
// gave up. Only what was also sent as a whole is on record as completed. Until
// that is written down the file stays, so the browser can say it again.
func (a *authenticator) closeExport(ctx context.Context, r management.Request) (management.Response, error) {
	d, refusal, err := a.exportSession(ctx, r)
	if err != nil {
		return management.Response{}, err
	}
	if refusal == "" && r.Cursor != "" {
		refusal = "invalid"
	}
	if refusal != "" {
		return a.deny(ctx, refusal), nil
	}
	e := &a.queue.exports
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.jobs[r.Target]
	if x == nil || x.session != d || !x.ready {
		return a.deny(ctx, "not_found"), nil
	}
	if r.Action == "database_done" {
		if !x.recorded || x.sent.count() < x.parts {
			return a.deny(ctx, "invalid"), nil
		}
		if err = a.recordExport(ctx, x, r.Target, "database-export.download-completed"); err != nil {
			return management.Response{}, err
		}
	}
	e.end(r.Target)
	a.queue.sweepLocked()
	return management.Response{Code: "database_done"}, nil
}
