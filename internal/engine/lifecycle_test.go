// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
)

func TestContainerObservation(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, ServerID: "host", ID: "site", Candidate: site.Candidate{ID: "job", ContainerID: "id", Port: 32000, ImageID: "imageid", Image: "image"}}
	opts := createOptions(s, "net", "32000")
	c := container.InspectResponse{ID: "id", Config: opts.Config, HostConfig: opts.HostConfig, State: &container.State{Status: "exited"}, Image: "imageid"}
	if r, err := runtimeState(s, c); err != nil || r.State != "stopped" {
		t.Fatal(r, err)
	}
	c.HostConfig.PortBindings[backend(s)][0].HostPort = "32100"
	if _, err := runtimeState(s, c); err == nil {
		t.Fatal("accepted port drift")
	}
	c.HostConfig.PortBindings[backend(s)][0].HostPort = "32000"
	c.Config.Labels["dev.keelstead.site"] = "different"
	if _, err := runtimeState(s, c); err == nil {
		t.Fatal("accepted a different site")
	}
}

func TestLogFrames(t *testing.T) {
	var frames, out bytes.Buffer
	frame := func(stream stdcopy.StdType, s string) {
		frames.Write([]byte{byte(stream), 0, 0, 0})
		frames.Write(binary.BigEndian.AppendUint32(nil, uint32(len(s))))
		frames.WriteString(s)
	}
	for _, s := range []string{"entry\x1b\nAuthoriz", "ation: Bearer dont-print\n", "https://user:pass@host\n", strings.Repeat("a", 65537) + "\n", "last"} {
		frame(stdcopy.Stdout, s)
	}
	frame(stdcopy.Stderr, "error\n")
	if err := copyLogs(&frames, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "entry\n[redacted]\n[redacted]\n[redacted]\nerror\nlast\n" {
		t.Fatal("incorrect stream filtering")
	}
}
