// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

func ciKey(in io.Reader) (string, string, error) {
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil {
		return "", "", err
	}
	key, err := sshkeys.Parse(data)
	return key.Line, key.Fingerprint, err
}

func ciRequest(raw string) (int64, string, error) {
	invalid := errors.New("expected deploy REVISION REPOSITORY@sha256:DIGEST")
	if len(raw) > 512 {
		return 0, "", invalid
	}
	parts := strings.Split(raw, " ")
	if len(parts) != 3 || parts[0] != "deploy" || site.Image(parts[2]) != nil {
		return 0, "", invalid
	}
	n, e := strconv.ParseInt(parts[1], 10, 64)
	if e != nil || n < 0 || strconv.FormatInt(n, 10) != parts[1] {
		return 0, "", invalid
	}
	return n, parts[2], nil
}

// ciFilesRequest reads deploy-files REVISION COMMIT SIZE SHA256.
func ciFilesRequest(raw string) (r host.CIRequest, ok bool) {
	if len(raw) > 512 {
		return r, false
	}
	parts := strings.Split(raw, " ")
	if len(parts) != 5 || parts[0] != "deploy-files" || !host.ValidCommit(parts[2]) || !site.Fingerprint(parts[4]) {
		return r, false
	}
	number := func(text string) int64 {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || strconv.FormatInt(n, 10) != text {
			return -1
		}
		return n
	}
	r = host.CIRequest{Revision: number(parts[1]), Commit: parts[2], Size: number(parts[3]), SHA256: parts[4]}
	return r, r.Revision >= 0 && r.Size > 0
}

// withoutConnection lets the program write its answer after the other side is
// gone. Go ends a program at the first such write otherwise.
func withoutConnection() func() {
	lost := make(chan os.Signal, 1)
	signal.Notify(lost, syscall.SIGPIPE)
	return func() { signal.Stop(lost) }
}

// ciFiles takes the files and deploys them. Until they are complete, a lost
// connection ends everything. After that the work goes on without it, and
// status has the result.
func ciFiles(g host.Grant, r host.CIRequest, in io.Reader, errs io.Writer, m host.SiteManager) (host.CIResult, error) {
	defer withoutConnection()()
	receiving, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	files, err := m.ReceiveCI(receiving, g, r, in)
	if err != nil {
		return host.CIResult{}, err
	}
	// Only the first context hears about a lost connection.
	ctx, end := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer end()
	return files.Deploy(ciSteps(ctx, errs))
}

// ciSteps prints each step. A workflow takes only a line like "busy: ..." for a
// reason, so none of these can be one.
func ciSteps(ctx context.Context, errs io.Writer) context.Context {
	return host.WithPushReport(ctx, func(line string) { fmt.Fprintln(errs, "Keelstead: "+line) })
}

func ciCommand(args []string, in io.Reader, out, errs io.Writer, m host.SiteManager) int {
	invalid := func() int { fmt.Fprintln(errs, "Invalid CI operation."); return 2 }
	if len(args) == 2 && args[0] == "history" {
		history, err := m.CIHistory(args[1])
		if err != nil {
			return operationError(errs, err)
		}
		if json.NewEncoder(out).Encode(history) != nil {
			return 1
		}
		return 0
	}
	if len(args) == 3 && args[0] == "key" && (args[2] == "--public" || args[2] == "--local") {
		domain, e := site.Domain(args[1])
		if e != nil {
			return invalid()
		}
		key, actor, e := ciKey(in)
		if e != nil {
			return operationError(errs, e)
		}
		g, e := m.BindCI(domain, args[2][2:], actor)
		if e != nil {
			return operationError(errs, e)
		}
		_, e = fmt.Fprintf(out, `restrict,command="/usr/local/bin/keelstead ci receive %s %s %s %s" %s`+"\n", g.Domain, g.SiteID, g.Mode, g.Actor, key)
		if e != nil {
			return 1
		}
		return 0
	}
	if len(args) == 3 && (args[0] == "install" || args[0] == "remove") {
		if value, ok := strings.CutPrefix(args[2], "--key="); ok {
			return ciInstallation(args[0], args[1], value, out, errs, m)
		}
	}
	if len(args) == 0 || args[0] != "receive" {
		return invalid()
	}
	var g host.Grant
	listed := false
	switch {
	case len(args) == 3 && uuid.Validate(args[1]) == nil && site.Fingerprint(args[2]):
		listed = true
	case len(args) == 5 && uuid.Validate(args[2]) == nil && len(args[4]) == 64:
		g = host.Grant{Domain: args[1], SiteID: args[2], Mode: args[3], Actor: args[4]}
	default:
		return invalid()
	}
	raw := os.Getenv("SSH_ORIGINAL_COMMAND")
	var expected int64
	var image string
	files, sends := ciFilesRequest(raw)
	if raw != "status" && !sends {
		var e error
		if expected, image, e = ciRequest(raw); e != nil {
			return invalid()
		}
	}
	var r host.CIResult
	var err error
	if listed {
		g, err = m.ListedCI(args[1], args[2])
	}
	if err != nil {
		// Refused below, like every other request of this key.
	} else if raw == "status" {
		r, err = m.CIStatus(g)
	} else if sends {
		r, err = ciFiles(g, files, in, errs, m)
	} else {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
		defer stop()
		defer withoutConnection()()
		ctx = host.WithWaitReporter(ctx, func(string) error { return checkOutput(out) })
		r, err = m.DeployCI(ciSteps(ctx, errs), g, image, expected)
		if errors.Is(err, host.ErrAdmissionTimeout) {
			fmt.Fprintln(errs, "CI timed out waiting for the host writer. Deployment did not start.")
			return 1
		}
	}
	if errors.Is(err, inventory.CIStoppedKey) {
		fmt.Fprintln(errs, "stopped_key: This key was stopped in Keelstead. Allow it again in the dashboard, on the page Set up CI. After a restore of the server, make a new key.")
		return 1
	}
	var reason host.CIReason
	if errors.As(err, &reason) {
		fmt.Fprintln(errs, reason)
		return 1
	}
	if err != nil {
		fmt.Fprintln(errs, "CI request failed. Check status and ask the operator to inspect the site before retrying.")
		return 1
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	return 0
}

// ciInstallation changes one line of root's SSH file. The rest of the file and
// every setting of the SSH service stay as they are.
func ciInstallation(action, domain, value string, out, errs io.Writer, m host.SiteManager) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer stop()
	key, err := sshkeys.Parse([]byte(value))
	if action == "install" {
		if err != nil {
			return operationError(errs, err)
		}
		s, err := m.InstallCI(ctx, domain, key)
		if err != nil {
			return operationError(errs, err)
		}
		fmt.Fprintf(out, "Installed. This key can deploy %s and nothing else.\n", s.Domain)
		return 0
	}
	// The page shows only the fingerprint, also of a key from before.
	if err != nil {
		fingerprint, ok := sshkeys.Undisplay(value)
		if !ok {
			fmt.Fprintln(errs, "supply the public key or its fingerprint, SHA256:...")
			return 1
		}
		key.Fingerprint = fingerprint
	}
	s, left, err := m.RemoveCI(ctx, domain, key.Fingerprint)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Removed. This key can never deploy %s again.\n", s.Domain)
	if left {
		fmt.Fprintln(errs, "Another line in root's SSH file still has this key. Keelstead did not write it for this site and left it there.")
	}
	return 0
}
