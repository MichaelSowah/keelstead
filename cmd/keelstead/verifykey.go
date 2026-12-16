// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"fmt"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/vault"
	"io"
)

func verifyRecovery(args []string, in io.Reader, out, errs io.Writer) int {
	f := flag.NewFlagSet("verify", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	path := f.String("inventory", "", "private inventory copy")
	version := f.Int("key-version", 0, "expected retained key version")
	if f.Parse(args) != nil || f.NArg() != 0 || *path == "" || *version < 1 || *version > vault.Version {
		fmt.Fprintln(errs, usage)
		return 2
	}
	count, err := host.VerifyRecovery(*path, *version, in)
	if err != nil {
		return operationError(errs, err)
	}
	fmt.Fprintf(out, "Verified host proof and %d scoped records with key v%d.\n", count, *version)
	return 0
}
