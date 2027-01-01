// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// ChangeRuntime gives a site another port, health path, memory limit or grace
// period. With restart, the version online starts again with them, and only a
// copy that answers its check goes online. Nothing is saved otherwise.
// Without restart, memory and grace period wait for the next start.
func (m SiteManager) ChangeRuntime(ctx context.Context, domain string, v site.Serving, restart bool, expected int64) error {
	return m.changeRuntime(ctx, domain, v, ownSettings{}, restart, expected)
}

// ownSettings belong to one type of site. Each comes alone.
type ownSettings struct {
	php   *site.PHPSettings
	start *string
}

func (m SiteManager) changeRuntime(ctx context.Context, domain string, v site.Serving, own ownSettings, restart bool, expected int64) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if expected != 0 && s.Revision != expected {
			return errors.New("active revision changed")
		}
		if err := checkServingChoice(db, s, v); err != nil {
			return err
		}
		if own.php != nil {
			if err := m.checkPHP(ctx, db, s, *own.php); err != nil {
				return folderRefusal(err)
			}
		}
		start := ""
		if own.start != nil {
			var err error
			if start, err = checkStart(db, s, *own.start); err != nil {
				return err
			}
		}
		if !restart {
			return db.SaveLimits(s, v)
		}
		if s.Revision == 0 || s.Stopped || s.Candidate.Open() {
			return errors.New("new runtime settings require a running site and no open candidate")
		}
		if s.Direct() {
			return m.changeProxy(ctx, db, s, v)
		}
		if err := s.Allows(s.Active.Image); err != nil {
			return err
		}
		if err := m.requireServices(); err != nil {
			return err
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		ctx, cancel := context.WithTimeout(ctx, 7*time.Minute+s.Active.Tree.CommandTime()+s.MoreTime())
		defer cancel()
		if err = checkNewRelease(ctx, db, docker, s); err != nil {
			return err
		}
		if err = roomForWorkers(db, s, v); err != nil {
			return err
		}
		if own.php != nil {
			s.Candidate, err = db.BeginPHP(s, own.php.Encode())
		} else if own.start != nil {
			s.Candidate, err = db.BeginStart(s, start)
		} else {
			s.Candidate, err = db.BeginRuntime(s, v)
		}
		if err != nil {
			return err
		}
		s.Candidate.ImageID = s.Active.ImageID
		next := s
		if next.Candidate, err = m.launch(ctx, db, docker, s, s.Active.Runtime); err != nil {
			return err
		}
		if err = m.publish(ctx, db, next, s.Mode, inventory.RuntimeOp, docker); err != nil {
			return m.settleSwitch(db, docker, next, err)
		}
		return nil
	})
}

// changeProxy asks the upstream at another path. No files or addresses change.
func (m SiteManager) changeProxy(ctx context.Context, db *inventory.Store, s site.Site, v site.Serving) (err error) {
	if s.Candidate, err = db.BeginRuntime(s, v); err != nil {
		return err
	}
	if err = m.checkArtifact(ctx, db, s, s.Candidate); err != nil {
		if !errors.Is(err, errOriginChanged) {
			err = errors.Join(folderRefusal(err), agent.Refusal("readiness_failed"))
		}
	} else {
		err = m.publish(ctx, db, s, s.Mode, inventory.RuntimeOp, nil)
	}
	if err != nil {
		return m.settleSwitch(db, nil, s, err)
	}
	return nil
}

// settleSwitch removes the copy of a switch that did not happen. After a
// committed switch only follow-up work failed, and the copy is online.
func (m SiteManager) settleSwitch(db *inventory.Store, d candidateEngine, s site.Site, cause error) error {
	if now, err := db.Site(s.Domain); err == nil && now.Active.ID == s.Candidate.ID {
		return cause
	}
	return m.dropSwitch(db, d, s, cause)
}

// roomForWorkers refuses a larger limit that only the web container could get.
// Docker checks that one itself. The workers and the scheduler start after the
// switch, when it is too late to say no.
func roomForWorkers(db *inventory.Store, s site.Site, v site.Serving) error {
	before, after := s.As(s.Active).MemoryLimit(), s.Serve(v).MemoryMiB
	free := freeMemory()
	if free == nil || after <= before {
		return nil
	}
	ps, err := db.Processes(s)
	if err != nil {
		return err
	}
	n := int64(0)
	for _, p := range ps {
		if p.Enabled {
			n++
		}
	}
	// What the old containers give back is not counted.
	if needed := after + n*(after-before) + engine.MemoryReserve; n > 0 && *free < needed {
		return &engine.MemoryError{Needed: needed, Free: *free}
	}
	return nil
}

// freeMemory is in MiB, or nil if this server does not tell.
func freeMemory() *int64 {
	u := memoryUsage()
	if u == nil {
		return nil
	}
	free := (u.TotalBytes - u.UsedBytes) >> 20
	return &free
}

// running is what the version online has. Its memory is empty if it started
// before inventory 31.
func running(s site.Site) site.Serving {
	v := site.Serving{Health: s.Health}
	if s.Container() {
		v = site.Serving{Port: s.Port, Health: s.Health, MemoryMiB: s.Active.Serving.MemoryMiB, GraceSeconds: s.Active.Grace()}
	}
	return v
}

// reviewServing shows another port or health path of a release.
func reviewServing(p *management.DeploymentPlan, db *inventory.Store, s site.Site, c site.Candidate) error {
	v := site.Serving{Port: c.Serving.Port, Health: c.Serving.Health}
	if err := checkServingChoice(db, s, v); err != nil {
		return err
	}
	if s.Moves(v) {
		next := s.As(c)
		p.Running = &management.Serving{Port: s.Port, Health: s.Health}
		p.Next = &management.Serving{Port: next.Port, Health: next.Health}
	}
	return nil
}

// ranWith are the limits a version was given when it started.
func ranWith(s site.Site, c site.Candidate) management.Limits {
	if !s.Container() {
		return management.Limits{}
	}
	return management.Limits{Memory: c.Serving.MemoryMiB, Grace: c.Grace()}
}

// takesOver shows what an existing version gets on this site.
func takesOver(db *inventory.Store, s site.Site, c site.Candidate) (now, next *management.Serving, then *management.Limits, err error) {
	ready, err := db.ServingReady()
	if err != nil || !ready || s.Type == "static" {
		return nil, nil, nil, err
	}
	at := s.As(c)
	v := s.Serve(site.Serving{Port: at.Port, Health: at.Health})
	if s.Container() {
		limits := ranWith(s, c)
		then = &limits
	}
	return management.ServingOf(running(s)), management.ServingOf(v), then, nil
}

func (m SiteManager) runtimeReview(ctx context.Context, db *inventory.Store, s site.Site, p *management.DeploymentPlan, in management.Selection) (o site.Origin, err error) {
	if s.Type == "static" || in.Static != nil {
		return o, m.choicesReview(ctx, db, s, p, in)
	}
	v := in.Serving()
	own := in.PHP != nil || in.Start != nil
	if (v == (site.Serving{})) != own || own && !in.Restart || in.PHP != nil && in.Start != nil {
		return o, agent.Refusal("invalid")
	}
	if err = checkServingChoice(db, s, v); err != nil {
		return o, err
	}
	if ready, e := db.ServingReady(); e != nil {
		return o, e
	} else if !ready {
		return o, agent.Refusal("upgrade_required")
	}
	if s.Candidate.Open() {
		return o, agent.Refusal("candidate_pending")
	}
	if !in.Restart {
		if in.Answers() != (site.Serving{}) && s.Revision > 0 || !s.Container() {
			return o, agent.Refusal("invalid")
		}
	} else {
		switch {
		case s.Revision == 0:
			return o, agent.Refusal("deployment_required")
		case s.Stopped:
			return o, agent.Refusal("site_stopped")
		case s.Container() && s.Allows(s.Active.Image) != nil:
			return o, agent.Refusal("stale_plan")
		}
		if s.Type == "proxy" {
			if o = s.Active.Origin; db.Approves(s, s.Active) != nil {
				return o, agent.Refusal("stale_plan")
			}
		}
	}
	if in.PHP != nil {
		if err = m.checkPHP(ctx, db, s, *in.PHP); errors.Is(err, backup.ErrSpace) {
			return o, agent.Refusal("insufficient_storage")
		} else if err != nil {
			return o, folderRefusal(err)
		}
	}
	if in.Start != nil {
		start, e := checkStart(db, s, *in.Start)
		if e != nil {
			return o, e
		}
		r, e := db.StartRelease(s, start)
		if e != nil {
			return o, e
		}
		next := site.Candidate{Tree: r.Tree}
		p.Start, p.StartChange, p.Interrupts = next.Tree.StartLine(), startChange(s.Active, next), interrupts(s, next)
	}
	p.Next, p.Restarts = management.ServingOf(s.Serve(v)), in.Restart
	if in.PHP != nil || v.MemoryMiB != 0 {
		next := s.Active
		if in.PHP != nil {
			next.Tree.PHP = in.PHP.Encode()
		}
		if p.PHP, err = phpReview(s, next, p.Next.Memory); err != nil {
			return o, err
		}
	}
	if s.Revision > 0 {
		p.Running = management.ServingOf(running(s))
	}
	if s.Container() {
		p.MemorySum = p.Next.Memory * int64(1+p.Workers)
		if p.Scheduler {
			p.MemorySum += p.Next.Memory
		}
	}
	if in.Restart && s.Container() {
		if was := p.Running.Memory; v.MemoryMiB == 0 && was != 0 && was != p.Next.Memory {
			p.Earlier = append(p.Earlier, "memory")
		}
		if v.GraceSeconds == 0 && p.Running.Grace != p.Next.Grace {
			p.Earlier = append(p.Earlier, "grace")
		}
		if s.Config != s.Active.Config {
			p.Earlier = append(p.Earlier, "variables")
		}
	}
	return o, nil
}

// runtimeNow adds what the server says at this moment. The confirmation does
// not depend on it.
func (m SiteManager) runtimeNow(ctx context.Context, s site.Site, p *management.DeploymentPlan, in management.Selection) {
	if s.Type == "static" {
		return
	}
	p.FreeMemory = freeMemory()
	if !s.Container() || p.Running == nil || p.Running.Memory != 0 || s.Stopped {
		return
	}
	s.Candidate = s.Active
	if live := m.liveMemory(ctx, s); live != nil {
		p.Running.Memory = *live
		if in.Restart && in.Memory == 0 && *live != p.Next.Memory {
			p.Earlier = slices.Insert(p.Earlier, 0, "memory")
		}
	}
}

// runtimeSettings lists what can be changed for one site. The memory of a
// version from before inventory 31 is added by the caller, from Docker.
func runtimeSettings(db *inventory.Store, s site.Site) (*management.RuntimeSettings, error) {
	ready, err := db.ServingReady()
	if err != nil {
		return nil, err
	}
	out := &management.RuntimeSettings{Free: freeMemory(), WordPress: s.WordPress.Mode}
	now, next := running(s), s.Serve(site.Serving{})
	limit := func(active, saved any, known bool) *management.Limit {
		v := &management.Limit{Saved: saved, Editable: ready && s.Type != "static"}
		if known && s.Revision > 0 {
			v.Active = active
		}
		switch {
		case s.Type == "static":
			v.Reason = "fixed"
		case !ready:
			v.Reason = "upgrade_required"
		}
		return v
	}
	out.Health = limit(now.Health, next.Health, true)
	if !s.Container() {
		return out, nil
	}
	out.Port = limit(now.Port, next.Port, true)
	out.Memory = limit(now.MemoryMiB, next.MemoryMiB, now.MemoryMiB != 0)
	out.Grace = limit(now.GraceSeconds, next.GraceSeconds, true)
	if out.PHP, err = phpModel(db, s); err != nil {
		return nil, err
	}
	if out.Image, err = imageModel(db, s); err != nil {
		return nil, err
	}
	ps, err := db.Processes(s)
	for _, p := range ps {
		if p.Enabled && p.Role == "scheduler" {
			out.Scheduler = true
		} else if p.Enabled {
			out.Workers++
		}
	}
	return out, err
}

// ManagementRuntime reads the revision a request put online, and what the
// last version it started was given.
func (m SiteManager) ManagementRuntime(ctx context.Context, id string) (revision int64, tried management.Failure, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if state, _, e := db.RequestOutcome(id); e != nil || state == "" {
			return e
		}
		v, e := db.Tried(id)
		if e != nil {
			return e
		}
		tried.Port, tried.Health = v.Port, v.Health
		if tried.Status, e = db.Answered(id); e != nil {
			return e
		}
		if tried.Folder, e = db.FailedPath(id); e != nil {
			return e
		}
		revision, e = db.RequestRevision(id)
		return e
	})
	if err != nil {
		err = fmt.Errorf("runtime settings of a request: %w", err)
	}
	return
}
