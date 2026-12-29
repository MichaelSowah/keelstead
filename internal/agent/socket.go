// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

type Message struct {
	Protocol int
	Version  string
	Action   string
	ID       string
	Input    *Request
	// CI goes with the action "ci" and the ID of the new job.
	CI *CIDeployment `json:",omitempty"`
}
type Reply struct {
	Protocol int
	Version  string
	Error    string  `json:",omitempty"`
	Job      *Job    `json:",omitempty"`
	Jobs     []Job   `json:",omitempty"`
	Status   *Status `json:",omitempty"`
}

func crossBuild(action string) bool {
	switch action {
	case "status", "pause", "cancel", "list", "get":
		return true
	}
	return false
}

func (q *Queue) handle(m Message) Reply {
	reply := Reply{Version: Version, Protocol: Protocol}
	if m.Protocol != Protocol || m.Version == "" {
		reply.Error = "incompatible agent protocol"
		return reply
	}
	if m.Version != Version && !crossBuild(m.Action) {
		reply.Error = "CLI and agent versions differ"
		return reply
	}
	if (m.Action == "submit") != (m.Input != nil) || (m.Action == "ci") != (m.CI != nil) || (m.Action == "ci" || m.Action == "get" || m.Action == "cancel" || m.Action == "ack" || m.Action == "ack-restored") != (m.ID != "") {
		reply.Error = "invalid operation parameters"
		return reply
	}
	var err error
	var job Job
	switch m.Action {
	case "status", "pause", "resume":
		if m.Action != "status" {
			err = q.pause(m.Action == "pause")
		}
		if err == nil {
			var s Status
			s, err = q.status()
			reply.Status = &s
		}
	case "submit":
		job, err = q.Submit(*m.Input)
	case "ci":
		job, err = q.SubmitCI(m.ID, *m.CI)
	case "get":
		job, err = q.lookup(m.ID)
	case "ack", "ack-restored":
		job, err = q.acknowledge(m.ID, m.Action == "ack-restored")
	case "cancel":
		job, err = q.Cancel(m.ID)
	case "list":
		reply.Jobs, err = q.history()
	default:
		reply.Error = "unsupported agent action"
		return reply
	}
	if err != nil {
		reply.Error = err.Error()
	} else if job.ID != "" {
		reply.Job = &job
	}
	return reply
}

func (q *Queue) respond(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	const limit = MaxInput + 4096
	data, err := io.ReadAll(io.LimitReader(conn, limit+1))
	defer clear(data)
	var msg Message
	reply := Reply{Version: Version, Protocol: Protocol, Error: "invalid agent request"}
	if err == nil && len(data) <= limit && Decode(data, &msg) == nil {
		reply = q.handle(msg)
	}
	_ = json.NewEncoder(conn).Encode(reply)
}

// Serve requires the singleton lock and a private owner-only parent directory.
// A stop closes admission first. The running operation has a separate context.
func (q *Queue) Serve(ctx context.Context, path string) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("unexpected agent socket path")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer l.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	done := make(chan error, 1)
	wg.Add(2)
	go func() { defer wg.Done(); <-ctx.Done(); q.stop(); l.Close() }()
	go func() { defer wg.Done(); done <- q.run(ctx); cancel() }()
	slots := make(chan struct{}, 16)
	for {
		conn, e := l.Accept()
		if e != nil {
			if ctx.Err() == nil {
				err = e
			}
			cancel()
			break
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() { defer wg.Done(); defer func() { <-slots }(); q.respond(conn) }()
		default:
			conn.Close()
		}
	}
	wg.Wait()
	return errors.Join(err, <-done)
}

// dial waits a moment for the socket. systemd reports the agent as started
// before it listens. Nothing was sent yet, so trying again is safe.
func dial(path string) (net.Conn, error) {
	for until := time.Now().Add(3 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c, err := net.DialTimeout("unix", path, 3*time.Second)
		if err == nil || !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) || time.Now().After(until) {
			return c, err
		}
	}
}

func Call(path string, m Message) (Reply, error) {
	var reply Reply
	if m.Protocol == 0 {
		m.Protocol = Protocol
	}
	c, err := dial(path)
	if err != nil {
		return reply, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if err = json.NewEncoder(c).Encode(m); err != nil {
		return reply, err
	}
	if err = c.(*net.UnixConn).CloseWrite(); err != nil {
		return reply, err
	}
	// A status reply includes a reason for every queued request. Keep the
	// individual request limit independent of this aggregate response.
	limit := int64(MaxInput)
	switch m.Action {
	case "status", "pause", "resume":
		limit = 16 << 20
	}
	if err = json.NewDecoder(io.LimitReader(c, limit)).Decode(&reply); err != nil {
		return reply, err
	}
	if reply.Protocol != m.Protocol {
		return reply, errors.New("incompatible agent protocol")
	}
	if reply.Version != m.Version && !crossBuild(m.Action) {
		return reply, errors.New("CLI and agent versions differ")
	}
	if reply.Error != "" {
		return reply, Answer(reply.Error)
	}
	return reply, nil
}

// Answer is an error that the agent itself sent. After every other error of Call
// nobody knows if it did what it was asked.
type Answer string

func (a Answer) Error() string { return string(a) }

// UnknownJob is its Answer for an ID that it never had.
const UnknownJob = Answer("sql: no rows in result set")
