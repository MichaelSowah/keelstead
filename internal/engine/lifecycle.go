// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"regexp"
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
	timeout := 15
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
}

func (w *logLines) flush() error {
	line := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, string(w.buf))
	if w.overflow || sensitive.MatchString(line) {
		line = "[redacted]"
	}
	for _, v := range w.mask {
		if v != "" && (strings.Contains(line, v) || bytes.Contains(w.buf, []byte(v))) {
			line = "[redacted]"
			break
		}
	}
	w.buf = w.buf[:0]
	w.overflow = false
	_, err := io.WriteString(w.out, line+"\n")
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
	stdout, stderr := &logLines{out: out, mask: mask}, &logLines{out: out, mask: mask}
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
