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
	"strings"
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

// dialAgent connects to a socket of the agent, which runs as root.
func dialAgent(path string) *net.UnixConn {
	c, e := net.DialTimeout("unix", path, time.Second)
	if e != nil {
		return nil
	}
	u := c.(*net.UnixConn)
	if !peer(u, 0) {
		u.Close()
		return nil
	}
	return u
}

func exchange(path, version string, req *Request) Response {
	u := dialAgent(path)
	if u == nil {
		return Response{Code: "unavailable"}
	}
	defer u.Close()
	return roundTrip(u, version, req)
}

// roundTrip sends one request and reads the reply. A request fits in
// MaxFrame; a reply may be up to MaxReply.
func roundTrip(u *net.UnixConn, version string, req *Request) Response {
	failure := Response{Code: "unavailable"}
	if u.SetDeadline(time.Now().Add(Deadline)) != nil {
		return failure
	}
	if json.NewEncoder(u).Encode(hello{Protocol, version, req}) != nil || u.CloseWrite() != nil {
		return failure
	}
	var r Response
	if json.NewDecoder(io.LimitReader(u, MaxReply)).Decode(&r) != nil {
		return failure
	}
	return r
}

// Keep the zero-data probe for Caddy startup checks.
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

// Keep the existing API router independent of the public, data-free shell.
func managementHTTP(api, pages http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			api.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		pages.ServeHTTP(w, r)
	})
}

// newServer has the limits of every address. Only relayPart gives itself longer.
func newServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadTimeout: Deadline, WriteTimeout: Deadline + 2*time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: MaxFrame}
}

func Run(ctx context.Context, version string, pages http.Handler) error {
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
	call := func(r *Request) Response { return exchange(Control, version, r) }
	send := func(w http.ResponseWriter, r *Request) (Response, bool) {
		u := dialAgent(Parts)
		if u == nil {
			return Response{Code: "unavailable"}, false
		}
		defer u.Close()
		return relayPart(u, version, w, r)
	}
	srv := newServer(previewHTTP(call, managementHTTP(sessionHTTP(call, send), pages)))
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	if err := srv.Serve(caddyListener{listener, caddy.UID}); err != http.ErrServerClosed {
		return err
	}
	return nil
}
