// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
)

// The runner starts every command of a site in a container of its own, made
// from the image of one version. All it knows is on the container, so it can
// go on after a restart of the agent: the owner, the use and the time limit.

const (
	useLabel   = "dev.keelstead.command"
	limitLabel = "dev.keelstead.limit"

	// stopGrace is the time between the stop signal and the end.
	stopGrace = 10 * time.Second
	// runLimit is the limit of keelstead site run and of a migration.
	runLimit = 15 * time.Minute
	maxLimit = 24 * time.Hour
	// timedOut is the status that timeout(1) uses. It replaces the 0 of a
	// command that ends politely when its time is over: it did not finish.
	timedOut = 124
	notFound = 127
)

// CommandRun is one run. ID is the ID of its open record, which must exist
// before the container does. The version is in Candidate of the site.
type CommandRun struct {
	ID string
	// Use says what the run belongs to, such as run, deploy or cron.
	Use  string
	Args []string
	// Network joins the bridge of the version's web container. Without it
	// the command has no network, and reaches a database through its socket.
	Network bool
	Limit   time.Duration
}

type CommandState string

const (
	CommandMissing CommandState = "missing"
	// CommandCreated has a container that never started.
	CommandCreated CommandState = "created"
	CommandRunning CommandState = "running"
	CommandDone    CommandState = "done"
)

type CommandResult struct {
	State CommandState
	// Code is the exit status. It is -1 until the command is done. Docker
	// also reports 255 when it lost the program, such as in a power failure.
	// PHP uses 255 for a fatal error, so only a caller that did not wait all
	// the time has to doubt it.
	Code              int
	Started, Finished time.Time
	// TimedOut means that the limit was over, whatever the status says.
	TimedOut bool
}

// Status is the exit status to record, or -1.
func (r CommandResult) Status() int {
	if r.TimedOut && r.Code == 0 {
		return timedOut
	}
	return r.Code
}

var (
	ErrProgramMissing = errors.New("the version does not contain the program of the command")
	ErrCommandLimit   = errors.New("the command reached its time limit and was stopped")
	errCommandOwner   = errors.New("cannot verify one-off container identity")
)

func (r CommandRun) validate() error {
	if r.ID == "" || !site.ValidGroup(r.Use) || len(r.Args) == 0 || r.Args[0] == "" || r.Limit <= 0 || r.Limit > maxLimit {
		return errors.New("invalid application command")
	}
	return nil
}

// own is the site as the labels and the name of the run see it.
func (r CommandRun) own(s site.Site) site.Site {
	s.Candidate = site.Candidate{ID: r.ID, Image: s.Candidate.Image, ImageID: s.Candidate.ImageID, Folder: s.Candidate.Folder, Tree: s.Candidate.Tree}
	return s
}

func runOptions(s site.Site, run CommandRun, env site.Environment, bridge string) client.ContainerCreateOptions {
	opts := commandOptions(run.own(s), env, run.Args)
	opts.Config.Labels[useLabel] = run.Use
	opts.Config.Labels[limitLabel] = run.Limit.String()
	// The first process of a container ignores a signal that it does not
	// handle. Behind a small init the stop signal ends any program.
	opts.HostConfig.Init = new(true)
	opts.Config.StopSignal = "SIGTERM"
	if len(env.Input) > 0 {
		opts.Config.AttachStdin, opts.Config.OpenStdin, opts.Config.StdinOnce = true, true, true
	}
	opts.HostConfig.NetworkMode = container.NetworkMode(bridge)
	if s.Isolated() && bridge != "none" {
		opts.HostConfig.DNS = append(opts.HostConfig.DNS, loopback)
	}
	return opts
}

// StartCommand returns ErrProgramMissing when nothing has run. After any other
// error the state of the container decides.
func (d *Docker) StartCommand(ctx context.Context, s site.Site, env site.Environment, run CommandRun) error {
	if err := run.validate(); err != nil {
		return err
	}
	if s.Allows(s.Candidate.Image) != nil {
		return errors.New("invalid application command")
	}
	s = s.As(s.Candidate)
	if err := d.checkMemory(ctx, s); err != nil {
		return err
	}
	dir, err := d.folderPath(ctx, s)
	if err != nil {
		return err
	}
	bridge := "none"
	if run.Network {
		n, err := d.productionBridge(ctx, s)
		if err != nil {
			return err
		}
		bridge = n.ID
	}
	opts := runOptions(s, run, env, bridge)
	applyCommandFolder(s, &opts, dir)
	if err = applyContents(s, &opts); err != nil {
		return err
	}
	if err = d.applyHome(ctx, s, &opts); err != nil {
		return err
	}
	result, err := d.api.ContainerCreate(ctx, opts)
	if err != nil || result.ID == "" || len(result.Warnings) != 0 {
		return containerError(err, "cannot create one-off container")
	}
	own := run.own(s)
	own.Candidate.ContainerID = result.ID
	r, err := d.api.ContainerInspect(ctx, result.ID, client.ContainerInspectOptions{})
	if err != nil {
		return errors.New("cannot inspect one-off container")
	}
	if err = verifyRun(own, r.Container, bridge); err != nil {
		return err
	}
	if err = d.verifyCommandFolder(ctx, result.ID, opts.Config.WorkingDir); err != nil {
		return err
	}
	// What cannot be verified is not missing. Then the start decides.
	if d.program(ctx, r.Container, run.Args[0]) == absent {
		return errors.Join(ErrProgramMissing, d.RemoveCommand(context.WithoutCancel(ctx), s, run))
	}
	if err = checkAvailable(s); err != nil {
		return err
	}
	var in client.ContainerAttachResult
	if len(env.Input) > 0 {
		if in, err = d.api.ContainerAttach(ctx, result.ID, client.ContainerAttachOptions{Stream: true, Stdin: true}); err != nil {
			return errors.New("cannot reach the input of a one-off command")
		}
		defer in.Close()
	}
	if _, err = d.api.ContainerStart(ctx, result.ID, client.ContainerStartOptions{}); err != nil {
		return containerError(err, "cannot start one-off command")
	}
	if len(env.Input) > 0 {
		// Without all of its input the command fails by itself.
		_ = in.Conn.SetDeadline(time.Now().Add(30 * time.Second))
		if _, err = in.Conn.Write(env.Input); err == nil {
			_ = in.CloseWrite()
		}
	}
	return nil
}

// command inspects the container of a run and checks its owner. It does not
// compare the folders: only what starts a container does. A caller that reads
// the end of a run, or stops it, often knows only the site, and that can have
// another version by then.
func (d *Docker) command(ctx context.Context, s site.Site, run CommandRun) (container.InspectResponse, CommandResult, error) {
	own := run.own(s)
	r, err := d.api.ContainerInspect(ctx, name(own), client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return r.Container, CommandResult{State: CommandMissing, Code: -1}, nil
	}
	if err != nil {
		return r.Container, CommandResult{}, errors.New("cannot inspect one-off command")
	}
	c := r.Container
	if c.ID == "" || strings.TrimPrefix(c.Name, "/") != name(own) || c.Config == nil || !owned(own, c.Config.Labels) || c.HostConfig == nil || c.State == nil {
		return c, CommandResult{}, errCommandOwner
	}
	result, err := commandResult(c)
	return c, result, err
}

func commandResult(c container.InspectResponse) (CommandResult, error) {
	r := CommandResult{Code: -1}
	r.Started, _ = time.Parse(time.RFC3339Nano, c.State.StartedAt)
	switch {
	case c.State.Running || c.State.Paused || c.State.Restarting:
		r.State = CommandRunning
		return r, nil
	case c.State.Status == "created":
		r.State, r.Started = CommandCreated, time.Time{}
		return r, nil
	case c.State.Status != "exited" || c.State.ExitCode < 0 || c.State.ExitCode > 255:
		return r, errors.New("unknown one-off container state")
	}
	r.State, r.Code = CommandDone, c.State.ExitCode
	r.Finished, _ = time.Parse(time.RFC3339Nano, c.State.FinishedAt)
	limit := commandLimit(c)
	r.TimedOut = limit > 0 && r.Finished.Sub(r.Started) >= limit
	return r, nil
}

// commandLimit is 0 for a container made before limits were written on it.
func commandLimit(c container.InspectResponse) time.Duration {
	limit, err := time.ParseDuration(c.Config.Labels[limitLabel])
	if err != nil || limit <= 0 || limit > maxLimit {
		return 0
	}
	return limit
}

// InspectCommand tells how far a run is, without waiting.
func (d *Docker) InspectCommand(ctx context.Context, s site.Site, run CommandRun) (CommandResult, error) {
	_, r, err := d.command(ctx, s, run)
	return r, err
}

// WaitCommand waits until the container has stopped, and stops it at its own
// limit. It works for a run that an earlier agent started. A cancelled context
// leaves the command running, because an agent that stops must not end it. A
// context whose time is over ends the command as its limit does.
func (d *Docker) WaitCommand(ctx context.Context, s site.Site, run CommandRun) (CommandResult, error) {
	for failed := 0; ; {
		c, r, err := d.command(ctx, s, run)
		switch {
		case ctx.Err() != nil:
			if errors.Is(ctx.Err(), context.Canceled) {
				return CommandResult{State: CommandRunning, Code: -1}, ctx.Err()
			}
			return d.overdue(ctx, s, run)
		case errors.Is(err, errCommandOwner):
			return r, err
		case err != nil:
			// Docker may be restarting. Its answer is worth half a minute.
			if failed++; failed > 60 {
				return r, err
			}
			pause(ctx, 500*time.Millisecond)
			continue
		case r.State != CommandRunning:
			return r, nil
		}
		failed = 0
		limit := commandLimit(c)
		if limit == 0 {
			limit = runLimit
		}
		left := limit - time.Since(r.Started)
		if left <= 0 {
			return d.StopCommand(ctx, s, run)
		}
		wait, cancel := context.WithTimeout(ctx, min(left, limit))
		w := d.api.ContainerWait(wait, c.ID, client.ContainerWaitOptions{})
		select {
		case <-w.Result:
		case <-w.Error:
			// Also the limit. The state of the container decides, not Docker's reply.
			pause(wait, 500*time.Millisecond)
		}
		cancel()
	}
}

// overdue stops a command because the caller has no more time.
func (d *Docker) overdue(ctx context.Context, s site.Site, run CommandRun) (CommandResult, error) {
	r, err := d.InspectCommand(context.WithoutCancel(ctx), s, run)
	if err != nil || r.State != CommandRunning {
		return r, err
	}
	r, err = d.StopCommand(ctx, s, run)
	r.TimedOut = r.State == CommandDone
	return r, err
}

func pause(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

// StopCommand sends the stop signal, waits 10 seconds and ends the command. It
// returns without an error only when the container no longer runs, and it goes
// on when the context has ended.
func (d *Docker) StopCommand(ctx context.Context, s site.Site, run CommandRun) (CommandResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace+20*time.Second)
	defer cancel()
	c, r, err := d.command(ctx, s, run)
	if err != nil || r.State != CommandRunning {
		return r, err
	}
	if err = d.endContainer(ctx, c.ID); err != nil {
		return r, err
	}
	_, r, err = d.command(ctx, s, run)
	return r, err
}

func (d *Docker) endContainer(ctx context.Context, id string) error {
	running := func() bool {
		r, err := d.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		return !errdefs.IsNotFound(err) && (err != nil || r.Container.State == nil || r.Container.State.Running)
	}
	seconds := int(stopGrace / time.Second)
	_, err := d.api.ContainerStop(ctx, id, client.ContainerStopOptions{Signal: "SIGTERM", Timeout: &seconds})
	if err != nil && running() {
		_, _ = d.api.ContainerKill(ctx, id, client.ContainerKillOptions{Signal: "SIGKILL"})
	}
	for range 20 {
		if !running() {
			return nil
		}
		pause(ctx, 250*time.Millisecond)
	}
	return errors.New("the command did not stop; it still runs")
}

// CommandOutput returns the last 64 KiB with the secrets masked as in the logs
// of the site, and whether something before it is missing.
func (d *Docker) CommandOutput(ctx context.Context, s site.Site, run CommandRun, mask []string) (string, bool, error) {
	c, r, err := d.command(ctx, s, run)
	if err != nil || r.State == CommandMissing {
		return "", false, err
	}
	var t tail
	err = d.commandLogs(ctx, c.ID, "all", &t, mask)
	text, cut := t.last()
	return text, cut, err
}

func (d *Docker) commandLogs(ctx context.Context, id, lines string, out io.Writer, mask []string) error {
	stream, err := d.api.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: lines})
	if err != nil {
		return errors.New("cannot read application output")
	}
	defer stream.Close()
	return copyLogs(stream, out, maskLines(mask)...)
}

// maskLines adds the lines of a secret such as a private key. The output is
// filtered line by line, so the whole value would never match.
func maskLines(mask []string) []string {
	out := append([]string{}, mask...)
	for _, v := range mask {
		if !strings.Contains(v, "\n") {
			continue
		}
		for line := range strings.Lines(v) {
			if line = strings.TrimSpace(line); len(line) >= 8 {
				out = append(out, line)
			}
		}
	}
	return out
}

const maxOutput = 64 << 10

// tail keeps the end of what is written to it, in whole lines.
type tail struct {
	buf []byte
	cut bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 4*maxOutput {
		t.trim()
	}
	return len(p), nil
}

func (t *tail) trim() {
	if len(t.buf) <= maxOutput {
		return
	}
	rest := t.buf[len(t.buf)-maxOutput:]
	if t.buf[len(t.buf)-maxOutput-1] != '\n' {
		_, rest, _ = bytes.Cut(rest, []byte{'\n'})
	}
	t.buf, t.cut = append(t.buf[:0], rest...), true
}

func (t *tail) last() (string, bool) {
	t.trim()
	return string(t.buf), t.cut
}

// RemoveCommand never removes a running command.
func (d *Docker) RemoveCommand(ctx context.Context, s site.Site, run CommandRun) error {
	own := run.own(s)
	own.Candidate.Step = "command"
	return d.Remove(ctx, own)
}

// LeftCommand is a container of the runner, found by its labels.
type LeftCommand struct {
	Container, ID, SiteID, Use string
	server                     string
}

// LeftCommands lists the containers of all runs on this server, also those
// that run now. The caller compares them with its open records.
func (d *Docker) LeftCommands(ctx context.Context, server string) ([]LeftCommand, error) {
	filters := make(client.Filters).Add("label", "dev.keelstead.server="+server).Add("label", useLabel)
	list, err := d.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, errors.New("cannot list command containers")
	}
	var out []LeftCommand
	for _, c := range list.Items {
		l := LeftCommand{c.ID, c.Labels["dev.keelstead.candidate"], c.Labels["dev.keelstead.site"], c.Labels[useLabel], server}
		if c.ID == "" || c.Labels["dev.keelstead.server"] != server || l.Use == "" || uuid.Validate(l.ID) != nil {
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

// EndCommand stops and removes a container that has no open record. It checks
// the labels again on the container with this ID.
func (d *Docker) EndCommand(ctx context.Context, l LeftCommand) error {
	r, err := d.api.ContainerInspect(ctx, l.Container, client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	c := r.Container
	if err != nil || c.ID != l.Container || c.Config == nil || c.State == nil {
		return errCommandOwner
	}
	for k, v := range map[string]string{"dev.keelstead.server": l.server, "dev.keelstead.site": l.SiteID, "dev.keelstead.candidate": l.ID, useLabel: l.Use} {
		if v == "" || c.Config.Labels[k] != v {
			return errCommandOwner
		}
	}
	if c.State.Running {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace+20*time.Second)
		defer cancel()
		if err = d.endContainer(ctx, c.ID); err != nil {
			return err
		}
	}
	if _, err = d.api.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return errors.New("cannot remove the command container; run keelstead site reconcile")
	}
	return nil
}

// CheckProgram looks for the program of a command in the running web container
// of the version in Candidate. It returns nothing, program_missing or
// image_unverified. What the program does with its words is its own matter.
func (d *Docker) CheckProgram(ctx context.Context, s site.Site, args []string) string {
	c, ok := d.runningRelease(ctx, s)
	if !ok || len(args) == 0 {
		return unverified
	}
	if code := d.program(ctx, c, args[0]); code != absent {
		return code
	}
	return "program_missing"
}
