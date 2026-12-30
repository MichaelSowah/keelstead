// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// Verify the saved identity and mapping even when the process has exited
// and Docker is no longer reporting a live network binding.
func runtimeState(s site.Site, c container.InspectResponse) (site.Runtime, error) {
	var r site.Runtime
	a := s.Candidate
	if c.ID == "" || c.ID != a.ContainerID || c.Config == nil || c.Config.Tty || !owned(s, c.Config.Labels) ||
		c.Config.Image != a.Image || c.Image == "" || c.Image != a.ImageID || c.State == nil || c.HostConfig == nil ||
		a.Port == 0 || len(c.HostConfig.PortBindings) != 1 || c.HostConfig.PublishAllPorts {
		return r, errors.New("container identity or configuration mismatch")
	}
	if err := verifyContents(s, c); err != nil {
		return r, err
	}
	saved := c.HostConfig.PortBindings[backend(s)]
	if len(saved) != 1 || saved[0].HostIP != loopback || saved[0].HostPort != strconv.Itoa(int(a.Port)) {
		return r, errors.New("saved port mapping changed")
	}
	switch {
	case c.State.Dead:
		r.State = "dead"
	case c.State.Paused:
		r.State = "paused"
	case c.State.Restarting:
		r.State = "restarting"
	case c.State.Running:
		if port, err := binding(s, c); err != nil || port != a.Port {
			return r, errors.New("live port mapping changed")
		}
		r.State = "running"
		if n := c.HostConfig.Memory; n > 0 && n%(1<<20) == 0 {
			r.MemoryMiB = n >> 20
		}
		r.StartedAt, _ = time.Parse(time.RFC3339Nano, c.State.StartedAt)
	case c.State.Status == "exited" || c.State.Status == "created":
		r.State = "stopped"
	default:
		return r, errors.New("unexpected container state")
	}
	return r, nil
}

func (d *Docker) Inspect(ctx context.Context, s site.Site) (site.Runtime, error) {
	res, err := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return site.Runtime{State: "missing"}, nil
	}
	if err != nil {
		return site.Runtime{}, errors.New("cannot inspect container")
	}
	return runtimeState(s, res.Container)
}

func (d *Docker) Stop(ctx context.Context, s site.Site) error {
	timeout := s.Candidate.Grace()
	if _, err := d.api.ContainerStop(ctx, s.Candidate.ContainerID, client.ContainerStopOptions{Timeout: &timeout}); err != nil {
		return errors.New("cannot stop container")
	}
	return nil
}

func (d *Docker) Logs(ctx context.Context, s site.Site, tail int, follow bool, out io.Writer, mask []string) error {
	stream, err := d.api.ContainerLogs(ctx, s.Candidate.ContainerID, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(tail), Follow: follow,
	})
	if err != nil {
		return errors.New("cannot open container logs")
	}
	defer stream.Close()
	return copyLogs(stream, out, mask...)
}

// Filter complete lines, including fields split across Docker frames.
// Keep the streams separate until complete lines can be written.
var sensitive = regexp.MustCompile("(?i)(authorization|cookie|password|passwd|token|secret|api[-_]?key|private[-_ ]?key|bearer |://[^ /]+:[^ /]+@)")

type logLines struct {
	mask     []string
	out      io.Writer
	buf      []byte
	overflow bool
	// each, when set, receives every complete line in place of out.
	each func(raw []byte, overflow bool) error
}

// redact strips control characters and replaces a line that is too long,
// looks sensitive or holds one of the site's secret values.
func redact(raw []byte, overflow bool, mask []string) string {
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, string(raw))
	if overflow || sensitive.MatchString(line) {
		return "[redacted]"
	}
	for _, v := range mask {
		if v != "" && (strings.Contains(line, v) || bytes.Contains(raw, []byte(v))) {
			return "[redacted]"
		}
	}
	return line
}

func (w *logLines) flush() error {
	var err error
	if w.each != nil {
		err = w.each(w.buf, w.overflow)
	} else {
		_, err = io.WriteString(w.out, redact(w.buf, w.overflow, w.mask)+"\n")
	}
	w.buf = w.buf[:0]
	w.overflow = false
	return err
}

func (w *logLines) Write(b []byte) (int, error) {
	total := len(b)
	for len(b) > 0 {
		part, rest, newline := bytes.Cut(b, []byte{'\n'})
		if len(w.buf)+len(part) > 64<<10 {
			w.overflow = true
		}
		if !w.overflow {
			w.buf = append(w.buf, part...)
		}
		if newline {
			if err := w.flush(); err != nil {
				return total - len(b), err
			}
		}
		b = rest
	}
	return total, nil
}

func copyLogs(src io.Reader, out io.Writer, mask ...string) error {
	return demux(src, &logLines{out: out, mask: mask}, &logLines{out: out, mask: mask})
}

func demux(src io.Reader, stdout, stderr *logLines) error {
	if _, err := stdcopy.StdCopy(stdout, stderr, src); err != nil {
		return errors.New("cannot read container logs")
	}
	for _, w := range []*logLines{stdout, stderr} {
		if len(w.buf) > 0 || w.overflow {
			if err := w.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// LogLine is one redacted line of container output.
type LogLine struct {
	Time   time.Time
	Stderr bool
	Text   string
}

// LogPage reads the container's output from since up to, not including,
// until and keeps the newest lines that fit both limits, oldest first.
// Docker applies its tail before until, so the window is read in full; the
// local log driver keeps at most two 5 MiB files. More reports older lines in
// the window. Lines sharing a timestamp are never split across pages. The
// budget counts JSON-encoded text, the size that crosses the management
// socket.
func (d *Docker) LogPage(ctx context.Context, s site.Site, since, until time.Time, limit, budget int, mask []string) (lines []LogLine, more bool, err error) {
	stream, err := d.api.ContainerLogs(ctx, s.Candidate.ContainerID, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Timestamps: true,
		Since: unixArg(since), Until: unixArg(until),
	})
	if err != nil {
		return nil, false, errors.New("cannot open container logs")
	}
	defer stream.Close()
	p := &logPage{since: since, until: until, limit: limit, budget: budget, mask: mask}
	if err = demux(stream, &logLines{each: p.add(false)}, &logLines{each: p.add(true)}); err != nil {
		return nil, false, err
	}
	lines, more = p.result()
	return lines, more, nil
}

func unixArg(t time.Time) string { return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond()) }

type logPage struct {
	since, until  time.Time
	limit, budget int
	mask          []string
	kept          []LogLine
	head, bytes   int
	more          bool
	dropped       time.Time
}

// logLine reads one line with its time in front, or reports that it has none.
func logLine(raw []byte, stderr, overflow bool, mask []string) (LogLine, bool) {
	stamp, rest, ok := bytes.Cut(raw, []byte{' '})
	t, err := time.Parse(time.RFC3339Nano, string(stamp))
	if !ok && len(raw) > 0 || err != nil {
		return LogLine{}, false
	}
	return LogLine{Time: t.UTC(), Stderr: stderr, Text: redact(rest, overflow, mask)}, true
}

func (p *logPage) add(stderr bool) func([]byte, bool) error {
	return func(raw []byte, overflow bool) error {
		line, ok := logLine(raw, stderr, overflow, p.mask)
		if !ok || line.Time.Before(p.since) || !line.Time.Before(p.until) {
			return nil
		}
		p.kept = append(p.kept, line)
		p.bytes += encodedLen(line.Text)
		for len(p.kept)-p.head > p.limit || p.bytes > p.budget {
			old := p.kept[p.head]
			p.kept[p.head] = LogLine{}
			p.head++
			p.bytes -= encodedLen(old.Text)
			p.more, p.dropped = true, old.Time
		}
		if p.head > 4096 && p.head > len(p.kept)/2 {
			p.kept = append([]LogLine(nil), p.kept[p.head:]...)
			p.head = 0
		}
		return nil
	}
}

// LogRows gives each line of the container of a site, or of one of its workers,
// from since up to, not including, until. The error of each ends it. It fails
// when the container is gone at the end, because its last lines may be missing.
func (d *Docker) LogRows(ctx context.Context, s site.Site, p *site.Process, since, until time.Time, mask []string, each func(LogLine) error) error {
	id := s.Candidate.ContainerID
	if p != nil {
		var state string
		var err error
		if id, state, err = d.process(ctx, s, *p); err != nil && !errors.Is(err, errPausedProcess) {
			return err
		} else if state == "missing" {
			return nil
		}
	}
	opts := client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Timestamps: true, Until: unixArg(until)}
	if !since.IsZero() {
		opts.Since = unixArg(since)
	}
	stream, err := d.api.ContainerLogs(ctx, id, opts)
	if err != nil {
		return errors.New("cannot open container logs")
	}
	defer stream.Close()
	var ended error
	add := func(stderr bool) *logLines {
		return &logLines{each: func(raw []byte, overflow bool) error {
			line, ok := logLine(raw, stderr, overflow, mask)
			if !ok || line.Time.Before(since) || !line.Time.Before(until) {
				return nil
			}
			ended = each(line)
			return ended
		}}
	}
	if err = demux(stream, add(false), add(true)); ended != nil {
		return ended
	}
	if err != nil {
		return err
	}
	if _, err = d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{}); err != nil {
		return errors.New("the container went away while its log was read")
	}
	return nil
}

// encodedLen is the size of s inside a JSON string. Escaping can make it up
// to six times the raw length, as for <, > and &.
func encodedLen(s string) int {
	b, _ := json.Marshal(s)
	return len(b) - 2
}

func (p *logPage) result() ([]LogLine, bool) {
	lines := p.kept[p.head:]
	slices.SortStableFunc(lines, func(a, b LogLine) int { return a.Time.Compare(b.Time) })
	// The next page ends before the oldest line kept here, so drop kept
	// lines that share a timestamp with a dropped one: they come next time.
	for p.more && len(lines) > 0 && lines[0].Time.Equal(p.dropped) && !lines[len(lines)-1].Time.Equal(p.dropped) {
		lines = lines[1:]
	}
	return lines, p.more
}

// UploadMount verifies ownership before reading the effective bind, including
// the case where a process was started more recently than the web release.
func (d *Docker) UploadMount(ctx context.Context, s site.Site, p *site.Process, dir string) string {
	s.Candidate = s.Active
	id := s.Active.ContainerID
	if p != nil {
		id = processName(s, *p)
	}
	r, e := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if e != nil {
		return "unknown"
	}
	if p != nil {
		if state, e := processState(s, *p, r.Container); e != nil || state != "running" {
			return "unknown"
		}
	} else if live, e := runtimeState(s, r.Container); e != nil || live.State != "running" {
		return "unknown"
	}
	for _, m := range r.Container.Mounts {
		if m.Destination == "/uploads" {
			if m.Source == dir && m.RW && m.Type == "bind" {
				return "mounted"
			}
			return "unknown"
		}
	}
	return "pending"
}
