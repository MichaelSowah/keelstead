// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/host"
)

func jobCommand(args []string, in io.Reader, out, errs io.Writer, socket string) int {
	if len(args) == 3 && args[0] == "job" && args[1] == "journal" {
		if !backup.ValidID(args[2]) {
			fmt.Fprintln(errs, "Expected a request UUID")
			return 2
		}
		j, err := host.Sites().JobJournal(args[2])
		if err == nil {
			err = json.NewEncoder(out).Encode(j)
		}
		if err != nil {
			return operationError(errs, err)
		}
		return 0
	}

	m := agent.Message{Version: version}
	switch {
	case len(args) == 2 && args[0] == "agent" && (args[1] == "status" || args[1] == "pause" || args[1] == "resume"):
		m.Action = args[1]
	case len(args) == 2 && args[0] == "job" && args[1] == "submit":
		data, err := io.ReadAll(io.LimitReader(in, agent.MaxInput+1))
		defer clear(data)
		var r agent.Request
		if err != nil || len(data) > agent.MaxInput || agent.Decode(data, &r) != nil || r.Validate() != nil {
			fmt.Fprintln(errs, "Expected a supported job request with UUID on stdin (up to 1 MiB)")
			return 2
		}
		m.Action, m.Input = "submit", &r
	case len(args) == 2 && args[0] == "job" && args[1] == "list":
		m.Action = "list"
	case len(args) == 4 && args[0] == "job" && args[1] == "ack" && args[3] == "--after-host-restore" && backup.ValidID(args[2]):
		m.Action, m.ID = "ack-restored", args[2]

	case len(args) == 3 && args[0] == "job" && (args[1] == "status" || args[1] == "cancel" || args[1] == "ack"):
		if !backup.ValidID(args[2]) {
			fmt.Fprintln(errs, "Expected a request UUID")
			return 2
		}
		m.Action, m.ID = args[1], args[2]
		if m.Action == "status" {
			m.Action = "get"
		}
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
	res, err := agent.Call(socket, m)
	if err != nil {
		return operationError(errs, err)
	}
	if err = json.NewEncoder(out).Encode(res); err != nil {
		return operationError(errs, err)
	}
	return 0
}
