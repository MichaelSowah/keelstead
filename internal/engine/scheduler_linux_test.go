// SPDX-License-Identifier: AGPL-3.0-only
package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// A minute tick wins the race between the last idle sample and the
// scheduler being held. A detached task now belongs to init. The parent
// must be released without sending a Docker stop request.
func TestSchedulerTickRace(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	pid, init := cmd.Process.Pid, os.Getpid()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/containers/test/top") {
			t.Errorf("unexpected %s", r.URL)
			http.Error(w, "unexpected", 400)
			return
		}
		rows := [][]string{{strconv.Itoa(init), "0"}, {strconv.Itoa(pid), strconv.Itoa(init)}}
		stopped, _, err := schedulerStatus(pid)
		if err != nil {
			t.Error(err)
		}
		if stopped {
			rows = append(rows, []string{"99999", strconv.Itoa(init)})
		}
		json.NewEncoder(w).Encode(client.ContainerTopResult{Titles: []string{"PID", "PPID"}, Processes: rows})
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.48"))
	if err != nil {
		t.Fatal(err)
	}
	d := Docker{api: api}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if sent, err := d.stopIdle(ctx, "test", init, pid); sent || err != nil {
		t.Fatal(sent, err)
	}
	if stopped, _, err := schedulerStatus(pid); err != nil || stopped {
		t.Fatal("left scheduler suspended", err)
	}
}
