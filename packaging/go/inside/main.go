// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Runs inside the image, started by packaging/go/test.sh.
package main

import (
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"time"
)

func main() {
	if len(os.Args) > 1 {
		time.Sleep(1000 * time.Second)
	}
	failed := false
	check := func(ok bool, what string, got any) {
		if !ok {
			failed = true
			fmt.Fprintln(os.Stderr, "FAILED:", what, got)
		}
	}
	dir, err := os.Getwd()
	check(err == nil && dir == "/app", "folder", dir)
	check(os.Getuid() == 65532 && os.Getgid() == 65532, "user", os.Getuid())
	check(os.WriteFile("/tmp/a", nil, 0600) == nil, "/tmp cannot be written", "")
	for _, name := range []string{"/app/a", "/a", "/usr/local/bin/a", "/home/a"} {
		check(os.WriteFile(name, nil, 0600) != nil, "can be written", name)
	}
	_, err = x509.SystemCertPool()
	data, e := os.ReadFile("/etc/ssl/certs/ca-certificates.crt")
	check(err == nil && e == nil && len(data) > 100000, "certificates", err)
	zone, err := time.LoadLocation("Europe/Berlin")
	check(err == nil, "time zones", err)
	if err == nil {
		_, offset := time.Date(2026, 7, 1, 0, 0, 0, 0, zone).Zone()
		check(offset == 7200, "time zone", offset)
	}
	_, err = exec.LookPath("go")
	check(err != nil, "Go is there", "")
	check(debug.SetMemoryLimit(-1) == 230<<20, "GOMEMLIMIT", debug.SetMemoryLimit(-1))
	l, err := net.Listen("tcp", "0.0.0.0:3000")
	check(err == nil, "listen", err)
	if err == nil {
		go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "hello") }))
		r, err := http.Get("http://127.0.0.1:3000/")
		check(err == nil && r.StatusCode == 200, "answer", err)
	}
	fmt.Println(runtime.Version(), runtime.GOARCH)
	if failed {
		os.Exit(1)
	}
}
