// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
)

func TestContainerObservation(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, ServerID: "host", ID: "site", Candidate: site.Candidate{ID: "job", ContainerID: "id", Port: 32000, ImageID: "imageid", Image: "image"}}
	opts := createOptions(s, "net", "32000")
	c := container.InspectResponse{ID: "id", Config: opts.Config, HostConfig: opts.HostConfig, State: &container.State{Status: "exited"}, Image: "imageid"}
	if r, err := runtimeState(s, c); err != nil || r.State != "stopped" {
		t.Fatal(r, err)
	}
	c.HostConfig.PortBindings[backend(s)][0].HostPort = "32100"
	if _, err := runtimeState(s, c); err == nil {
		t.Fatal("accepted port drift")
	}
	c.HostConfig.PortBindings[backend(s)][0].HostPort = "32000"
	c.Config.Labels["dev.keelstead.site"] = "different"
	if _, err := runtimeState(s, c); err == nil {
		t.Fatal("accepted a different site")
	}
}

func TestLogFrames(t *testing.T) {
	var frames, out bytes.Buffer
	frame := func(stream stdcopy.StdType, s string) {
		frames.Write([]byte{byte(stream), 0, 0, 0})
		frames.Write(binary.BigEndian.AppendUint32(nil, uint32(len(s))))
		frames.WriteString(s)
	}
	for _, s := range []string{"entry\x1b\nAuthoriz", "ation: Bearer dont-print\n", "https://user:pass@host\n", strings.Repeat("a", 65537) + "\n", "last"} {
		frame(stdcopy.Stdout, s)
	}
	frame(stdcopy.Stderr, "error\n")
	if err := copyLogs(&frames, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "entry\n[redacted]\n[redacted]\n[redacted]\nerror\nlast\n" {
		t.Fatal("incorrect stream filtering")
	}
}

func TestLogPage(t *testing.T) {
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	at := func(s int) string { return day.Add(time.Duration(s) * time.Second).Format(time.RFC3339Nano) }
	read := func(limit, budget int, until time.Time, lines ...string) ([]LogLine, bool) {
		t.Helper()
		var frames bytes.Buffer
		for i, s := range lines {
			stream := stdcopy.Stdout
			if i%3 == 2 {
				stream = stdcopy.Stderr
			}
			// Split frames mid-line, as Docker may.
			for _, part := range []string{s[:len(s)/2], s[len(s)/2:] + "\n"} {
				frames.Write([]byte{byte(stream), 0, 0, 0})
				frames.Write(binary.BigEndian.AppendUint32(nil, uint32(len(part))))
				frames.WriteString(part)
			}
		}
		p := &logPage{since: day, until: until, limit: limit, budget: budget, mask: []string{"s3cret-value"}}
		if err := demux(&frames, &logLines{each: p.add(false)}, &logLines{each: p.add(true)}); err != nil {
			t.Fatal(err)
		}
		return p.result()
	}
	input := []string{
		day.Add(-time.Second).Format(time.RFC3339Nano) + " yesterday",
		at(1) + " started",
		at(2) + " password=hunter2",
		at(3) + " using s3cret-value",
		at(4) + " ready\x1b[0m",
		at(5) + " request one",
		at(5) + " request two",
		at(6) + " request three",
		at(9) + " after the window",
		"not a timestamp",
	}
	text := func(lines []LogLine) (out []string) {
		for _, l := range lines {
			out = append(out, l.Text)
		}
		return out
	}
	lines, more := read(100, 1<<20, day.Add(7*time.Second), input...)
	if more || !slices.Equal(text(lines), []string{"started", "[redacted]", "[redacted]", "ready[0m", "request one", "request two", "request three"}) {
		t.Fatal(more, text(lines))
	}
	if !lines[1].Stderr || lines[0].Stderr || !lines[0].Time.Equal(day.Add(time.Second)) {
		t.Fatal(lines)
	}
	// Two lines: the shared 5 s timestamp moves both to the next page.
	lines, more = read(2, 1<<20, day.Add(7*time.Second), input...)
	if !more || !slices.Equal(text(lines), []string{"request three"}) {
		t.Fatal(more, text(lines))
	}
	lines, more = read(3, 1<<20, day.Add(6*time.Second), input...)
	if !more || !slices.Equal(text(lines), []string{"ready[0m", "request one", "request two"}) {
		t.Fatal(more, text(lines))
	}
	// The byte budget cuts the page short.
	lines, more = read(100, len("request three"), day.Add(7*time.Second), input...)
	if !more || !slices.Equal(text(lines), []string{"request three"}) {
		t.Fatal(more, text(lines))
	}
	// The budget counts encoded bytes: "<tag>" is 15 bytes in JSON, so a
	// budget that fits both raw lines keeps only the newer one.
	lines, more = read(100, len("<tag>")+len("plain"), day.Add(7*time.Second), at(1)+" <tag>", at(2)+" plain")
	if !more || !slices.Equal(text(lines), []string{"plain"}) {
		t.Fatal(more, text(lines))
	}
	if n := encodedLen(`<a href="x">&</a>` + "\t"); n != 46 {
		t.Fatal("encoded length", n)
	}
}
