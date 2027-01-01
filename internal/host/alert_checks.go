// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// A site is down after the first failure and two more, a minute apart.
	siteTries = 3
	// How many sites are asked at the same time, and how long one may take.
	siteSlots = 16
	siteTime  = 5 * time.Second
	// A service that only starts again is not stopped.
	serviceRounds = 2
	// A value counts after this many minutes. The disk counts at once.
	valueMinutes    = 5
	certificateDays = 14 * 24 * time.Hour
)

// alertFacts is one short read of the inventory. No check waits with it open.
type alertFacts struct {
	services []inventory.MessageService
	muted    map[string]bool
	rules    []inventory.MetricAlert
	minutes  map[string]int
	changing map[string]bool
	sites    []site.Site
	plans    map[string]inventory.BackupSchedule
	// places are the destinations of copies. The empty one is that of offsite.json.
	places map[string]bool
	server string
	// panel is the public address of the dashboard, if it is on.
	panel string
}

func (m SiteManager) alertFacts(ctx context.Context) (f alertFacts, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) (err error) {
		f.server = h.ID
		if f.services, err = db.MessageServices(ctx); err != nil || len(f.services) == 0 {
			return err
		}
		muted, err := db.MutedEvents(ctx)
		if err != nil {
			return err
		}
		f.muted = map[string]bool{}
		for _, event := range muted {
			f.muted[event] = true
		}
		if f.rules, err = db.MetricAlerts(ctx); err != nil {
			return err
		}
		if f.minutes, err = db.SiteChecks(ctx); err != nil {
			return err
		}
		if f.changing, err = db.Changing(ctx); err != nil {
			return err
		}
		if f.plans, err = db.BackupSchedules(); err != nil {
			return err
		}
		panel, err := db.Panel(ctx)
		if err != nil {
			return err
		}
		f.panel = panel.Domain
		places, err := db.Destinations()
		if err != nil {
			return err
		}
		f.places = map[string]bool{"": true}
		for _, d := range places {
			f.places[d.ID] = true
		}
		f.sites, err = db.Sites()
		return err
	})
	return f, err
}

func (f alertFacts) has(kind string) bool {
	return slices.ContainsFunc(f.services, func(s inventory.MessageService) bool { return s.Kind == kind })
}

// live reports a site that visitors can open. A copy, one that is stopped on
// purpose and one that is not online yet are not asked.
func live(s site.Site) bool {
	return s.Revision > 0 && !s.Stopped && !s.Private && !s.Isolated()
}

func (f alertFacts) interval(id string) int64 {
	if minutes, ok := f.minutes[id]; ok {
		return int64(minutes)
	}
	return inventory.DefaultCheckMinutes
}

// siteWatch is what the checks of one site found since the agent started.
type siteWatch struct {
	asked  int64 // minute
	failed int
	// good counts the answers since the site counted as down.
	good int
}

// after is what one answer changes. A site that counts as down has to answer as
// often in a row as it failed before, so that one that restarts again and again
// does not send two messages each time.
func (w siteWatch) after(up bool, minute int64) siteWatch {
	next := siteWatch{asked: minute}
	switch {
	case !up:
		next.failed = min(w.failed+1, siteTries)
	case w.failed >= siteTries && w.good+1 < siteTries:
		next.failed, next.good = w.failed, w.good+1
	}
	return next
}

func (w siteWatch) state() agent.FindingState {
	switch {
	case w.failed >= siteTries && w.good == 0:
		return agent.Bad
	case w.asked > 0 && w.failed == 0:
		return agent.Fine
	}
	return agent.Unsure
}

// siteChecks remembers every site between two rounds.
type siteChecks struct{ sites map[string]siteWatch }

// due says whether the minute of this site has come. All sites with the same
// interval share their minutes. A site that failed is asked again a minute later,
// and so is one that is down and answers again.
func (w siteWatch) due(now, every int64) bool {
	return every > 0 && (w.asked == 0 || now/every > w.asked/every || (w.failed > 0 && w.failed < siteTries || w.good > 0) && now > w.asked)
}

// round asks every site that is due, and returns once all have answered.
func (c *siteChecks) round(ctx context.Context, m SiteManager, f alertFacts, now time.Time) {
	minute := now.Unix() / 60
	next := map[string]siteWatch{}
	var due []site.Site
	for _, s := range f.sites {
		if !live(s) || f.interval(s.ID) == 0 {
			continue
		}
		next[s.ID] = c.sites[s.ID]
		if !f.changing[s.ID] && next[s.ID].due(minute, f.interval(s.ID)) {
			due = append(due, s)
		}
	}
	up := m.sitesUp(ctx, due)
	if ctx.Err() != nil {
		return
	}
	for i, s := range due {
		next[s.ID] = next[s.ID].after(up[i], minute)
	}
	c.sites = next
}

func (c *siteChecks) findings(f alertFacts) (list []agent.Finding) {
	for _, s := range f.sites {
		if !live(s) || f.interval(s.ID) == 0 {
			continue
		}
		list = append(list, agent.Finding{Event: agent.EventSite, Subject: s.ID, Site: s.ID, Name: s.Domain, State: c.sites[s.ID].state()})
	}
	return list
}

// sitesUp asks for the health path the way the overview does: a container at
// its own port, the others through the web server here. Nothing uses public DNS.
func (m SiteManager) sitesUp(ctx context.Context, items []site.Site) []bool {
	out := make([]bool, len(items))
	var docker candidateEngine
	if slices.ContainsFunc(items, func(s site.Site) bool { return !s.Direct() }) {
		if d, err := m.connect(); err == nil {
			docker = d
			defer d.Close()
		}
	}
	slots := make(chan struct{}, siteSlots)
	var wg sync.WaitGroup
	for i, s := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, siteTime)
			defer cancel()
			out[i] = m.siteUp(ctx, docker, s)
		})
	}
	wg.Wait()
	return out
}

func (m SiteManager) siteUp(ctx context.Context, docker candidateEngine, s site.Site) bool {
	if s.Direct() {
		return m.router.Verify(ctx, s) == nil
	}
	// Another program may have the port of a container that is gone. Without an
	// answer of Docker, the site itself still says whether it works.
	s.Candidate = s.Active
	if docker != nil {
		if found, err := docker.Inspect(ctx, s); err == nil && found.State != "running" {
			return false
		}
	}
	return s.CheckHTTP(ctx, s.Active.Port) == nil
}

// backupFindings read the list of attempts, which every backup writes: by hand,
// from a schedule and before a promotion.
func (m SiteManager) backupFindings(f alertFacts, now time.Time) ([]agent.Finding, error) {
	history, err := m.BackupHistory()
	if err != nil {
		return nil, err
	}
	names, scopes := map[string]string{"host": ""}, []string{"host"}
	same := map[string]string{"host": "host"}
	for _, s := range f.sites {
		if s.Isolated() {
			continue
		}
		names[s.ID], same[s.ID], same[s.Domain] = s.Domain, s.ID, s.ID
		scopes = append(scopes, s.ID)
	}
	made := map[string]string{}
	for _, a := range history {
		if a.Archive != "" && a.Kind != "offsite" && a.Kind != "verify" {
			made[a.Archive] = same[a.Scope]
		}
	}
	var list []agent.Finding
	for _, scope := range scopes {
		about := agent.Finding{Subject: scope, Name: names[scope]}
		if scope != "host" {
			about.Site = scope
		}
		saved := newestBackup(history, same, scope)
		saved.Event, saved.Subject, saved.Site, saved.Name = agent.EventBackup, about.Subject, about.Site, about.Name
		sent := newestCopy(history, scope, f.places, func(archive string) string {
			if of, known := made[archive]; known {
				return of
			}
			r, err := m.readReceipt(archive)
			if err != nil || r.Scope != "host" && !backup.ValidID(r.Scope) {
				return ""
			}
			return r.Scope
		})
		sent.Event, sent.Subject, sent.Site, sent.Name = agent.EventCopy, about.Subject, about.Site, about.Name
		list = append(list, saved, sent)
		if late, ok := m.late(f, history, scope, now); ok {
			about.Event, about.State = agent.EventOverdue, agent.Fine
			if late {
				about.State = agent.Bad
				// Somebody already knows that it failed.
				if saved.State == agent.Bad {
					about.State = agent.Unsure
				}
			}
			list = append(list, about)
		}
	}
	return list, nil
}

// newestBackup is about the last one that ended by itself. One that was stopped
// or skipped says nothing.
func newestBackup(history []Attempt, same map[string]string, scope string) (x agent.Finding) {
	for _, a := range history {
		if a.Scope == "host" && a.State == "complete" && a.Kind != "verify" && a.Kind != "offsite" && a.Kind != retentionKind {
			x.State = agent.Fine // It has every site.
			return
		}
		if same[a.Scope] != scope || !slices.Contains([]string{"manual", "scheduled", "promotion", "fallback"}, a.Kind) {
			continue
		}
		switch a.State {
		case "failed", "partial":
			x.State, x.Code = agent.Bad, a.State
			return
		case "complete":
			x.State = agent.Fine
			return
		}
	}
	return
}

// newestCopy is about the last copy at each destination that is still there. One
// that failed at any of them counts, also when another one has a newer copy.
func newestCopy(history []Attempt, scope string, known map[string]bool, of func(string) string) (x agent.Finding) {
	seen := map[string]bool{}
	for _, a := range history {
		if a.Kind != "offsite" || a.State != "failed" && a.State != "complete" || !known[a.Destination] || seen[a.Destination] || of(a.Scope) != scope {
			continue
		}
		seen[a.Destination] = true
		if a.State == "failed" {
			x.State = agent.Bad
			return
		}
		x.State = agent.Fine
	}
	return
}

// late reports a schedule that is on and made no backup for too long. ok is
// false without one.
func (m SiteManager) late(f alertFacts, history []Attempt, scope string, now time.Time) (late, ok bool) {
	t := timerFor(f.server, rowSite(scope))
	disk, err := t.disk()
	if err != nil || !disk.Enabled {
		return false, false
	}
	row := scheduleRow{BackupSchedule: f.plans[rowSite(scope)], ready: true}
	set, same := row.settings(disk.Daily, true)
	if !same {
		return false, false
	}
	since := recordOf(history, scope).since(t)
	return !since.IsZero() && now.Sub(since) > backupAge(set), true
}

// serviceWatch counts the rounds in which a service was not there.
type serviceWatch map[string]int

var serviceNames = map[string]string{"caddy": "Caddy", "postgresql": "PostgreSQL", "mysql": "MySQL", "docker": "Docker", "api": "The dashboard", "network": "The network protection"}

// findings reads the state of every service. The agent cannot tell that it has
// stopped itself. The dashboard can be off on purpose, so only a failure counts.
func (w serviceWatch) findings(ctx context.Context) ([]agent.Finding, error) {
	units := slices.Clone(serviceUnits)
	if mysqlInstalled() {
		units = append(units, mysqlService)
	}
	units = slices.DeleteFunc(units, func(u watchedUnit) bool { return u.name == "agent" })
	args := []string{"show", "--property=Id,ActiveState", "--"}
	for _, u := range units {
		args = append(args, u.unit)
	}
	out, err := runCommand(ctx, "/usr/bin/systemctl", args...)
	if err != nil {
		return nil, err
	}
	states := unitStates(out)
	var list []agent.Finding
	for _, u := range units {
		x := agent.Finding{Event: agent.EventService, Subject: u.name, Name: serviceNames[u.name]}
		active := states[u.unit].active
		bad := active == "failed" || active == "inactive" && u.name != "api"
		if u.name == "network" && active == "active" {
			bad = networkCheck() != nil
		}
		switch {
		case bad:
			if w[u.name]++; w[u.name] >= serviceRounds {
				x.State = agent.Bad
			}
			x.Code = active
		case active == "active", active == "inactive":
			w[u.name] = 0
			x.State = agent.Fine
		}
		list = append(list, x)
	}
	return list, nil
}

// metricFindings compare the minutes that the charts show with each alert.
func (m SiteManager) metricFindings(f alertFacts, now time.Time) ([]agent.Finding, error) {
	minute := now.Unix() / 60
	samples, err := readSamples(m.host.historyPath(), minute, valueMinutes+2)
	if err != nil {
		return nil, err
	}
	var list []agent.Finding
	for _, rule := range f.rules {
		if !rule.Enabled {
			continue
		}
		email, slack := rule.Goes(f.has(agent.EmailChannel), f.has(agent.SlackChannel))
		list = append(list, agent.Finding{Event: agent.EventMetric, Subject: agent.RuleSubject(rule.ID, rule.Metric, rule.Threshold), Name: rule.Metric, Value: rule.Threshold,
			State: ruleState(rule, samples, minute), NoEmail: !email, NoSlack: !slack, Muted: rule.Metric == "disk" && f.muted["disk"]})
	}
	return list, nil
}

// ruleState needs five minutes one after another. It is over only when the value
// is clearly lower, so that one at the threshold is not told again and again.
func ruleState(rule inventory.MetricAlert, samples map[int64]metricSample, minute int64) agent.FindingState {
	for range 2 {
		if _, ok := samples[minute]; !ok {
			minute--
		}
	}
	wanted, low := int64(valueMinutes), rule.Threshold*0.95
	if rule.Metric == "disk" {
		wanted = 1
	}
	above, below := true, true
	for i := range wanted {
		s, ok := samples[minute-i]
		v, known := s.value(rule.Metric)
		if !ok || !known {
			return agent.Unsure
		}
		above = above && v >= rule.Threshold
		below = below && v < low
	}
	switch {
	case above:
		return agent.Bad
	case below:
		return agent.Fine
	}
	return agent.Unsure
}

func (s metricSample) value(metric string) (float64, bool) {
	if metric == "load" {
		return float64(s.Load) / 100, s.Load != noReading32
	}
	v := map[string]uint16{"cpu": s.CPU, "memory": s.Memory, "disk": s.Disk}[metric]
	return float64(v) / 100, v != noReading16
}

// certificateFindings ask the web server here what it shows for every name.
func (m SiteManager) certificateFindings(ctx context.Context, f alertFacts, now time.Time) []agent.Finding {
	router, ok := m.router.(certificateRouter)
	if !ok {
		return nil
	}
	type named struct {
		s    site.Site
		name string
	}
	var all []named
	for _, s := range f.sites {
		if live(s) && s.Mode == "public" {
			for _, name := range ownNames(s) {
				all = append(all, named{s, name})
			}
		}
	}
	// The dashboard's own address belongs to no site.
	if f.panel != "" {
		all = append(all, named{site.Site{Mode: "public"}, f.panel})
	}
	list := make([]agent.Finding, len(all))
	slots := make(chan struct{}, siteSlots)
	var wg sync.WaitGroup
	for i, x := range all {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(ctx, siteTime)
			defer cancel()
			c := router.NameCertificate(ctx, x.s, x.name)
			out := agent.Finding{Event: agent.EventCertificate, Subject: x.s.ID + "/" + x.name, Site: x.s.ID, Name: x.name}
			if !c.NotAfter.IsZero() {
				out.Value = float64(c.NotAfter.Unix())
			}
			left := c.NotAfter.Sub(now)
			switch {
			case c.NotAfter.IsZero():
			case left <= 0:
				out.State, out.Code = agent.Bad, "expired"
			// Caddy renews one that lives only for days in its last days.
			case c.Status == "invalid":
			case left <= certificateDays && c.Status != "issued":
				out.State = agent.Bad
			default:
				out.State = agent.Fine
			}
			list[i] = out
		})
	}
	wg.Wait()
	return list
}

func (m SiteManager) alertServer(ctx context.Context) string {
	var name string
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		name, err = db.ShownName(ctx)
		return err
	})
	if name = strings.TrimSpace(name); name == "" {
		name, _ = os.Hostname()
	}
	return name
}
