// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/host"
	"github.com/keelstead/keelstead/internal/sitefiles"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "password-helper" {
		if agent.PasswordHelper(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "archive-helper" {
		if archive.Serve(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "files-helper" {
		if sitefiles.Serve() != nil {
			os.Exit(1)
		}
		return
	}

	// A unit of its own runs this, so that it also works without the agent.
	if len(os.Args) == 2 && os.Args[1] == "firewall-undo" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		if err := host.UndoFirewall(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("keelstead-agent", agent.Version)
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: keelstead-agent [version]")
		os.Exit(2)
	}
	// There is no reloadable configuration. A terminal hangup must not
	// interrupt an operation. SIGTERM and SIGINT still request a drain.
	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := host.Sites().ServeAgent(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
