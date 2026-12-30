// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// logSettle keeps the last moment out of an export. Caddy may still be writing
// a line of it.
const logSettle = time.Second

// ManagementLogExport writes the matching lines of one day into a file without
// a name, which is gone when it is closed or when this program ends. Every
// source must be read to its end, or there is no file.
func (m SiteManager) ManagementLogExport(ctx context.Context, id string, q management.LogQuery, now time.Time) (*os.File, int64, error) {
	r, err := m.siteReader(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if err = backup.CheckSpace(ctx, backup.SpaceNeed{Path: m.host.data, Bytes: management.MaxLogExport}); err != nil {
		if errors.Is(err, backup.ErrSpace) {
			err = agent.Refusal("insufficient_storage")
		}
		return nil, 0, err
	}
	f, err := os.CreateTemp(m.host.data, "log-export-")
	if err != nil {
		return nil, 0, err
	}
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, 0, err
	}
	w := logWindow{since: q.Start(), until: q.Start().Add(24 * time.Hour)}
	if end := now.Add(-logSettle); end.Before(w.until) {
		w.until = end
	}
	size := &exportSize{out: f}
	if err = r.export(ctx, q, w, size); err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, size.n, nil
}

type exportSize struct {
	out io.Writer
	n   int64
}

func (e *exportSize) Write(b []byte) (int, error) {
	if e.n += int64(len(b)); e.n > management.MaxLogExport {
		return 0, agent.Refusal("export_too_large")
	}
	return e.out.Write(b)
}

func (r *siteReader) export(ctx context.Context, q management.LogQuery, w logWindow, dst io.Writer) error {
	out := bufio.NewWriterSize(dst, 256<<10)
	write := writeText
	if q.Format == "json" {
		write = writeJSON
	}
	sources, _ := r.sources(q.Source)
	if !w.since.Before(w.until) {
		sources = nil
	}
	n := 0
	for row, err := range merged(ctx, sources, w) {
		if err != nil {
			return err
		}
		if row.matches(q.Search) {
			if err = write(out, row, n); err != nil {
				return err
			}
			n++
		}
	}
	if q.Format == "json" {
		end := "\n]\n"
		if n == 0 {
			end = "[]\n"
		}
		if _, err := out.WriteString(end); err != nil {
			return err
		}
	}
	return out.Flush()
}

func writeText(out *bufio.Writer, row logRow, _ int) error {
	line := row.at.UTC().Format("2006-01-02 15:04:05.000") + " UTC " + management.LogNames[row.source]
	if row.status != "" {
		line += " " + row.status
	}
	_, err := out.WriteString(line + " " + row.text + "\n")
	return err
}

func writeJSON(out *bufio.Writer, row logRow, n int) error {
	start := ",\n"
	if n == 0 {
		start = "[\n"
	}
	shown := row.shown()
	shown.Source = management.LogNames[row.source]
	line, err := json.Marshal(shown)
	if err == nil {
		_, err = out.WriteString(start + string(line))
	}
	return err
}

// merged gives the rows of all sources in one order of time. Each source is in
// order already. The first error ends all of them.
func merged(ctx context.Context, sources []logSource, w logWindow) iter.Seq2[logRow, error] {
	type head struct {
		row  logRow
		next func() (logRow, error, bool)
	}
	return func(yield func(logRow, error) bool) {
		var heads []head
		for _, read := range sources {
			next, stop := iter.Pull2(rowsOf(ctx, read, w))
			defer stop()
			row, err, ok := next()
			if err != nil {
				yield(logRow{}, err)
				return
			}
			if ok {
				heads = append(heads, head{row, next})
			}
		}
		for len(heads) > 0 {
			first := 0
			for i := range heads {
				if heads[i].row.at.Before(heads[first].row.at) {
					first = i
				}
			}
			if !yield(heads[first].row, nil) {
				return
			}
			row, err, ok := heads[first].next()
			if err != nil {
				yield(logRow{}, err)
				return
			}
			if ok {
				heads[first].row = row
			} else {
				heads = append(heads[:first], heads[first+1:]...)
			}
		}
	}
}

func rowsOf(ctx context.Context, read logSource, w logWindow) iter.Seq2[logRow, error] {
	return func(yield func(logRow, error) bool) {
		err := read(ctx, w, func(row logRow) error {
			if !yield(row, nil) {
				return errLogEnd
			}
			return nil
		})
		if err != nil && !errors.Is(err, errLogEnd) {
			yield(logRow{}, err)
		}
	}
}
