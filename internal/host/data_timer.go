// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

type timerTarget struct {
	server, id, scope, dir string
}

func timerFor(server, id string) timerTarget {
	if id == "" {
		return timerTarget{server, server, "host", scheduleDir}
	}
	return timerTarget{server, id, id, scheduleDir}
}
func (t timerTarget) name(ext string) string { return "keelstead-backup-" + t.id + ext }
func (t timerTarget) path(ext string) string { return filepath.Join(t.dir, t.name(ext)) }

var errTimer = errors.New("unrecognized schedule state")

type timerState struct {
	management.TimerIntent
	service, timer, stale, failed bool
	next                          string
}

func (t timerTarget) disk() (s timerState, err error) {
	if !backup.ValidID(t.id) || !backup.ValidID(t.server) {
		return s, errTimer
	}
	dir, e := inspect.Open(t.dir)
	if e != nil {
		return s, e
	}
	defer dir.Close()
	for _, ext := range []string{".timer", ".service"} {
		u, e := readUnit(dir, t.name(ext))
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return s, e
		}
		if ext == ".timer" {
			if s.Daily = timerCalendar([]byte(u.Body)); s.Daily == "" {
				return s, errTimer
			}
			s.timer = true
		} else {
			s.Offsite = u.Body == string(serviceFile(t.server, t.scope, true))
			if !s.Offsite && u.Body != string(serviceFile(t.server, t.scope, false)) {
				return s, errTimer
			}
			s.service = true
		}
	}
	link, e := enableLink(dir, t.name(".timer"), t.path(".timer"), "")
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return s, e
	}
	s.Enabled = link != ""
	s.Link = link
	if s.Enabled && !s.timer || s.timer && !s.service {
		return s, errTimer
	}
	return s, nil
}

func (t timerTarget) read(ctx context.Context) (s timerState, err error) {
	s, err = t.disk()
	if err != nil {
		return
	}
	// Query both units even with no files. A vendor unit or a drop-in
	// must never be adopted through the dashboard.
	for _, ext := range []string{".service", ".timer"} {
		name := t.name(ext)
		cmd := helper.Command(ctx, "/usr/bin/systemctl", "show", "--all", "--no-pager", "--property=Id,Names,ActiveState,LoadState,FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState,ExecStart,TimersCalendar,LastTriggerUSec,NextElapseUSecRealtime,InvocationID,Triggers,ExecMainStartTimestampMonotonic,Persistent", name)
		raw, e := cmd.Output()
		if e != nil || len(raw) > 16384 {
			return s, errTimer
		}
		v := map[string]string{}
		for line := range strings.Lines(string(raw)) {
			k, value, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				return s, errTimer
			}
			if _, exists := v[k]; exists {
				return s, errTimer
			}
			v[k] = value
		}
		if v["Id"] != name || v["Names"] != name || v["DropInPaths"] != "" {
			return s, errTimer
		}
		exists := ext == ".timer" && s.timer || ext == ".service" && s.service
		if v["LoadState"] == "not-found" && v["ActiveState"] == "inactive" && v["FragmentPath"] == "" {
			s.stale = s.stale || exists
			continue
		}
		if !exists || v["LoadState"] != "loaded" || v["FragmentPath"] != t.path(ext) {
			return s, errTimer
		}
		if v["NeedDaemonReload"] != "no" {
			s.stale = true
		}
		if ext == ".service" {
			// A failed oneshot is evidence about the last backup, not the
			// integrity of the timer. Still check the loaded command below.
			s.failed = v["ActiveState"] == "failed"
			if (!s.failed && v["ActiveState"] != "inactive" && v["ActiveState"] != "activating" && v["ActiveState"] != "active") || v["UnitFileState"] != "static" {
				return s, errTimer
			}
			_, argv, _ := strings.Cut(string(serviceFile(t.server, t.scope, s.Offsite)), "ExecStart=")
			if !strings.HasPrefix(v["ExecStart"], "{ path=/usr/local/bin/keelstead ; argv[]="+strings.TrimSpace(argv)+" ; ignore_errors=no ;") {
				s.stale = true
			}
			s.ServiceStart = v["ExecMainStartTimestampMonotonic"]
			if s.ServiceStart == "0" {
				s.ServiceStart = ""
			}
		} else {
			if v["Persistent"] != "yes" || v["Triggers"] != t.name(".service") || v["ActiveState"] != "active" && v["ActiveState"] != "inactive" {
				return s, errTimer
			}
			if v["UnitFileState"] != "disabled" && v["UnitFileState"] != "enabled" || (v["UnitFileState"] == "enabled") != s.Enabled {
				return s, errTimer
			}
			if !strings.HasPrefix(v["TimersCalendar"], "{ OnCalendar="+systemTime(s.Daily)+" ;") {
				s.stale = true
			}
			s.Active = v["ActiveState"] == "active"
			s.Invocation = v["InvocationID"]
			if s.Active && s.Invocation == "" {
				return s, errTimer
			}
			// systemd populates LastTriggerUSec from the initial persistent
			// stamp on restart even when no service ran. Compare the stamp
			// itself at nanosecond resolution, including while disabled.
			stamp := filepath.Join("/var/lib/systemd/timers", "stamp-"+name)
			st, e := os.Lstat(stamp)
			if e == nil {
				if !st.Mode().IsRegular() {
					return s, errTimer
				}
				s.Trigger = st.ModTime().UTC().Format(time.RFC3339Nano)
			} else if !os.IsNotExist(e) {
				return s, e
			}
			s.next = v["NextElapseUSecRealtime"]
		}
	}
	return s, nil
}

// endsOffsite reports that this change stops scheduled backups from leaving
// the server.
func (s timerState) endsOffsite(mode string) bool {
	return s.timer && s.Offsite && mode == "local"
}

func (m SiteManager) scheduleReview(ctx context.Context, db *inventory.Store, h inventory.Server, id, op string, in management.Selection) (p management.DeploymentPlan, b agent.Binding, err error) {
	if management.ServerAction(op) != (id == "") {
		return p, b, agent.Refusal("invalid")
	}
	t := timerFor(h.ID, id)
	inv, e := db.InventoryID()
	if e != nil {
		return p, b, e
	}
	b = agent.Binding{Server: h.ID, Inventory: inv, Environment: t.id}
	p = management.DeploymentPlan{Action: op, Domain: "SERVER", Scope: t.scope}
	if id != "" {
		s, e := db.ActiveEnvironment(ctx, id)
		if e != nil {
			return p, b, e
		}
		if s.Recovery || s.ServerID != h.ID {
			return p, b, agent.Refusal("unavailable")
		}
		p.Domain, p.Revision, p.Config = s.Domain, s.Revision, s.Config
		b.Config = s.Config
	} else {
		p.ServerID = h.ID
	}
	old, e := t.read(ctx)
	if e != nil || old.service != old.timer || old.stale || old.Active != old.Enabled {
		return p, b, agent.Refusal("unavailable")
	}
	row, facts, e := m.scheduleFacts(ctx, db, h, id)
	if e != nil {
		return p, b, e
	}
	old.Schedule, old.Kind, old.Keep, old.To = row.ID, row.Kind, row.Keep, row.Destination
	saved := old.timer && !row.removed(old.Enabled)
	if in.Calendar() == "" && !saved {
		return p, b, agent.Refusal("not_found")
	}
	review := management.ScheduleReview{}
	if saved {
		prior, _ := row.settings(old.Daily, old.Enabled)
		review.Prior = &prior
	}
	if in.Calendar() != "" {
		next := in.Settings()
		if in.Schedule == nil && saved && row.ready && !review.Prior.Plain() {
			// This page does not know what else it would change.
			return p, b, &management.RoutingError{Code: "page_outdated"}
		}
		estimate, e := checkSchedule(row, facts, next)
		if e != nil {
			return p, b, e
		}
		review.Next, review.Stats, review.Estimate = &next, facts.Stats, estimate
		if saved {
			p.DeletesSooner = next.DeletesSooner(*review.Prior)
			p.StopsBackups = old.Enabled && !next.Enabled
		} else {
			p.DeletesSooner = next.Retention != 0
		}
	}
	if in.Mode == "offsite" {
		to, e := m.placeIn(db, in.To)
		if e != nil {
			return p, b, placeRefusal(e)
		}
		old.Destination = to.digest
	}
	p.Timer = &old.TimerIntent
	if saved {
		p.PriorOffsite = old.Offsite
		if review.Prior.Frequency == management.Daily {
			p.PriorDaily = old.Daily
		}
		p.EndsOffsite = old.endsOffsite(in.Mode)
	}
	p.Plan = planHash("timer/v3", b, p, old.TimerIntent, in.Calendar(), in.Settings(), in.Mode, in.To)
	// The free space differs with every look, so it is no part of the plan.
	p.Backups = &review
	return p, b, nil
}

func (t timerTarget) control(ctx context.Context, args ...string) error {
	return helper.Command(ctx, "/usr/bin/systemctl", args...).Run()
}
func timerFired(old *management.TimerIntent, got timerState) bool {
	if got.ServiceStart != old.ServiceStart {
		return true
	}
	return got.Trigger != old.Trigger && !(old.Trigger == "" && !old.Enabled && got.Active && got.Trigger != "")
}

func (t timerTarget) apply(ctx context.Context, in management.Selection, prior timerState, recovering bool) agent.Result {
	old := in.Timer
	offsite := in.Mode == "offsite"
	if old == nil {
		return interrupted
	}
	done := agent.Result{State: agent.Success, Info: "complete"}
	unchanged := prior.TimerIntent
	unchanged.Destination = old.Destination
	unchanged.Schedule, unchanged.Kind, unchanged.Keep, unchanged.To = old.Schedule, old.Kind, old.Keep, old.To
	same := unchanged == *old && !prior.stale && prior.timer == prior.service
	// Before touching a unit, a different run invalidates the preview but
	// creates no ambiguous edit. During recovery first recognize a verified
	// final state, even if Persistent=true has already started the service.
	if !recovering && (prior.stale || prior.timer != prior.service || prior.Enabled != prior.Active) {
		return interrupted
	}
	if !recovering && !same {
		return agent.Result{State: agent.Failed, Info: "stale_plan"}
	}
	if recovering {
		if timerComplete(old, in, prior) {
			return done
		}
		if same {
			return agent.Result{State: agent.Failed, Info: "schedule_unchanged"}
		}
		// A reboot or a timer run renews only the runtime facts. Every edit
		// changes a unit file or the link first, so nothing was applied.
		unchanged.Invocation, unchanged.ServiceStart, unchanged.Trigger = old.Invocation, old.ServiceStart, old.Trigger
		if unchanged == *old && !prior.stale && prior.timer == prior.service {
			return agent.Result{State: agent.Failed, Info: "stale_plan"}
		}
		if timerFired(old, prior) {
			// Once unlinked, finish stopping just the reviewed timer. An edit
			// can continue after daemon-reload has started a missed run. The
			// checks below still require an unchanged timer invocation.
			if in.Daily == "" && prior.Enabled {
				return interrupted
			}
		}
	}
	if in.Daily == "" {
		if !prior.timer || prior.Daily != old.Daily || prior.Offsite != old.Offsite || prior.stale {
			return interrupted
		}
		if !prior.Enabled && !prior.Active {
			return done
		}
		if recovering && (prior.Enabled || prior.Invocation != old.Invocation) {
			return interrupted
		}
		if prior.Enabled {
			dir, e := inspect.Open(t.dir)
			if e != nil {
				return interrupted
			}
			_, e = enableLink(dir, t.name(".timer"), t.path(".timer"), old.Link)
			dir.Close()
			if e != nil {
				return interrupted
			}
		}
		if t.control(ctx, "daemon-reload") != nil || t.control(ctx, "stop", t.name(".timer")) != nil {
			return interrupted
		}
	} else {
		if _, ok := management.ReadCalendar(in.Daily); !ok {
			return interrupted
		}
		// Only service-first partial states are reachable. Never replay a
		// restart when the observed invocation already changed.
		if recovering {
			if !prior.service || prior.Offsite != offsite || prior.Daily != old.Daily && prior.Daily != in.Daily {
				return interrupted
			}
			if old.Enabled && old.Link != prior.Link {
				return interrupted
			}
			if prior.Active && prior.Invocation != old.Invocation {
				return interrupted
			}
			if old.Active != prior.Active || prior.Enabled && !old.Enabled && prior.Daily != in.Daily {
				return interrupted
			}
		}
		if !prior.service || prior.Offsite != offsite {
			if replaceUnit(t.path(".service"), serviceFile(t.server, t.scope, offsite)) != nil {
				return interrupted
			}
		}
		if prior.Daily != in.Daily {
			if replaceUnit(t.path(".timer"), timerFile(in.Daily)) != nil {
				return interrupted
			}
		}
		if t.control(ctx, "daemon-reload") != nil {
			return interrupted
		}
		if !prior.Enabled && t.control(ctx, "enable", t.name(".timer")) != nil {
			return interrupted
		}
		// systemd recalculates an active persistent timer during
		// daemon-reload and can start a missed run before our restart.
		loaded, e := t.read(ctx)
		if e != nil || loaded.stale || !loaded.Enabled || loaded.Daily != in.Daily || loaded.Offsite != offsite || loaded.Invocation != old.Invocation {
			return interrupted
		}
		if t.control(ctx, "restart", t.name(".timer")) != nil {
			return interrupted
		}
	}
	end, e := t.read(ctx)
	if e == nil && timerComplete(old, in, end) {
		return done
	}
	return interrupted
}

// pause writes a schedule that is turned off. It stops the timer before it
// touches a file, so no missed run can start.
func (t timerTarget) pause(ctx context.Context, in management.Selection, prior timerState, recovering bool) agent.Result {
	if prior.Enabled || prior.Active {
		off := in
		off.Daily, off.Mode = "", ""
		if got := t.apply(ctx, off, prior, recovering); got.State != agent.Success {
			return got
		}
	} else if old := in.Timer; !recovering && (old.Enabled || prior.stale || prior.Daily != old.Daily || prior.Offsite != old.Offsite) {
		return agent.Result{State: agent.Failed, Info: "stale_plan"}
	}
	offsite := in.Mode == "offsite"
	if replaceUnit(t.path(".service"), serviceFile(t.server, t.scope, offsite)) != nil || replaceUnit(t.path(".timer"), timerFile(in.Daily)) != nil ||
		t.control(ctx, "daemon-reload") != nil {
		return interrupted
	}
	if paused, e := t.read(ctx); e != nil || !t.paused(in, paused) {
		return interrupted
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}

func (t timerTarget) paused(in management.Selection, s timerState) bool {
	return s.service && s.timer && !s.stale && !s.Enabled && !s.Active && s.Daily == in.Daily && s.Offsite == (in.Mode == "offsite")
}

// read has verified file contents, link target, loader and unit identity.
// The invocation proves a switch. Never restart a second time to prove
// that the service ran, or stop an independent backup during removal.
func timerComplete(old *management.TimerIntent, in management.Selection, end timerState) bool {
	if end.stale || !end.service || !end.timer {
		return false
	}
	if in.Daily == "" {
		return !end.Active && !end.Enabled && end.Link == "" && end.Daily == old.Daily && end.Offsite == old.Offsite
	}
	return end.Enabled && end.Active && end.Link != "" && (!old.Enabled || end.Link == old.Link) &&
		end.Daily == in.Daily && end.Offsite == (in.Mode == "offsite") &&
		end.Invocation != "" && end.Invocation != old.Invocation
}

// change leaves the timer alone if only the retention or the destination is new.
// Nothing starts a missed run then.
func (t timerTarget) change(ctx context.Context, in management.Selection, settings management.ScheduleSettings, observed timerState, recovering bool) agent.Result {
	old := in.Timer
	if in.Daily != "" && (settings.Retention != old.Keep || savedPlace(in) != old.To) && in.Daily == old.Daily && (in.Mode == "offsite") == old.Offsite && settings.Enabled == old.Enabled {
		facts := observed.TimerIntent
		if observed.stale || !observed.service || !observed.timer || facts.Daily != old.Daily || facts.Offsite != old.Offsite || facts.Enabled != old.Enabled || facts.Active != old.Active {
			return agent.Result{State: agent.Failed, Info: "stale_plan"}
		}
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	if in.Daily != "" && !settings.Enabled {
		return t.pause(ctx, in, observed, recovering)
	}
	return t.apply(ctx, in, observed, recovering)
}

// saveScheduleRow does nothing before schema 35, where the timer is all there is.
func saveScheduleRow(db *inventory.Store, id, calendar string, s management.ScheduleSettings, destination string) error {
	if ready, e := db.ProtectionReady(); e != nil || !ready {
		return e
	}
	if calendar == "" {
		return db.RemoveBackupSchedule(id)
	}
	_, e := db.SaveBackupSchedule(id, strings.ToLower(s.Frequency), s.Retention, destination)
	return e
}

// Retain the target ticket during all manager calls. The writer only
// protects the short inventory check and the ticket transition.
func (m SiteManager) TimerAction(wait context.Context, j agent.Job, r agent.Request, start func() bool, recovering bool) agent.Result {
	result := agent.Result{State: "waiting"}
	if recovering {
		result = interrupted
	}
	if r.Selection == nil || r.Selection.Timer == nil {
		return interrupted
	}
	in := *r.Selection
	in.Daily = in.Calendar()
	settings := in.Settings()
	owner := &captureOwner{request: j.ID}
	wait = context.WithValue(targets(asCaller(wait, agentWriter), r.Domain), captureKey{}, owner)
	err := m.inventoryContext(wait, true, func(db *inventory.Store, h inventory.Server) error {
		id := j.Environment
		target := site.Site{ID: id}
		target.Domain = r.Domain
		inv, e := db.InventoryID()
		if e != nil || inv != j.Inventory || h.ID != j.Server {
			return errTimer
		}
		if management.ServerAction(r.Operation) {
			if j.Environment != h.ID {
				return errTimer
			}
			id = ""
		} else {
			target, e = db.ActiveEnvironment(wait, id)
			if e != nil || target.Domain != r.Domain || target.Revision != j.ExpectedRevision || target.Config != j.Config {
				return errTimer
			}
		}
		if e = owner.guard.handoff(wait, []site.Site{target}, ".work"); e != nil {
			return e
		}
		if !start() {
			return nil
		}
		result = interrupted
		ctx, cancel := context.WithTimeout(context.WithoutCancel(wait), 30*time.Second)
		defer cancel()
		t := timerFor(h.ID, id)
		observed, e := t.read(ctx)
		if e != nil {
			return e
		}
		if in.Mode == "offsite" {
			to, e := m.placeIn(db, in.To)
			if e != nil || to.digest != in.Timer.Destination {
				if !recovering {
					result = agent.Result{State: agent.Failed, Info: "stale_plan"}
				}
				return nil
			}
		}
		row, e := db.BackupSchedule(id)
		if e != nil {
			return e
		}
		reviewed := inventory.BackupSchedule{ID: in.Timer.Schedule, Kind: in.Timer.Kind, Keep: in.Timer.Keep, Destination: in.Timer.To}
		wanted := row.Kind == strings.ToLower(settings.Frequency) && row.Keep == settings.Retention && row.Destination == savedPlace(in)
		if in.Daily == "" {
			wanted = row.ID == ""
		}
		// A crash can leave only the destination of the next schedule. See below.
		begun := row.Kind == reviewed.Kind && row.Keep == reviewed.Keep && row.ID == reviewed.ID && row.Destination == savedPlace(in)
		if row != reviewed && !(recovering && (wanted || begun)) {
			if !recovering {
				result = agent.Result{State: agent.Failed, Info: "stale_plan"}
			}
			return nil
		}
		// A saved destination comes first. A run that starts meanwhile, because it
		// was missed, must not send its copy to another place.
		if savedPlace(in) != "" && row.Destination != savedPlace(in) {
			kind, keep := cmp.Or(row.Kind, strings.ToLower(settings.Frequency)), row.Keep
			if row.ID == "" {
				keep = settings.Retention
			}
			if _, e = db.SaveBackupSchedule(id, kind, keep, savedPlace(in)); e != nil {
				return e
			}
		}
		// The row comes last. A run that starts meanwhile, because it was
		// missed, has the ID already, and nothing is deleted while the two differ.
		result = t.change(ctx, in, settings, observed, recovering)
		switch {
		case result.State == agent.Success:
			if saveScheduleRow(db, id, in.Daily, settings, savedPlace(in)) != nil {
				result = interrupted
			}
		case result.State == agent.Failed && savedPlace(in) != "":
			// The timer did not change, so the row does not either.
			if reviewed.ID == "" {
				e = db.RemoveBackupSchedule(id)
			} else {
				_, e = db.SaveBackupSchedule(id, reviewed.Kind, reviewed.Keep, reviewed.Destination)
			}
			if e != nil {
				result = interrupted
			}
		}
		return nil
	})
	if err != nil && !recovering && errors.Is(err, errTimer) && result.State == "waiting" {
		result = agent.Result{State: agent.Failed, Info: "stale_plan"}
	}
	return result
}

// CLI callers here already own the physical writer, so no new handoff
// can slip between this check and a CLI edit.
func (m SiteManager) checkTimerReservation(id string) error {
	s, e := m.host.reservations(context.Background())
	if e != nil {
		return e
	}
	if s.WorkRequest != "" && slices.Contains(s.IDs, id) {
		return errReserved
	}
	return nil
}

// scheduleStatus is what the page shows. row comes from the inventory.
func (m SiteManager) scheduleStatus(ctx context.Context, server, id string, row scheduleRow) *management.BackupSchedule {
	t := timerFor(server, id)
	if m.host != production {
		s := readSchedule(t.dir, t.server, t.id, t.scope)
		if s == nil || row.removed(s.Active) {
			return nil
		}
		m.describe(s, row, t, s.Active)
		return s
	}
	// No installed pair is the normal state. A review also checks for a
	// conflicting vendor unit even where both local files are absent.
	disk, e := t.disk()
	if e != nil {
		return &management.BackupSchedule{Inconsistent: true, Health: management.ScheduleAttention, HealthText: differs}
	}
	if !disk.timer && !disk.service {
		return nil
	}
	s := &management.BackupSchedule{Installed: disk.timer && disk.service, Daily: disk.Daily, Offsite: disk.Offsite, Enabled: disk.Enabled}
	live, e := t.read(ctx)
	s.Inconsistent = e != nil || live.stale || !s.Installed || live.Enabled != live.Active
	if e == nil {
		s.Active = live.Active
		s.LastFailed = live.failed
		s.Next = live.next
	}
	if !s.Inconsistent && row.removed(s.Enabled) {
		return nil
	}
	m.describe(s, row, t, s.Enabled)
	return s
}
