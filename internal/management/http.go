// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"
)

type caddyListener struct {
	*net.UnixListener
	uid uint32
}

func (l caddyListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if peer(conn, l.uid) {
			return conn, nil
		}
		conn.Close()
	}
}

func handshake(path, version string) error {
	c, e := net.DialTimeout("unix", path, time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	u := c.(*net.UnixConn)
	if !peer(u, 0) {
		return errors.New("unexpected agent identity")
	}
	if e = u.SetDeadline(time.Now().Add(Deadline)); e != nil {
		return e
	}
	if e = json.NewEncoder(u).Encode(hello{Protocol, version}); e != nil {
		return e
	}
	if e = u.CloseWrite(); e != nil {
		return e
	}
	var r reply
	if json.NewDecoder(io.LimitReader(u, MaxFrame)).Decode(&r) != nil || r.Code != "inert" {
		return errors.New("agent unavailable or version mismatch")
	}
	return nil
}

// No login or host operations exist yet. The fixed response allows the
// operator to verify routing, peer authentication and protocol agreement.
func inert(ready func() error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" || r.URL.RequestURI() != "/api/v1/" || r.ContentLength != 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if ready() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"status":"inert"}`)
	})
}

func Run(ctx context.Context, version string) error {
	api, e := identity(account)
	if e != nil || os.Geteuid() != int(api.UID) || os.Getegid() != int(api.GID) {
		return errors.New("expected dedicated API account")
	}
	caddy, e := identity("caddy")
	if e != nil || caddy.UID == api.UID {
		return errors.New("expected distinct Caddy account")
	}
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("expected one systemd socket")
	}
	f := os.NewFile(3, "api")
	if f == nil {
		return errors.New("missing listener")
	}
	ln, e := net.FileListener(f)
	f.Close()
	if e != nil {
		return e
	}
	defer ln.Close()
	listener, ok := ln.(*net.UnixListener)
	if !ok || ln.Addr().String() != HTTP {
		return errors.New("unexpected management listener")
	}
	if err := isolated(); err != nil {
		return err
	}
	srv := http.Server{Handler: inert(func() error { return handshake(Control, version) }), ReadTimeout: Deadline, WriteTimeout: Deadline + 2*time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: MaxFrame}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	if err := srv.Serve(caddyListener{listener, caddy.UID}); err != http.ErrServerClosed {
		return err
	}
	return nil
}
