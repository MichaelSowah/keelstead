// SPDX-License-Identifier: AGPL-3.0-only
package host

import (
	"context"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"os"
	"testing"
	"time"
)

func TestDashboardSystemTimer(t *testing.T) {
	if os.Getenv("KS_ISOLATED_GUEST") != "1" || os.Geteuid() != 0 {
		t.Skip("disposable systemd guest only")
	}
	m, _ := backupFixture(t)
	ctx := t.Context()
	at := time.Now().UTC().Add(2 * time.Hour).Format("15:04")
	edit := time.Now().UTC().Add(3 * time.Hour).Format("15:04")
	var target timerTarget
	action := func(daily string, restartAt string) {
		op := "host-schedule"
		sel := management.Selection{Daily: daily, Mode: "local"}
		if daily == "" {
			op = "host-unschedule"
			sel.Mode = ""
		}
		p, b, e := m.ManagementDeployment(ctx, "", op, sel)
		must(t, e)
		target = timerFor(b.Server, "")
		sel.Timer = p.Timer
		j := agent.Job{ID: uuid.NewString(), Binding: b, Operation: op, Domain: "ks-" + b.Server + ".localhost"}
		r := agent.Request{ID: j.ID, Domain: j.Domain, Operation: op, Selection: &sel, PlanDigest: p.Plan}
		if restartAt == "service" {
			must(t, replaceUnit(target.path(".service"), serviceFile(b.Server, "host", false)))
		}
		if restartAt == "timer" {
			must(t, replaceUnit(target.path(".timer"), timerFile(daily)))
		}
		got := m.TimerAction(ctx, j, r, func() bool {
			if e := m.checkTimerReservation(b.Server); e == nil {
				t.Fatal("CLI edit not excluded")
			}
			return true
		}, restartAt != "")
		s, e := target.read(ctx)
		if got.State != agent.Success || e != nil || s.stale || !s.service || !s.timer || s.Enabled != (daily != "") || s.Active != s.Enabled || daily != "" && s.Daily != daily {
			t.Fatalf("%s: %v %+v %v", restartAt, got, s, e)
		}
		before := s.Invocation
		got = m.TimerAction(ctx, j, r, func() bool { return true }, true)
		s, e = target.read(ctx)
		if e != nil || s.Invocation != before || got.State != agent.Success {
			t.Fatalf("after completion %+v %v %v", s, got, e)
		}
	}
	action(at, "")
	action(edit, "timer")
	action("", "")
	m, _ = backupFixture(t)
	action(at, "service")
	action("", "")
	must(t, os.WriteFile(target.path(".timer"), []byte("foreign"), 0644))
	if _, _, e := m.ManagementDeployment(context.Background(), "", "host-schedule", management.Selection{Daily: at, Mode: "local"}); e == nil {
		t.Fatal("accepted foreign timer")
	}
}

// A reboot renews every runtime fact of an untouched timer. Recovery must
// not ask for review when no unit file or link was edited.
func TestTimerRecoveryAfterReboot(t *testing.T) {
	old := management.TimerIntent{Daily: "02:00", Enabled: true, Active: true, Link: "inode-1", Invocation: "before", ServiceStart: "9000", Trigger: "Mon"}
	state := func(edit func(*timerState)) timerState {
		s := timerState{TimerIntent: old, service: true, timer: true}
		s.Invocation, s.ServiceStart = "after", ""
		if edit != nil {
			edit(&s)
		}
		return s
	}
	change := management.Selection{Daily: "03:00", Mode: "local", Timer: &old}
	remove := management.Selection{Timer: &old}
	stale := agent.Result{State: agent.Failed, Info: "stale_plan"}
	for name, c := range map[string]struct {
		in    management.Selection
		prior timerState
		want  agent.Result
	}{
		"change":             {change, state(nil), stale},
		"removal":            {remove, state(nil), stale},
		"change, run missed": {change, state(func(s *timerState) { s.ServiceStart, s.Trigger = "40", "Tue" }), stale},
		"service edited":     {change, state(func(s *timerState) { s.Offsite = true }), interrupted},
		"timer edited":       {change, state(func(s *timerState) { s.Daily = "02:30" }), interrupted},
		"link replaced":      {change, state(func(s *timerState) { s.Link = "inode-2" }), interrupted},
		"not loaded":         {change, state(func(s *timerState) { s.stale = true }), interrupted},
		"removal finished":   {remove, state(func(s *timerState) { s.Enabled, s.Active, s.Link = false, false, "" }), agent.Result{State: agent.Success, Info: "complete"}},
		"change finished":    {change, state(func(s *timerState) { s.Daily = "03:00" }), agent.Result{State: agent.Success, Info: "complete"}},
	} {
		if got := (timerTarget{dir: t.TempDir()}).apply(t.Context(), c.in, c.prior, true); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// Only the saved schedule says whether protection off the server ends.
func TestTimerEndsOffsite(t *testing.T) {
	for _, tc := range []struct {
		saved, offsite bool
		mode           string
		want           bool
	}{{true, true, "local", true}, {true, true, "offsite", false}, {true, false, "local", false}, {false, false, "local", false}, {true, true, "", false}} {
		old := timerState{timer: tc.saved, TimerIntent: management.TimerIntent{Offsite: tc.offsite}}
		if got := old.endsOffsite(tc.mode); got != tc.want {
			t.Error(tc, got)
		}
	}
}
