// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package management defines the optional unprivileged API boundary.
// No queue commands or generic agent message types cross this socket.
package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	ControlDir = "/run/keelstead-control"
	HTTPDir    = "/run/keelstead-http"
	Control    = ControlDir + "/api.sock"
	HTTP       = HTTPDir + "/api.sock"
	account    = "keelstead-api"
	MaxFrame   = 16 << 10
	Deadline   = 5 * time.Second
	Protocol   = 1
)

type Identity struct{ UID, GID uint32 }

func identity(name string) (Identity, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return Identity{}, err
	}
	if name == account {
		groups, e := u.GroupIds()
		if e != nil || len(groups) != 1 || groups[0] != u.Gid {
			return Identity{}, errors.New("API account requires only its primary group")
		}
	}

	g, err := user.LookupGroup(name)
	if err != nil || u.Gid != g.Gid {
		return Identity{}, errors.New("unexpected primary group for " + name)
	}
	uid, e := strconv.ParseUint(u.Uid, 10, 32)
	gid, f := strconv.ParseUint(u.Gid, 10, 32)
	if e != nil || f != nil || uid == 0 || gid == 0 {
		return Identity{}, errors.New("invalid identity for " + name)
	}
	return Identity{uint32(uid), uint32(gid)}, nil
}

func checkNode(path string, mode os.FileMode, gid uint32) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	owner := st.Sys().(*syscall.Stat_t)
	if st.Mode() != mode || owner.Uid != 0 || owner.Gid != gid {
		return errors.New("unexpected ownership or mode for " + path)
	}
	return nil
}

func CheckParts() (Identity, error) {
	api, e := identity(account)
	if e != nil {
		return api, e
	}
	c, e := identity("caddy")
	if e != nil {
		return api, e
	}
	if api.UID == c.UID || api.GID == c.GID {
		return api, errors.New("API and Caddy require separate identities")
	}
	if e = checkNode(ControlDir, os.ModeDir|0710, api.GID); e != nil {
		return api, e
	}
	return api, checkNode(HTTPDir, os.ModeDir|0710, c.GID)
}

func CheckSockets() error {
	a, err := CheckParts()
	if err != nil {
		return err
	}
	c, err := identity("caddy")
	if err != nil {
		return err
	}
	if err = checkNode(HTTP, os.ModeSocket|0660, c.GID); err != nil {
		return err
	}
	return checkNode(Control, os.ModeSocket|0660, a.GID)
}

// Step A supports only a version handshake. Unknown fields, including an
// action or a queue payload, cannot be interpreted by a privileged handler.
type hello struct {
	Protocol int
	Version  string
}
type reply struct{ Code string }

func respond(c *net.UnixConn, version string) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(Deadline))
	data, err := io.ReadAll(io.LimitReader(c, MaxFrame+1))
	defer clear(data)
	if err != nil || len(data) > MaxFrame {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var h hello
	result := reply{"incompatible"}
	if dec.Decode(&h) == nil && dec.Decode(new(any)) == io.EOF && h == (hello{Protocol, version}) {
		result.Code = "inert"
	}
	_ = json.NewEncoder(c).Encode(result)
}

func listen(path string, api Identity) (*net.UnixListener, error) {
	if e := checkNode(filepath.Dir(path), os.ModeDir|0710, api.GID); e != nil {
		return nil, e
	}
	if e := checkNode(path, os.ModeSocket|0660, api.GID); e == nil {
		if e = os.Remove(path); e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	ln, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return nil, e
	}
	if e = os.Chown(path, 0, int(api.GID)); e == nil {
		e = os.Chmod(path, 0660)
	}
	if e != nil {
		ln.Close()
		return nil, e
	}
	return ln, nil
}

func serve(ctx context.Context, ln *net.UnixListener, uid uint32, version string) error {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	slots := make(chan struct{}, 8)
	for {
		c, e := ln.AcceptUnix()
		if e != nil {
			return e
		}
		if !peer(c, uid) {
			c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); respond(c, version) }()
		default:
			c.Close()
		}
	}
}

// Run independently of the root CLI accept loop, the queue and the writer.
// Missing optional components leave the CLI and running jobs alone.
func Watch(ctx context.Context, version string, enabled func() bool) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if enabled() {
			if api, err := CheckParts(); err == nil {
				if ln, err := listen(Control, api); err == nil {
					watchListener(ctx, ln, api, version, ticker.C, enabled)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func watchListener(parent context.Context, ln *net.UnixListener, api Identity, version string, ticks <-chan time.Time, enabled func() bool) {
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = serve(ctx, ln, api.UID, version)
	}()
	defer func() { stop(); <-done }()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticks:
			if !enabled() {
				return
			}
			current, err := CheckParts()
			if err != nil || current != api || checkNode(Control, os.ModeSocket|0660, api.GID) != nil {
				return
			}
		}
	}
}
