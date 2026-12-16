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

	"github.com/keelstead/keelstead/internal/host"
)

func install(args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dry := flags.Bool("dry-run", false, "preview only")
	noninteractive := flags.Bool("non-interactive", false, "apply without prompts")
	config := flags.String("config", "", "YAML settings")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(out, usage)
		return 0
	} else if err != nil || flags.NArg() != 0 || (*noninteractive && !*dry && *config == "") {
		fmt.Fprintln(errs, usage)
		return 2
	}
	var o host.Options
	var err error
	if *config != "" {
		o, err = host.ParseInstallConfig(*config)
		if err != nil {
			fmt.Fprintln(errs, err)
			return 1
		}
	}
	confirm := func(needsKey bool) (string, error) {
		if *noninteractive {
			return "", nil
		}
		terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			return "", errors.New("open a terminal or supply --non-interactive --config install.yaml")
		}
		defer terminal.Close()
		reader := bufio.NewReader(terminal)
		var key string
		if needsKey {
			fmt.Fprint(terminal, "Public age recipient (keep the private identity off-host): ")
			key, err = reader.ReadString('\n')
			if err != nil {
				return "", err
			}
		}
		fmt.Fprint(terminal, "Apply the installation plan? [y/N] ")
		answer, err := reader.ReadString('\n')
		if err != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") {
			return "", errors.New("installation cancelled")
		}
		return strings.TrimSpace(key), nil
	}
	if err = host.Install(o, *dry, out, confirm); err != nil {
		fmt.Fprintln(errs, "Install:", err)
		return 1
	}
	if *dry {
		fmt.Fprintln(out, "Dry run complete. No changes made.")
		return 0
	}
	return doctor(out)
}
