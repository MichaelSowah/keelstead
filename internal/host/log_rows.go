// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Every source of the logs of a site gives the same rows. A page takes the
// newest of them, and an export takes all of them in one order of time.

const redacted = "[redacted]"

type logRow struct {
	at                   time.Time
	source, status, text string
}

// logWindow is the period a reader wants, without its end. A page wants the
// newest lines first where a source can do that. It then has done, which says
// that no line up to this time is wanted any more, and late, which says that
// the time for this page is over and nothing up to this time was read.
type logWindow struct {
	since, until time.Time
	done         func(time.Time) bool
	late         func(time.Time) bool
}

// A source ends with the error of emit.
type logSource func(ctx context.Context, w logWindow, emit func(logRow) error) error

var errLogEnd = errors.New("no more lines wanted")

// siteReader reads the logs of one site. It holds no open inventory.
type siteReader struct {
	m       SiteManager
	site    site.Site
	workers []site.Process
	files   []inventory.SiteLogs
	names   siteNames
	jobs    map[string]string
	secrets []string
	hidden  *strings.Replacer
	missing bool // The container of the site is not there.
}

func (m SiteManager) siteReader(ctx context.Context, id string) (*siteReader, error) {
	r := &siteReader{m: m}
	err := m.deploymentRead(ctx, id, func(db *inventory.Store, s site.Site) error {
		r.site = s
		r.site.Candidate = s.Active
		all, err := db.SiteLogs()
		if err != nil {
			return err
		}
		for _, l := range all {
			if l.SiteID == id {
				r.files = append(r.files, l)
			}
		}
		sites, err := db.Sites()
		if err != nil {
			return err
		}
		r.names = namesOf(id, sites)
		if r.jobs, err = jobNames(db, id); err != nil {
			return err
		}
		if s.Direct() || s.Revision == 0 {
			return nil
		}
		if s.EnvironmentName == "production" {
			if r.workers, err = db.Processes(s); err != nil {
				return err
			}
		}
		secrets := m.stepSecrets(db, s)
		if secrets == nil {
			return errors.New("cannot read the settings of this site")
		}
		env, err := m.environment(db, s, s.Active)
		r.secrets = append(*secrets, env.Mask...)
		return err
	})
	if err != nil {
		return nil, err
	}
	// A log shows a value of several lines line by line.
	for _, v := range r.secrets {
		for _, part := range strings.Split(v, "\n") {
			if part = strings.TrimSpace(part); part != v && len(part) >= 16 {
				r.secrets = append(r.secrets, part)
			}
		}
	}
	slices.SortFunc(r.secrets, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	r.secrets = slices.DeleteFunc(slices.Compact(r.secrets), func(v string) bool { return v == "" })
	var pairs []string
	for _, v := range r.secrets {
		pairs = append(pairs, v, redacted)
	}
	r.hidden = strings.NewReplacer(pairs...)
	return r, nil
}

// plain removes what could change how a line looks: control characters and the
// invisible ones that turn the direction of a text around.
func plain(text string) string {
	return strings.Map(func(c rune) rune {
		if c == '\t' {
			return ' '
		}
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == '\u2028' || c == '\u2029' {
			return -1
		}
		return c
	}, strings.ToValidUTF8(text, "\uFFFD"))
}

// hide replaces only the secret values. These sources have words like password
// in ordinary addresses, so a word hides nothing.
func (r *siteReader) hide(text string) string { return r.hidden.Replace(plain(text)) }

// hidePath also finds a secret that the address has in its encoded form.
func (r *siteReader) hidePath(path string) string {
	path, _, _ = strings.Cut(path, "?")
	if decoded, err := url.PathUnescape(path); err == nil && r.hide(decoded) != plain(decoded) && r.hide(path) == plain(path) {
		return "/" + redacted
	}
	return r.hide(path)
}

func containerRow(source, name string) func(engine.LogLine) logRow {
	return func(l engine.LogLine) logRow {
		status := "out"
		if l.Stderr {
			status = "err"
		}
		return logRow{l.Time, source, status, name + plain(l.Text)}
	}
}

type rowReader interface {
	Inspect(context.Context, site.Site) (site.Runtime, error)
	LogRows(ctx context.Context, s site.Site, p *site.Process, since, until time.Time, mask []string, each func(engine.LogLine) error) error
}

func (r *siteReader) containers(ctx context.Context, read func(rowReader) error) error {
	docker, err := r.m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	reader, ok := docker.(rowReader)
	if !ok {
		return errors.New("log rows unsupported")
	}
	return read(reader)
}

func (r *siteReader) application(ctx context.Context, w logWindow, emit func(logRow) error) error {
	row := containerRow(management.ApplicationLogs, "")
	return r.containers(ctx, func(d rowReader) error {
		live, err := d.Inspect(ctx, r.site)
		if r.missing = err == nil && live.State == "missing"; r.missing || err != nil {
			return err
		}
		return d.LogRows(ctx, r.site, nil, w.since, w.until, r.secrets, func(l engine.LogLine) error { return emit(row(l)) })
	})
}

// workerName is what the page calls a worker. Several of one group have a number.
func workerName(p site.Process) string {
	name := cmp.Or(p.Group, p.Role)
	if p.Replicas > 1 {
		name = fmt.Sprintf("%s %d", name, p.Slot)
	}
	return name + " · "
}

func (r *siteReader) worker(p site.Process) logSource {
	row := containerRow(management.WorkerLogs, workerName(p))
	return func(ctx context.Context, w logWindow, emit func(logRow) error) error {
		return r.containers(ctx, func(d rowReader) error {
			return d.LogRows(ctx, r.site, &p, w.since, w.until, r.secrets, func(l engine.LogLine) error { return emit(row(l)) })
		})
	}
}

// online reports a site with a container of its own that has been deployed.
func (r *siteReader) online() bool { return !r.site.Direct() && r.site.Revision > 0 }

// sources are the readers that a source needs, and why there is none.
func (r *siteReader) sources(name string) (out []logSource, status string) {
	want := func(source string) bool { return name == source || name == management.AllLogs }
	status = "ok"
	if want(management.ApplicationLogs) {
		switch {
		case r.online():
			out = append(out, r.application)
		case r.site.Direct():
			status = "container_only"
		default:
			status = "not_deployed"
		}
	}
	if want(management.WorkerLogs) {
		for _, p := range r.workers {
			out = append(out, r.worker(p))
		}
		if len(r.workers) == 0 {
			status = "no_workers"
		}
	}
	for _, isErrors := range []bool{false, true} {
		if source := requestSource(isErrors); !want(source) {
			continue
		} else if l, ok := r.file(isErrors); ok {
			out = append(out, r.requests(l))
		} else {
			status = "off"
		}
	}
	if want(management.CaddyLogs) {
		out = append(out, r.caddy)
	}
	if want(management.CronSource) {
		out = append(out, r.cron)
	}
	if name == management.AllLogs {
		status = "ok"
	}
	return out, status
}

func requestSource(isErrors bool) string {
	if isErrors {
		return management.ErrorLogs
	}
	return management.AccessLogs
}

// file finds the log of the requests or of their errors. What a log that is off
// has left behind stays readable until it is old.
func (r *siteReader) file(isErrors bool) (inventory.SiteLogs, bool) {
	for _, l := range r.files {
		if l.Errors == isErrors {
			return l, l.Writing || r.left(l)
		}
	}
	return inventory.SiteLogs{}, false
}

// maxLogDays is how far back a page offers days of a source without an own
// setting.
const maxLogDays = 400

// days says for each source how many days there are to choose from, with today.
func (r *siteReader) days(ctx context.Context, now time.Time) (map[string]int, error) {
	out := map[string]int{}
	for _, isErrors := range []bool{false, true} {
		l, ok := r.file(isErrors)
		out[requestSource(isErrors)] = l.Days
		if !ok {
			out[requestSource(isErrors)] = 0
		}
	}
	for _, source := range []string{management.ApplicationLogs, management.WorkerLogs, management.CaddyLogs, management.CronSource} {
		out[source] = 0
		readers, _ := r.sources(source)
		for _, read := range readers {
			first := now
			var err error
			if source == management.CaddyLogs {
				first, err = r.caddyStart(ctx, now)
			} else {
				err = read(ctx, logWindow{until: now}, func(row logRow) error {
					first = row.at
					return errLogEnd
				})
			}
			if err != nil && !errors.Is(err, errLogEnd) {
				return nil, err
			}
			days := int(dayOf(now).Sub(dayOf(first))/(24*time.Hour)) + 1
			out[source] = max(out[source], min(days, maxLogDays))
		}
	}
	return out, nil
}

func dayOf(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

// matches looks only at what the page shows. A search must not find a secret
// that is hidden.
func (l logRow) matches(search string) bool {
	return search == "" || strings.Contains(strings.ToLower(l.status+" "+l.text), strings.ToLower(search))
}

func (l logRow) shown() management.LogRow {
	return management.LogRow{Time: l.at.UTC().Format(time.RFC3339Nano), Source: l.source, Status: l.status, Text: l.text}
}

// newestRows keeps the newest rows within two limits, in whatever order they
// come. The budget counts the size of the text in an answer.
type newestRows struct {
	limit, budget int
	rows          rowHeap
	size, count   int
	more          bool
	dropped, cut  time.Time
}

type countedRow struct {
	logRow
	number, size int
}

type rowHeap []countedRow

func (h rowHeap) Len() int { return len(h) }
func (h rowHeap) Less(i, j int) bool {
	if c := h[i].at.Compare(h[j].at); c != 0 {
		return c < 0
	}
	return h[i].number < h[j].number
}
func (h rowHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *rowHeap) Push(v any)   { *h = append(*h, v.(countedRow)) }
func (h *rowHeap) Pop() any {
	last := len(*h) - 1
	v := (*h)[last]
	(*h)[last] = countedRow{}
	*h = (*h)[:last]
	return v
}

func (n *newestRows) add(row logRow) {
	if n.done(row.at) && row.at.Before(n.dropped) {
		return
	}
	text, _ := json.Marshal(row.text)
	n.count++
	heap.Push(&n.rows, countedRow{row, n.count, len(text)})
	n.size += len(text)
	for len(n.rows) > n.limit || n.size > n.budget {
		old := heap.Pop(&n.rows).(countedRow)
		n.size -= old.size
		n.more, n.dropped = true, old.at
	}
}

// done reports that a line of this time, or an older one, has no place left.
func (n *newestRows) done(at time.Time) bool { return n.more && !at.After(n.dropped) }

// result is the page, oldest first, and the time before which the next one
// ends. Lines of one moment are never split across two pages, unless they
// alone fill a page.
func (n *newestRows) result() (out []logRow, before time.Time) {
	rows := slices.Clone(n.rows)
	slices.SortFunc(rows, func(a, b countedRow) int { return cmp.Or(a.at.Compare(b.at), a.number-b.number) })
	for _, r := range rows {
		if r.at.After(n.cut) {
			out = append(out, r.logRow)
		}
	}
	for n.more && len(out) > 0 && out[0].at.Equal(n.dropped) && !out[len(out)-1].at.Equal(n.dropped) {
		out = out[1:]
	}
	switch {
	case n.more && len(out) > 0:
		before = out[0].at
	case n.more && n.dropped.After(n.cut):
		before = n.dropped // One line alone was too large for a page.
	case !n.cut.IsZero():
		before = n.cut.Add(1)
	}
	return out, before
}

// pageTime is when a page stops to open further files. The next page goes on
// there.
var pageTime = 2500 * time.Millisecond

// searchTime leaves the agent a moment to answer within its own limit.
const searchTime = 4 * time.Second

// ManagementLogSearch reads one page of a source, or of all in one order of
// time. A zero before means that the day has no older lines.
func (m SiteManager) ManagementLogSearch(ctx context.Context, id string, q management.LogQuery, until, now time.Time) (out management.LogRows, before time.Time, err error) {
	out.Rows = []management.LogRow{}
	r, err := m.siteReader(ctx, id)
	if err != nil {
		return out, before, err
	}
	ctx, cancel := context.WithTimeout(ctx, searchTime)
	defer cancel()
	if q.Cursor == "" {
		if out.Sources, err = r.days(ctx, now); err != nil {
			return out, before, slowLogs(ctx, err)
		}
	}
	sources, status := r.sources(q.Source)
	out.Status = status
	page := &newestRows{limit: q.Lines, budget: management.LogBytes}
	started := time.Now()
	w := logWindow{since: q.Start(), until: until, done: page.done, late: func(at time.Time) bool {
		// Every page has to end before the last one did.
		if time.Since(started) < pageTime || !at.Add(1).Before(until) {
			return false
		}
		if at.After(page.cut) {
			page.cut = at
		}
		return true
	}}
	for _, read := range sources {
		if err = read(ctx, w, func(row logRow) error {
			if row.matches(q.Search) {
				page.add(row)
			}
			return nil
		}); err != nil {
			return out, before, slowLogs(ctx, err)
		}
	}
	if q.Source == management.ApplicationLogs && r.missing {
		out.Status = "missing"
	}
	rows, before := page.result()
	for _, row := range rows {
		out.Rows = append(out.Rows, row.shown())
	}
	return out, before, nil
}

func slowLogs(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return agent.Refusal("logs_slow")
	}
	return err
}
