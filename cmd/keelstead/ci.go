// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	"golang.org/x/crypto/ssh"

	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/site"
)

func ciKey(in io.Reader) (string, string, error) {
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil {
		return "", "", err
	}
	key, _, options, rest, e := ssh.ParseAuthorizedKey(data)
	if e != nil || len(data) > 4096 || bytes.ContainsAny(bytes.TrimSpace(data), "\r\n") || len(rest) != 0 || len(options) > 0 || key.Type() != ssh.KeyAlgoED25519 {
		return "", "", errors.New("supply one plain Ed25519 public key")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), fmt.Sprintf("%x", sha256.Sum256(key.Marshal())), nil
}

func ciRequest(raw string) (int64, string, error) {
	invalid := errors.New("expected deploy REVISION REPOSITORY@sha256:DIGEST")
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
	if len(args) != 5 || args[0] != "receive" || uuid.Validate(args[2]) != nil || len(args[4]) != 64 {
		return invalid()
	}
	g := host.Grant{Domain: args[1], SiteID: args[2], Mode: args[3], Actor: args[4]}
	raw := os.Getenv("SSH_ORIGINAL_COMMAND")
	var r host.CIResult
	var err error
	if raw == "status" {
		r, err = m.CIStatus(g)
	} else {
		expected, image, e := ciRequest(raw)
		if e != nil {
			return invalid()
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
		defer stop()
		ctx = host.WithWaitReporter(ctx, func(string) error { return checkOutput(out) })
		r, err = m.DeployCI(ctx, g, image, expected)
		if errors.Is(err, host.ErrAdmissionTimeout) {
			fmt.Fprintln(errs, "CI timed out waiting for the host writer. Deployment did not start.")
			return 1
		}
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
