// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// commandDocker keeps containers whose program runs until something ends it.
type commandDocker struct {
	*testing.T
	mu       sync.Mutex
	live     map[string]*container.InspectResponse
	end      map[string]chan struct{}
	bridge   network.Inspect
	programs []string
	deaf     bool // ignores the stop signal
	polite   bool // ends with 0 after the stop signal
	run      time.Duration
	code     int
	output   []byte
	input    chan string // What the attached command read, whole.
	signals  []string
}

func (f *commandDocker) finish(id string, code int) {
	c := f.live[id]
	if c.State.Running {
		c.State = &container.State{Status: "exited", ExitCode: code, StartedAt: c.State.StartedAt, FinishedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		close(f.end[id])
	}
}

func (f *commandDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path[strings.Index(r.URL.Path[1:], "/")+1:]
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	missing := func() {
		w.WriteHeader(http.StatusNotFound)
		write(map[string]string{"message": "missing"})
	}
	switch {
	case strings.HasPrefix(path, "/networks/"):
		write(f.bridge)
		return
	case path == "/containers/json":
		items := []container.Summary{}
		for id, c := range f.live {
			items = append(items, container.Summary{ID: id, Names: []string{c.Name}, Labels: c.Config.Labels, State: c.State.Status})
		}
		write(items)
		return
	case path == "/containers/create":
		var body struct {
			container.Config
			HostConfig *container.HostConfig
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.Error(err)
		}
		id := "id-" + r.URL.Query().Get("name")
		f.live[id] = &container.InspectResponse{ID: id, Name: "/" + r.URL.Query().Get("name"), Image: "verified", Config: &body.Config, HostConfig: body.HostConfig, State: &container.State{Status: "created"}}
		f.end[id] = make(chan struct{})
		write(map[string]any{"Id": id})
		return
	}
	key, op, _ := strings.Cut(strings.TrimPrefix(path, "/containers/"), "/")
	id := ""
	for k, c := range f.live {
		if k == key || c.Name == "/"+key {
			id = k
		}
	}
	if id == "" {
		missing()
		return
	}
	c := f.live[id]
	switch {
	case r.Method == "DELETE":
		if c.State.Running {
			f.Error("removed a running command")
		}
		delete(f.live, id)
		w.WriteHeader(http.StatusNoContent)
	case op == "json":
		write(c)
	case op == "archive":
		name, mode := r.URL.Query().Get("path"), os.FileMode(0755)
		if name == "/bin" || name == "/app" {
			mode |= os.ModeDir
		} else if !slices.Contains(f.programs, name) {
			missing()
			return
		}
		raw, _ := json.Marshal(map[string]any{"mode": mode})
		w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(raw))
	case op == "attach":
		q := r.URL.Query()
		if q.Get("stdin") != "1" || q.Get("stdout") == "1" || c.State.Running || !c.Config.OpenStdin || !c.Config.StdinOnce {
			f.Error("attached in another way", q, c.State.Status)
		}
		conn, in, err := w.(http.Hijacker).Hijack()
		if err != nil {
			f.Error(err)
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n"))
		go func() {
			raw, _ := io.ReadAll(in)
			conn.Close()
			f.input <- string(raw)
		}()
	case op == "start":
		c.State = &container.State{Status: "running", Running: true, StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		if f.run > 0 {
			time.AfterFunc(f.run, func() { f.mu.Lock(); defer f.mu.Unlock(); f.finish(id, f.code) })
		}
		w.WriteHeader(http.StatusNoContent)
	case op == "wait":
		end := f.end[id]
		f.mu.Unlock()
		select {
		case <-end:
		case <-r.Context().Done():
		}
		f.mu.Lock()
		if c := f.live[id]; c != nil {
			write(map[string]any{"StatusCode": c.State.ExitCode})
		}
	case op == "stop":
		q := r.URL.Query()
		f.signals = append(f.signals, q.Get("signal")+" "+q.Get("t"))
		switch {
		case f.deaf:
			f.finish(id, 137)
		case f.polite:
			f.finish(id, 0)
		default:
			f.finish(id, 143)
		}
		w.WriteHeader(http.StatusNoContent)
	case op == "logs":
		_, _ = w.Write(f.output)
	default:
		f.Errorf("unexpected request %s %s", r.Method, path)
	}
}

func frame(stream byte, text string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(text)))
	return append(h, text...)
}

const versionID = "0d6e1f0e-4b3b-4f6d-9d4c-2f4a5b6c7d8e"

func newCommandDocker(t *testing.T) (*commandDocker, *Docker, site.Site) {
	t.Helper()
	s := site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Type: "docker", Port: 8080}, Repository: "registry.test/shop",
		Candidate: site.Candidate{ID: versionID, Image: "registry.test/shop@sha256:" + strings.Repeat("a", 64), ImageID: "verified"}}
	bridge, err := bridgeName(s)
	if err != nil {
		t.Fatal(err)
	}
	f := &commandDocker{T: t, live: map[string]*container.InspectResponse{}, end: map[string]chan struct{}{}, programs: []string{"/bin/php"}}
	f.bridge.ID, f.bridge.Driver, f.bridge.Labels = "bridge-id", "bridge", labels(s)
	f.bridge.Options = map[string]string{"com.docker.network.bridge.name": bridge}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	memory, real := filepath.Join(t.TempDir(), "meminfo"), meminfo
	if err = os.WriteFile(memory, []byte("MemTotal: 8000000 kB\nMemAvailable: 8000000 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meminfo = memory
	t.Cleanup(func() { meminfo = real })
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	return f, &Docker{api: api}, s
}

func oneRun() CommandRun {
	return CommandRun{ID: uuid.NewString(), Use: "deploy", Args: []string{"php", "glueful", "a b", "$(id)"}, Network: true, Limit: time.Minute}
}

var pathOnly = site.Environment{Values: []string{"PATH=/bin"}}

func TestCommandContainer(t *testing.T) {
	f, d, s := newCommandDocker(t)
	for _, staging := range []bool{false, true} {
		for _, joined := range []bool{false, true} {
			if s.EnvironmentName = "production"; staging {
				s.EnvironmentName = "staging"
			}
			f.bridge.Labels = labels(s)
			bridge, _ := bridgeName(s)
			f.bridge.Options["com.docker.network.bridge.name"] = bridge
			run := oneRun()
			run.Network = joined
			env := pathOnly
			for k, v := range s.StagingControls() {
				env.Values = append(slices.Clone(env.Values), k+"="+v)
			}
			if err := d.StartCommand(t.Context(), s, env, run); err != nil {
				t.Fatal(staging, joined, err)
			}
			c := f.live["id-keelstead-"+run.ID]
			h, l := c.HostConfig, c.Config.Labels
			want := "none"
			if joined {
				want = "bridge-id"
			}
			if string(h.NetworkMode) != want || !slices.Equal(c.Config.Entrypoint, run.Args[:1]) || !slices.Equal(c.Config.Cmd, run.Args[1:]) {
				t.Error("network or words", h.NetworkMode, c.Config.Entrypoint, c.Config.Cmd)
			}
			if c.Config.User != "65532:65532" || !h.ReadonlyRootfs || h.Privileged || !slices.Equal(h.CapDrop, []string{"ALL"}) || len(h.PortBindings) != 0 || h.RestartPolicy.Name != "no" || !*h.Init {
				t.Errorf("%+v", h)
			}
			if (len(h.DNS) == 1) != (staging && joined) {
				t.Error("resolver of a staging command", h.DNS)
			}
			if l[useLabel] != "deploy" || l["dev.keelstead.role"] != "" || l["dev.keelstead.candidate"] != run.ID || l["dev.keelstead.site"] != s.ID {
				t.Error(l)
			}
		}
	}
	// A bridge of another version is not joined.
	f.bridge.Labels["dev.keelstead.candidate"] = "other"
	if err := d.StartCommand(t.Context(), s, pathOnly, oneRun()); err == nil || len(f.live) != 4 {
		t.Error("joined another network", err)
	}
}

// The input reaches the command and is nowhere in the description of its container.
func TestCommandInput(t *testing.T) {
	f, d, s := newCommandDocker(t)
	f.input = make(chan string, 1)
	env := pathOnly
	env.Input = []byte("a secret line\n")
	run := oneRun()
	if err := d.StartCommand(t.Context(), s, env, run); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-f.input:
		if got != "a secret line\n" {
			t.Fatalf("%q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the input never ended")
	}
	raw, err := json.Marshal(f.live["id-keelstead-"+run.ID])
	if err != nil || strings.Contains(string(raw), "secret line") {
		t.Fatal(string(raw), err)
	}
	// Every other command has none.
	other := oneRun()
	if err = d.StartCommand(t.Context(), s, pathOnly, other); err != nil {
		t.Fatal(err)
	}
	if c := f.live["id-keelstead-"+other.ID].Config; c.OpenStdin || c.AttachStdin || c.StdinOnce {
		t.Fatalf("%+v", c)
	}
}

func TestCommandResult(t *testing.T) {
	f, d, s := newCommandDocker(t)
	f.run, f.code = 50*time.Millisecond, 3
	run := oneRun()
	if r, err := d.InspectCommand(t.Context(), s, run); err != nil || r.State != CommandMissing || r.Code != -1 {
		t.Fatal(r, err)
	}
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	r, err := d.WaitCommand(t.Context(), s, run)
	if err != nil || r.State != CommandDone || r.Status() != 3 || r.TimedOut || !r.Finished.After(r.Started) || len(f.signals) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	// The end is there for a later agent, until the container is removed.
	if again, err := d.WaitCommand(t.Context(), s, run); err != nil || again != r {
		t.Fatalf("%+v %v", again, err)
	}
	if err = d.RemoveCommand(t.Context(), s, run); err != nil || len(f.live) != 0 {
		t.Fatal(err)
	}
	if err = d.RemoveCommand(t.Context(), s, run); err != nil {
		t.Fatal("removing twice", err)
	}
	f.programs = nil
	if err = d.StartCommand(t.Context(), s, pathOnly, run); !errors.Is(err, ErrProgramMissing) || len(f.live) != 0 {
		t.Fatal("started a command without its program", err)
	}
	for _, bad := range []CommandRun{{}, {ID: "a", Use: "run", Args: []string{"a"}}, {ID: "a", Use: "a b", Args: []string{"a"}, Limit: 1}, {ID: "a", Use: "run", Limit: 1}, {ID: "a", Use: "run", Args: []string{"a"}, Limit: 25 * time.Hour}} {
		if err = d.StartCommand(t.Context(), s, pathOnly, bad); err == nil {
			t.Errorf("started %+v", bad)
		}
	}
}

func TestCommandLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		deaf, polite bool
		code, status int
	}{"signal": {code: 143, status: 143}, "ignores the signal": {deaf: true, code: 137, status: 137}, "ends with 0": {polite: true, status: timedOut}} {
		t.Run(name, func(t *testing.T) {
			f, d, s := newCommandDocker(t)
			f.deaf, f.polite = tc.deaf, tc.polite
			run := oneRun()
			run.Limit = 300 * time.Millisecond
			if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
				t.Fatal(err)
			}
			// The next agent does not know the limit. The container does.
			run.Limit = time.Hour
			r, err := d.WaitCommand(t.Context(), s, run)
			if err != nil || r.State != CommandDone || !r.TimedOut || r.Code != tc.code || r.Status() != tc.status {
				t.Fatalf("%+v %v", r, err)
			}
			if !slices.Equal(f.signals, []string{"SIGTERM 10"}) {
				t.Fatal(f.signals)
			}
		})
	}
}

// A command has the memory of its version. The one of keelstead site run
// belongs to none, and has what is saved for the site.
func TestCommandMemory(t *testing.T) {
	f, d, s := newCommandDocker(t)
	s.MemoryMiB = 384
	for _, limit := range []int64{0, 640} {
		s.Candidate.Serving.MemoryMiB = limit
		run := oneRun()
		if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
			t.Fatal(err)
		}
		if h := f.live["id-keelstead-"+run.ID].HostConfig; h.Memory != cmp.Or(limit, 384)<<20 || h.MemorySwap != h.Memory {
			t.Error(limit, h.Memory>>20)
		}
	}
}

func TestCommandContext(t *testing.T) {
	f, d, s := newCommandDocker(t)
	run := oneRun()
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if r, err := d.WaitCommand(ctx, s, run); !errors.Is(err, context.Canceled) || r.State != CommandRunning || len(f.signals) != 0 {
		t.Fatal("an agent that stops must leave the command alone", r, err)
	}
	// Someone presses Stop while another waits.
	time.AfterFunc(100*time.Millisecond, func() { _, _ = d.StopCommand(ctx, s, run) })
	if r, err := d.WaitCommand(t.Context(), s, run); err != nil || r.Status() != 143 || r.TimedOut {
		t.Fatalf("%+v %v", r, err)
	}
	run = oneRun()
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	short, end := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer end()
	if r, err := d.WaitCommand(short, s, run); err != nil || !r.TimedOut || r.State != CommandDone {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestCommandOutput(t *testing.T) {
	f, d, s := newCommandDocker(t)
	f.run = time.Millisecond
	run := oneRun()
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WaitCommand(t.Context(), s, run); err != nil {
		t.Fatal(err)
	}
	mask := []string{"synthetic-value", "first-line-of-key\nsecond-line-of-key\n"}
	f.output = slices.Concat(frame(1, "one synthetic-"), frame(2, "an error\n"), frame(1, "value\nsecond-line-of-key\nplain"))
	text, cut, err := d.CommandOutput(t.Context(), s, run, mask)
	if err != nil || cut || text != "an error\n[redacted]\n[redacted]\nplain\n" {
		t.Fatalf("%q %v %v", text, cut, err)
	}
	// What a terminal would obey is gone before anything keeps or prints it, by
	// the same filter as for keelstead site logs and keelstead site run.
	f.output = frame(1, "\x1b]0;title\x07a\x1b[2Jb\rc\u009b1m\td\x9b\n")
	want := "]0;titlea[2Jbc1m\td\uFFFD\n"
	if text, _, err = d.CommandOutput(t.Context(), s, run, nil); err != nil || text != want {
		t.Fatalf("%q %v", text, err)
	}
	f.output = nil
	for range 40 {
		f.output = append(f.output, frame(1, strings.Repeat(strings.Repeat("x", 99)+"\n", 200))...)
	}
	f.output = append(f.output, frame(1, "the end\n")...)
	text, cut, err = d.CommandOutput(t.Context(), s, run, mask)
	if err != nil || !cut || len(text) > 64<<10 || len(text) < 64<<10-200 || !strings.HasSuffix(text, "\nthe end\n") || len(text[:strings.Index(text, "\n")]) != 99 {
		t.Fatal(len(text), cut, err)
	}
	if text, _, err = d.CommandOutput(t.Context(), s, oneRun(), nil); err != nil || text != "" {
		t.Fatal(text, err)
	}
}

// Command keeps what keelstead site run and the migrations expect.
func TestCommandForSiteRun(t *testing.T) {
	f, d, s := newCommandDocker(t)
	f.run, f.code, f.output = time.Millisecond, 9, frame(1, "hel\x1blo\a\n")
	s.Candidate.ID = uuid.NewString()
	var out strings.Builder
	if code, err := d.Command(t.Context(), s, pathOnly, []string{"php"}, &out); code != 9 || err != nil || out.String() != "hello\n" {
		t.Fatal(code, err, out.String())
	}
	if code, err := d.CommandExit(t.Context(), s); code != 9 || err != nil {
		t.Fatal(code, err)
	}
	s.Candidate.ID = uuid.NewString()
	if code, err := d.Command(t.Context(), s, pathOnly, []string{"none"}, io.Discard); code != 127 || !errors.Is(err, ErrProgramMissing) {
		t.Fatal(code, err)
	}
	if code, err := d.CommandExit(t.Context(), s); code != -1 || err != nil {
		t.Fatal(code, err)
	}
	// A killed program left this one. It is over its limit.
	f.run, f.polite = 0, true
	run := CommandRun{ID: s.Candidate.ID, Use: "run", Args: []string{"php"}, Limit: 200 * time.Millisecond}
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	if code, err := d.CommandExit(t.Context(), s); code != -1 || err == nil {
		t.Fatal("cleaned up a running command", code, err)
	}
	time.Sleep(250 * time.Millisecond)
	if code, err := d.CommandExit(t.Context(), s); code != timedOut || err != nil {
		t.Fatal(code, err)
	}
}

func TestLeftCommands(t *testing.T) {
	f, d, s := newCommandDocker(t)
	run := oneRun()
	if err := d.StartCommand(t.Context(), s, pathOnly, run); err != nil {
		t.Fatal(err)
	}
	other := func(id string, change func(map[string]string)) {
		c := *f.live["id-keelstead-"+run.ID]
		config := *c.Config
		config.Labels = map[string]string{}
		for k, v := range c.Config.Labels {
			config.Labels[k] = v
		}
		change(config.Labels)
		c.ID, c.Name, c.Config = id, "/"+id, &config
		f.live[id], f.end[id] = &c, make(chan struct{})
	}
	other("elsewhere", func(l map[string]string) { l["dev.keelstead.server"] = "other" })
	other("worker", func(l map[string]string) { delete(l, useLabel) })
	left, err := d.LeftCommands(t.Context(), "host")
	if err != nil || len(left) != 1 || left[0].ID != run.ID || left[0].SiteID != "site" || left[0].Use != "deploy" {
		t.Fatal(left, err)
	}
	wrong := left[0]
	wrong.Container = "worker"
	if d.EndCommand(t.Context(), wrong) == nil || len(f.signals) != 0 {
		t.Fatal("stopped a container of something else")
	}
	if err = d.EndCommand(t.Context(), left[0]); err != nil || len(f.live) != 2 || len(f.signals) != 1 {
		t.Fatal(err, f.signals)
	}
	if err = d.EndCommand(t.Context(), left[0]); err != nil {
		t.Fatal("ending twice", err)
	}
}

func TestCheckProgram(t *testing.T) {
	f, d, s := newCommandDocker(t)
	s.Candidate.ContainerID, s.Candidate.Port = "web", 32768
	opts := createOptions(s, "bridge-id", "32768")
	opts.Config.Env, opts.Config.WorkingDir = pathOnly.Values, "/app"
	f.live["web"] = &container.InspectResponse{ID: "web", Name: "/web", Image: "verified", State: &container.State{Running: true, Status: "running"}, Config: opts.Config, HostConfig: opts.HostConfig,
		NetworkSettings: &container.NetworkSettings{Ports: opts.HostConfig.PortBindings}}
	f.programs = []string{"/bin/php", "/app/deploy"}
	for line, want := range map[string]string{"php glueful": "", "node a.js": "program_missing", "./deploy": "", "/app/deploy": "", "./gone": "program_missing", "/uploads/x": unverified, "": unverified} {
		if got := d.CheckProgram(t.Context(), s, strings.Fields(line)); got != want {
			t.Errorf("%q: %q", line, got)
		}
	}
	f.live["web"].Image = "other"
	if got := d.CheckProgram(t.Context(), s, []string{"php"}); got != unverified {
		t.Error("another image", got)
	}
}
