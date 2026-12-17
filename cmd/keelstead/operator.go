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

	"github.com/keelstead/keelstead/internal/host"
	"golang.org/x/term"
)

func operatorCommand(args []string, in *os.File, out, errs io.Writer) int {
	if len(args) != 2 {
		return 2
	}
	action := args[0] + " " + args[1]
	switch action {
	case "operator reset", "operator create":
		if !term.IsTerminal(int(in.Fd())) {
			fmt.Fprintln(errs, "A local terminal is required for hidden password entry.")
			return 2
		}
	case "operator revoke", "audit export":
	default:
		return 2
	}
	admin, release, err := host.LocalOperator()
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
	case "operator revoke":
		err = admin.Control(ctx, "operator.revoke")
	default:
		read := func(prompt string) ([]byte, error) {
			fmt.Fprint(errs, prompt)
			password, e := term.ReadPassword(int(in.Fd()))
			fmt.Fprintln(errs)
			return password, e
		}
		first, e := read("New password (15+ characters): ")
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
		err = admin.Password(ctx, action == "operator reset", first)
	}
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintln(out, action, "completed.")
	return 0
}
