// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Wait is how long a change waits for an answer. The timer unit has the same.
const Wait = 2 * time.Minute

const (
	folder    = "/var/lib/keelstead/firewall"
	undoFile  = folder + "/undo.json"
	undone    = folder + "/undone"
	undoUnit  = "keelstead-firewall-undo.service"
	undoTimer = "keelstead-firewall-undo.timer"
)

// pending is a change that waits. It stands on the disk before anything
// changes, so that a stopped agent or a restarted server can take it back.
type pending struct {
	// Boot and Since measure the time without the clock, which can be set.
	Boot   string           `json:"boot"`
	Since  float64          `json:"since"`
	Before state            `json:"before"`
	After  state            `json:"after"`
	SSH    []int            `json:"ssh"`
	Peers  []netip.AddrPort `json:"peers"`
}

func (s Service) lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(s.path(folder), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(s.path(folder+"/lock"), os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s Service) waiting() (*pending, error) {
	b, err := os.ReadFile(s.path(undoFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var p pending
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", undoFile, err)
	}
	return &p, nil
}

func (s Service) keep(p pending) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.write(undoFile, b)
}

// write leaves either the old file or the whole new one, also after a power cut.
func (s Service) write(name string, b []byte) error {
	path := s.path(name)
	f, err := os.CreateTemp(filepath.Dir(path), ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return s.sync()
}

func (s Service) sync() error {
	d, err := os.Open(s.path(folder))
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (s Service) settled() error {
	if err := os.Remove(s.path(undoFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.sync()
}

// uptime says which start of the server this is and how long it runs.
func (s Service) uptime() (boot string, up float64, err error) {
	b, err := os.ReadFile(s.path("/proc/sys/kernel/random/boot_id"))
	if err != nil {
		return "", 0, err
	}
	text, err := os.ReadFile(s.path("/proc/uptime"))
	if err != nil {
		return "", 0, err
	}
	first, _, _ := strings.Cut(string(text), " ")
	up, err = strconv.ParseFloat(strings.TrimSpace(first), 64)
	return strings.TrimSpace(string(b)), up, err
}

func (s Service) left(p pending) time.Duration {
	boot, up, err := s.uptime()
	if err != nil || boot != p.Boot {
		return 0
	}
	return max(0, Wait-time.Duration((up-p.Since)*float64(time.Second)))
}

// guarded makes a change that could close the way in. The timer runs and the
// old state is on the disk before UFW hears anything.
func (s Service) guarded(ctx context.Context, before, after state, ssh []int) error {
	p := pending{Before: before, After: after, SSH: ssh}
	var err error
	if p.Boot, p.Since, err = s.uptime(); err != nil {
		return err
	}
	// Enabled, the service also takes the change back while the server starts.
	if _, err = s.call(ctx, systemctl, "enable", undoUnit); err == nil {
		_, err = s.call(ctx, systemctl, "restart", undoTimer)
	}
	if err != nil {
		return errors.Join(Units, err)
	}
	// If the agent stops in between, these are the ones that prove nothing.
	if p.Peers, err = s.peers(ctx, ssh); err != nil {
		return errors.Join(Failed, err)
	}
	if err = s.keep(p); err != nil {
		return errors.Join(Failed, err)
	}
	err = s.reach(ctx, after)
	if err == nil {
		// A connection that starts from here on has passed the new rules.
		p.Peers, err = s.peers(ctx, ssh)
	}
	if err == nil {
		err = s.keep(p)
	}
	if err == nil {
		return nil
	}
	limit, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Without the old state, the timer stays and tries again.
	if undo := s.restore(limit, p); undo != nil {
		return errors.Join(Failed, err, undo)
	}
	return errors.Join(Failed, err)
}

// restore brings back what the change took and takes away what it brought.
// Rules that somebody made or removed in the terminal meanwhile stay so.
func (s Service) restore(ctx context.Context, p pending) error {
	now, _, err := s.read(ctx)
	if err != nil {
		return err
	}
	to := state{On: now.On, Incoming: now.Incoming, Outgoing: now.Outgoing,
		V4: merged(now.V4, p.Before.V4, p.After.V4), V6: merged(now.V6, p.Before.V6, p.After.V6)}
	if now.On == p.After.On {
		to.On = p.Before.On
	}
	if now.Incoming == p.After.Incoming {
		to.Incoming = p.Before.Incoming
	}
	if now.Outgoing == p.After.Outgoing {
		to.Outgoing = p.Before.Outgoing
	}
	if err = s.reach(ctx, to); err != nil {
		return err
	}
	if err = s.settled(); err != nil {
		return err
	}
	_, _ = s.call(ctx, systemctl, "stop", "--no-block", undoTimer)
	return nil
}

func merged(now, before, after []tuple) []tuple {
	out := slices.DeleteFunc(slices.Clone(now), func(t tuple) bool {
		return slices.Contains(after, t) && !slices.Contains(before, t)
	})
	for i, t := range before {
		if slices.Contains(after, t) || slices.ContainsFunc(out, func(x tuple) bool { return x.match() == t.match() }) {
			continue
		}
		at := len(out)
		for _, later := range before[i+1:] {
			if n := slices.Index(out, later); n >= 0 {
				at = n
				break
			}
		}
		out = slices.Insert(out, at, t)
	}
	return out
}

// Settle keeps the change that waits, or takes it back now.
func (s Service) Settle(ctx context.Context, keep bool) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.waiting()
	if err != nil {
		return err
	}
	if p == nil {
		return Gone
	}
	if !keep {
		if err = s.restore(ctx, *p); err != nil {
			return errors.Join(Failed, err)
		}
		return nil
	}
	if s.left(*p) == 0 {
		return Gone
	}
	if ok, err := s.reachable(ctx, *p); err != nil {
		return err
	} else if !ok {
		return Reconnect
	}
	// The change counts as kept once this file is gone.
	if err = s.settled(); err != nil {
		return err
	}
	_, _ = s.call(ctx, systemctl, "stop", undoTimer)
	return nil
}

// reachable says whether the operator can come back. A connection from before
// the change goes on even if the new rules would refuse it, so that it still
// answers proves nothing. One address that was connected by SSH before needs a
// rule that lets it in, or a connection made after the change. Not each of them:
// strangers who try passwords are connected too.
func (s Service) reachable(ctx context.Context, p pending) (bool, error) {
	now, _, err := s.read(ctx)
	if err != nil {
		return false, err
	}
	peers, err := s.peers(ctx, p.SSH)
	if err != nil {
		return false, err
	}
	var old, back []netip.Addr
	for _, c := range peers {
		if slices.Contains(p.Peers, c) {
			old = append(old, c.Addr())
		} else {
			back = append(back, c.Addr())
		}
	}
	if len(old) > 0 {
		return slices.ContainsFunc(old, func(a netip.Addr) bool {
			return slices.Contains(back, a) || slices.ContainsFunc(p.SSH, func(port int) bool { return now.open(a, port) })
		}), nil
	}
	if len(back) > 0 {
		return true, nil
	}
	// Without SSH, the browser comes through the web server.
	for _, a := range []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")} {
		if p.Before.open(a, 443) && !now.open(a, 443) {
			return false, nil
		}
	}
	return true, nil
}

// open goes through the rules as UFW does. A rule with more conditions than
// the page knows never counts as open.
func (a state) open(from netip.Addr, port int) bool {
	list := a.V4
	if from.Is6() {
		list = a.V6
	}
	for _, t := range list {
		if !t.covers("tcp", port) || t.from().IsValid() && !t.from().Contains(from) {
			continue
		}
		if t.blocks() {
			return false
		}
		if t.allows() && t.whole() {
			return true
		}
	}
	return !a.On || a.Incoming == "allow"
}

// Undo is the work of the unit: it takes back a change nobody confirmed. The
// unit runs again after an error, so a change that still has time is one.
func (s Service) Undo(ctx context.Context) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.waiting()
	if err != nil || p == nil {
		return err
	}
	if left := s.left(*p); left > 0 {
		return fmt.Errorf("the change has %s left for an answer", left.Round(time.Second))
	}
	// The agent reads this note for the audit trail.
	if err = s.write(undone, nil); err != nil {
		return err
	}
	return s.restore(ctx, *p)
}

// Undone reports once that the server took a change back by itself, and when.
func (s Service) Undone() (at time.Time, ok bool) {
	if p, err := s.waiting(); err != nil || p != nil {
		return at, false
	}
	info, err := os.Stat(s.path(undone))
	if err != nil {
		return at, false
	}
	return info.ModTime(), os.Remove(s.path(undone)) == nil
}
