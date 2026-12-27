// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/host"
	"golang.org/x/term"
)

// removeTwoFactor is the way back in for an operator who lost the phone. It
// asks for no password: only root on the server can run it.
const removeTwoFactor = "operator two-factor --remove"

func operatorCommand(args []string, in *os.File, out, errs io.Writer) int {
	return operatorWith(args, out, errs, term.IsTerminal(int(in.Fd())), func() ([]byte, error) { return term.ReadPassword(int(in.Fd())) }, host.LocalOperator)
}

func operatorWith(args []string, out, errs io.Writer, terminal bool, readHidden func() ([]byte, error), acquire func() (*agent.Admin, func(), error)) int {
	action := strings.Join(args, " ")
	switch action {
	case "operator reset", "operator create":
		if !terminal {
			fmt.Fprintln(errs, "A local terminal is required for hidden password entry.")
			return 2
		}
	case "operator revoke", "audit export", removeTwoFactor:
	default:
		return 2
	}
	var first []byte
	if action == "operator create" || action == "operator reset" {
		read := func(prompt string) ([]byte, error) {
			fmt.Fprint(errs, prompt)
			password, e := readHidden()
			fmt.Fprintln(errs)
			return password, e
		}
		var e error
		first, e = read("New password (15+ characters): ")
		defer clear(first)
		if e != nil {
			return operationError(errs, e)
		}
		second, e := read("Confirm password: ")
		defer clear(second)
		if e != nil {
			return operationError(errs, e)
		}
		if !bytes.Equal(first, second) {
			return operationError(errs, errors.New("password confirmation did not match"))
		}
	}
	admin, release, err := acquire()
	if err != nil {
		return operationError(errs, err)
	}
	defer release()
	ctx := context.Background()
	switch action {
	case "audit export":
		if err = admin.Export(ctx, out); err != nil {
			return operationError(errs, err)
		}
		return 0
	case removeTwoFactor:
		removed, err := admin.RemoveTwoFactor(ctx)
		if err != nil {
			return operationError(errs, err)
		}
		reportRemoval(out, removed)
		return 0
	case "operator revoke":
		err = admin.Control(ctx, "operator.revoke")
	default:
		err = admin.Password(ctx, action == "operator reset", first)
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintln(out, action, "completed.")
	return 0
}

func reportRemoval(out io.Writer, r agent.RemovedFactor) {
	if !r.Removed {
		fmt.Fprintln(out, "Two-factor login was already off. Nothing changed.")
		return
	}
	fmt.Fprintln(out, "Two-factor login is off and every session is signed out.")
	// Name the reset before the sign-in: the password alone is enough now.
	if n := r.WrongCodes + r.Shown; n > 0 {
		codes := "wrong codes were"
		if n == 1 {
			codes = "wrong code was"
		}
		fmt.Fprintf(out, "WARN  %d %s entered, the last at %s. Whoever entered them knew the password.\n", n, codes, r.Last.Format("2006-01-02 15:04:05 MST"))
		fmt.Fprintln(out, "If that was not you, run keelstead operator reset now, before you sign in again.")
		// Someone who waits for the removal can turn on a key of their own.
		fmt.Fprintln(out, "Then run this command once more, in case someone signed in before the reset.")
	}
	fmt.Fprintln(out, "Sign in with the password and turn it on again.")
	fmt.Fprintln(out, "Stored credentials for private images stay, and stay locked until then.")
}
