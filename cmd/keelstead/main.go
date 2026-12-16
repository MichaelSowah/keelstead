// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/keelstead/keelstead/internal/host"
)

var version = "v0.1.1-dev"

const usage = `Keelstead — single-server host management

  keelstead version
  keelstead init --recipient AGE_PUBLIC_KEY --recovery-dir /mnt/recovery
  keelstead doctor

Use a private directory on mounted off-server storage. Keep the age private
identity off this host. Run init again without flags to verify existing state.`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, errs io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(out, usage)
		return 0
	}
	if args[0] == "init" {
		return initialize(args[1:], out, errs)
	}
	if len(args) != 1 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprintln(out, usage)
	case "version", "--version":
		fmt.Fprintln(out, "keelstead", version)
	case "doctor":
		if !report(out, host.Doctor()) {
			return 1
		}
		fmt.Fprintln(out, "Recovery export recorded. Test decryption separately off-host.")
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
	return 0
}

func initialize(args []string, out, errs io.Writer) int {
	var o host.Options
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.Recipient, "recipient", "", "age public key")
	flags.StringVar(&o.RecoveryDir, "recovery-dir", "", "private off-server directory")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	} else if err != nil || flags.NArg() != 0 {
		fmt.Fprintln(errs, usage)
		return 2
	}
	if err := host.Supported(); err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}
	if term.IsTerminal(int(os.Stdin.Fd())) && host.NeedsRecovery() {
		in := bufio.NewReader(os.Stdin)
		for _, p := range []struct {
			label string
			value *string
		}{{"age public recipient", &o.Recipient}, {"Off-server recovery directory", &o.RecoveryDir}} {
			if *p.value == "" {
				fmt.Fprint(errs, p.label, ": ")
				value, err := in.ReadString('\n')
				if err != nil {
					break
				}
				*p.value = strings.TrimSpace(value)
			}
		}
	}
	result, err := host.Init(o)
	if err != nil {
		fmt.Fprintln(errs, "Initialization failed:", err)
		return 1
	}
	if result.Existing {
		fmt.Fprintln(out, "Verified existing server", result.ID)
	} else {
		fmt.Fprintln(out, "Initialized server", result.ID)
		fmt.Fprintln(out, "Encrypted recovery export:", result.Export)
	}
	if !report(out, host.Services()) {
		fmt.Fprintln(errs, "Inventory ready. Resolve service checks before deploying and rerun keelstead doctor.")
	}
	return 0
}

func report(out io.Writer, checks []host.Check) bool {
	ok := true
	for _, c := range checks {
		if c.Err != nil {
			fmt.Fprintf(out, "FAIL  %s: %v\n", c.Name, c.Err)
			ok = false
		} else {
			fmt.Fprintln(out, "OK   ", c.Name)
		}
	}
	return ok
}
