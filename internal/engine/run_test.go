// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

func TestCommandIsolation(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}}
	args := []string{"php", "artisan", "a b", "$(literal)"}
	for _, pg := range []bool{false, true} {
		opts := commandOptions(s, site.Environment{Postgres: pg}, args)
		if !slices.Equal(opts.Config.Entrypoint, args[:1]) || !slices.Equal(opts.Config.Cmd, args[1:]) {
			t.Fatal("rewrote command arguments")
		}
		h := opts.HostConfig
		if h.NetworkMode != "none" || len(h.PortBindings) != 0 || !h.ReadonlyRootfs || h.RestartPolicy.Name != "no" || h.Privileged {
			t.Fatal("unexpected one-off privileges")
		}
		if pg && (len(h.Mounts) != 1 || h.Mounts[0].Source != site.Socket || !h.Mounts[0].ReadOnly) || !pg && len(h.Mounts) != 0 {
			t.Fatal("unexpected database mount")
		}
	}
}

func TestSettingRedaction(t *testing.T) {
	var out bytes.Buffer
	w := logLines{out: &out, mask: []string{"synthetic-value", "x\ty"}}
	for _, b := range []string{"prefix synthetic-", "value\nx\ty\nvisible\n"} {
		if _, err := w.Write([]byte(b)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "[redacted]\n[redacted]\nvisible\n" {
		t.Fatal("unfiltered application output")
	}
}

func TestCommandExitRequiresTerminalOwnedJob(t *testing.T) {
	s := site.Site{Spec: site.Spec{Port: 8080}, ID: "site", ServerID: "host", Candidate: site.Candidate{ID: "job"}}
	opts := commandOptions(s, site.Environment{}, []string{"test"})
	c := container.InspectResponse{ID: "id", Name: "/" + name(s), Config: opts.Config, HostConfig: opts.HostConfig, State: &container.State{Running: true}}
	if _, err := commandExit(s, c); err == nil {
		t.Fatal("accepted running command")
	}
	c.State = &container.State{Status: "exited", ExitCode: 23}
	if code, err := commandExit(s, c); err != nil || code != 23 {
		t.Fatal(code, err)
	}
	c.Config.Labels["dev.keelstead.site"] = "other"
	if _, err := commandExit(s, c); err == nil {
		t.Fatal("adopted foreign command")
	}
}

func TestUploadsWithDatabase(t *testing.T) {
	opts := commandOptions(site.Site{Spec: site.Spec{Port: 8080}}, site.Environment{Postgres: true, UploadDir: "/fixture"}, []string{"check"})
	m := opts.HostConfig.Mounts
	if len(m) != 2 || !m[0].ReadOnly || m[1].ReadOnly || m[1].Target != "/uploads" || m[1].Source != "/fixture" {
		t.Fatal(m)
	}
}

func TestVerifyStageCommand(t *testing.T) {
	s := site.Site{EnvironmentName: "staging", ID: "environment", ServerID: "host", Spec: site.Spec{Port: 8080}, Candidate: site.Candidate{ID: "job", ContainerID: "container", ImageID: "image"}}
	env := site.Environment{Postgres: true}
	for k, v := range s.StagingControls() {
		env.Values = append(env.Values, k+"="+v)
	}
	opts := commandOptions(s, env, []string{"migrate"})
	c := container.InspectResponse{ID: "container", Image: "image", Config: opts.Config, HostConfig: opts.HostConfig, NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"none": {}}}}
	if err := verifyCommand(s, c); err != nil {
		t.Fatal(err)
	}
	c.HostConfig.NetworkMode = "bridge"
	if verifyCommand(s, c) == nil {
		t.Fatal("networked staging command")
	}
	c.HostConfig.NetworkMode = "none"
	c.NetworkSettings.Networks["other"] = &network.EndpointSettings{}
	if verifyCommand(s, c) == nil {
		t.Fatal("additional attachment")
	}
	delete(c.NetworkSettings.Networks, "other")
	delete(c.Config.Labels, "dev.keelstead.environment")
	if verifyCommand(s, c) == nil {
		t.Fatal("missing staging label")
	}
}
