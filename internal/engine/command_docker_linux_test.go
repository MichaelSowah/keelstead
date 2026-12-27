// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// TestCommandDocker is opt-in. It needs a disposable Docker with an image that
// has a shell, given by digest in KEELSTEAD_TEST_COMMAND_IMAGE.
func TestCommandDocker(t *testing.T) {
	image := os.Getenv("KEELSTEAD_TEST_COMMAND_IMAGE")
	if image == "" {
		t.Skip("requires a disposable Docker guest")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	d, err := Local()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	repository, _, _ := strings.Cut(image, "@")
	s := site.Site{ID: uuid.NewString(), ServerID: uuid.NewString(), Repository: repository, Spec: site.Spec{Type: "docker", Port: 8080},
		Candidate: site.Candidate{ID: uuid.NewString(), Image: image, ImageID: docker("image", "inspect", "--format", "{{.Id}}", image)}}
	bridge, err := bridgeName(s)
	if err != nil {
		t.Fatal(err)
	}
	network := []string{"network", "create", "--subnet", "10.246.0.0/26", "-o", "com.docker.network.bridge.name=" + bridge}
	for k, v := range labels(s) {
		network = append(network, "--label", k+"="+v)
	}
	docker(append(network, name(s))...)
	defer docker("network", "rm", name(s))
	run := func(t *testing.T, limit time.Duration, joined bool, script string) (CommandRun, CommandResult, string) {
		t.Helper()
		r := CommandRun{ID: uuid.NewString(), Use: "deploy", Args: []string{"sh", "-c", script}, Limit: limit, Network: joined}
		begin := time.Now()
		if err := d.StartCommand(t.Context(), s, site.Environment{Values: []string{"SAMPLE=synthetic-value"}}, r); err != nil {
			t.Fatal(err)
		}
		started := time.Since(begin)
		result, err := d.WaitCommand(t.Context(), s, r)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("started after %v, done after %v: %+v", started, time.Since(begin), result)
		text, _, err := d.CommandOutput(t.Context(), s, r, []string{"synthetic-value"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := d.RemoveCommand(t.Context(), s, r); err != nil && t.Context().Err() == nil {
				t.Error(err)
			}
			docker("rm", "-f", name(r.own(s)))
		})
		return r, result, text
	}

	t.Run("isolation", func(t *testing.T) {
		for _, joined := range []bool{false, true} {
			_, r, text := run(t, time.Minute, joined, `id -u; touch /x 2>/dev/null || echo read-only; touch /tmp/x && echo tmp; ls /sys/class/net; echo $SAMPLE; echo err >&2; exit 7`)
			if r.Code != 7 || r.TimedOut || !strings.HasPrefix(text, "65532\nread-only\ntmp\n") || strings.Contains(text, "eth0") != joined || strings.Contains(text, "synthetic") || !strings.Contains(text, "[redacted]\n") || !strings.Contains(text, "err\n") {
				t.Errorf("joined %v: %+v %q", joined, r, text)
			}
		}
	})
	t.Run("signal", func(t *testing.T) {
		if _, r, _ := run(t, time.Second, false, "sleep 600"); r.Code != 143 || !r.TimedOut || r.Finished.Sub(r.Started) > 4*time.Second {
			t.Errorf("%+v", r)
		}
	})
	t.Run("ignored signal", func(t *testing.T) {
		_, r, text := run(t, time.Second, false, `trap "echo no" TERM; while :; do sleep 1; done`)
		if took := r.Finished.Sub(r.Started); r.Code != 137 || !r.TimedOut || took < 10*time.Second || took > 15*time.Second || !strings.Contains(text, "no\n") {
			t.Errorf("%+v %q", r, text)
		}
	})
	t.Run("1 GB of output", func(t *testing.T) {
		r, result, text := run(t, 5*time.Minute, false, `yes "a line of output that says nothing at all, again and again" | head -c 1000000000; echo; echo the end`)
		if result.Code != 0 || len(text) > 64<<10 || len(text) < 60<<10 || !strings.HasSuffix(text, "\nthe end\n") {
			t.Errorf("%+v %d", result, len(text))
		}
		id := docker("inspect", "--format", "{{.Id}}", name(r.own(s)))
		t.Log("kept by Docker: ", docker("run", "--rm", "-v", "/var/lib/docker/containers/"+id+":/c:ro", image, "du", "-sk", "/c"))
	})
	t.Run("missing program", func(t *testing.T) {
		r := CommandRun{ID: uuid.NewString(), Use: "deploy", Args: []string{"glueful"}, Limit: time.Minute}
		if err := d.StartCommand(t.Context(), s, site.Environment{}, r); !errors.Is(err, ErrProgramMissing) {
			t.Error(err)
		}
		if left := docker("ps", "-aq"); left != "" {
			t.Error("left a container behind", left)
		}
	})
	t.Run("leftover", func(t *testing.T) {
		r := CommandRun{ID: uuid.NewString(), Use: "cron", Args: []string{"sleep", "600"}, Limit: time.Hour}
		if err := d.StartCommand(t.Context(), s, site.Environment{}, r); err != nil {
			t.Fatal(err)
		}
		left, err := d.LeftCommands(t.Context(), s.ServerID)
		if err != nil || len(left) != 1 || left[0].ID != r.ID {
			t.Fatal(left, err)
		}
		if err = d.EndCommand(t.Context(), left[0]); err != nil {
			t.Fatal(err)
		}
		if again, err := d.InspectCommand(t.Context(), s, r); err != nil || again.State != CommandMissing {
			t.Fatal(again, err)
		}
	})
}
