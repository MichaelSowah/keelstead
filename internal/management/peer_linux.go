// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"errors"
	"log"
	"net"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func peer(c *net.UnixConn, uid uint32) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = e == nil && cred.Uid == uid
	})
	return err == nil && ok
}

// These negative checks are part of startup, in the service's own namespaces.
// Do not connect to a service or read files. Fail closed on unexpected access.
func isolated() error {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}
	for _, s := range []string{"NoNewPrivs:\t1\n", "CapEff:\t0000000000000000\n", "CapBnd:\t0000000000000000\n"} {
		if !strings.Contains(string(data), s) {
			return errors.New("unexpected API service privileges")
		}
	}
	log.Print("isolation: no new privileges, effective and bounding capability sets empty")

	for _, family := range []int{unix.AF_INET, unix.AF_INET6} {
		fd, e := unix.Socket(family, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if e == nil {
			unix.Close(fd)
			return errors.New("unexpected IP socket capability")
		}
		if e != unix.EAFNOSUPPORT && e != unix.EPERM {
			return e
		}
	}
	log.Print("isolation: IPv4 and IPv6 socket creation denied (Caddy admin 2019, PostgreSQL TCP 5432)")
	for _, path := range []string{"/run/docker.sock", "/run/postgresql/.s.PGSQL.5432", "/run/mysqld/mysqld.sock", "/run/keelstead/agent.sock", "/var/lib/keelstead/queue.db", "/var/lib/keelstead/keelstead.db", "/etc/keelstead/keelstead.yaml", "/etc/keelstead/key-v1", "/etc/keelstead/key-v2", "/var/lib/caddy/.local"} {
		e := unix.Access(path, unix.F_OK)
		if e != unix.EACCES && e != unix.ENOENT {
			return errors.New("unexpected path visibility: " + path)
		}
		log.Printf("isolation: %s inaccessible (%v)", path, e)
	}
	return nil
}
