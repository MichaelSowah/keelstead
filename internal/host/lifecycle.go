// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

func (m SiteManager) Status(domain string) (site.Site, error) {
	s, err := m.recorded(domain)
	if err != nil {
		return s, err
	}
	items := []site.Site{s}
	m.observe(items)
	return items[0], nil
}

// Observe outside the inventory read. Docker outages must not hide release
// information or turn a failed inspection into a reported stop.
func (m SiteManager) observe(items []site.Site) {
	var docker candidateEngine
	var attempted bool
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range items {
		s := &items[i]
		if s.Direct() {
			if s.Revision == 0 || s.Stopped {
				continue
			}
		} else {
			if s.Revision == 0 && s.Candidate.Step != "ready" {
				continue
			}
			s.Live.State = "unknown"
			if !attempted {
				attempted = true
				d, err := m.connect()
				if err == nil {
					docker = d
					defer docker.Close()
				}
			}
			if docker == nil {
				continue
			}
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if s.Direct() {
				s.Live.Health = "unhealthy"
				if m.router.Verify(ctx, *s) == nil && m.privateIndex(*s) == nil {
					s.Live.Health = "healthy"
				}
				return
			}
			target := *s
			if target.Revision > 0 {
				target.Candidate = target.Active
			}
			live, err := docker.Inspect(ctx, target)
			if err != nil {
				return
			}
			if live.State == "running" {
				live.Health = "unhealthy"
				if target.CheckHTTP(ctx, target.Candidate.Port) == nil {
					live.Health = "healthy"
				}
			}
			s.Live = live
		})
	}
	wg.Wait()
}

func (m SiteManager) Logs(ctx context.Context, domain string, tail int, follow bool, out io.Writer) error {
	if tail < 0 || tail > site.MaxTail {
		return errors.New("invalid log tail")
	}
	s, err := m.recorded(domain)
	if err != nil {
		return err
	}
	if s.Direct() {
		return errContainerOnly
	}
	if s.Candidate.Failure != "" {
		if _, err = fmt.Fprintln(out, "Last deployment failure:", s.Candidate.Failure); err != nil {
			return err
		}
		if s.Revision == 0 {
			return nil
		}
	}
	if s.Revision > 0 {
		s.Candidate = s.Active
	} else if s.Candidate.Step != "ready" {
		return errors.New("no deployed container")
	}
	docker, err := m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	live, err := docker.Inspect(probe, s)
	if err != nil {
		return err
	}
	if live.State == "missing" {
		return errors.New("container missing")
	}
	if !follow {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 30*time.Second)
		defer stop()
	}
	var env site.Environment
	if err = m.withInventory(false, func(db *inventory.Store, h inventory.Server) error {
		var e error
		env, e = m.environment(db, s, s.Candidate)
		return e
	}); err != nil {
		return err
	}
	return docker.Logs(ctx, s, tail, follow, out, env.Mask)
}

func (m SiteManager) Lifecycle(ctx context.Context, domain, action string, expected int64) error {
	if action == "restart" {
		return m.switchSite(ctx, domain, "", "", expected, "site.restart")
	}
	if action != "start" && action != "stop" {
		return errors.New("invalid lifecycle operation")
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Direct() && s.Type != "static" {
			return errContainerOnly
		}
		if s.Revision == 0 {
			return errors.New("no active deployment")
		}
		if expected != 0 && s.Revision != expected {
			return errors.New("active revision changed")
		}
		if s.Type == "static" && action == "stop" {
			if err := stopsStatic(db); err != nil {
				return err
			}
		}
		return m.applyPower(ctx, db, s, inventory.Power{Operation: "site." + action}, false)
	})
}

func stopInstance(ctx context.Context, d candidateEngine, s site.Site) error {
	live, err := d.Inspect(ctx, s)
	if err != nil {
		return err
	}
	if live.State == "stopped" {
		return nil
	}
	if live.State != "running" && live.State != "restarting" {
		return errors.New("unexpected container state")
	}
	if err = d.Stop(ctx, s); err != nil {
		return err
	}
	live, err = d.Inspect(ctx, s)
	if err != nil {
		return err
	}
	if live.State != "stopped" {
		return errors.New("container did not stop")
	}
	return nil
}

// readyAgain makes a version ready that a restore of the server left stopped,
// because that did not work then. It ends with a stopped container, as every
// other start finds it. If it fails, the next start tries it again.
func (m SiteManager) readyAgain(ctx context.Context, db *inventory.Store, d candidateEngine, s *site.Site) (err error) {
	if err = m.requireServices(); err != nil {
		return err
	}
	next := *s
	c := &next.Candidate
	*c = s.Active
	c.ContainerID, c.Port = "", 0
	known := engine.Keeping(ctx, *s, *c)
	if d.LocalImage(known, c.Image, c.ImageID) != nil {
		if c.ImageID, err = d.Pull(withLogins(known, db, nil), c.Image); err != nil {
			return imageRefusal(err)
		}
	}
	env, err := m.environment(db, next, *c)
	if err != nil {
		return err
	}
	// A start that was killed can have left its container.
	if err = d.Remove(ctx, next); err != nil {
		return err
	}
	if s.StopsFirst(*c) {
		if _, err = d.CheckFolder(ctx, next); err != nil {
			return folderRefusal(err)
		}
	}
	if err = m.openVersion(ctx, db, &next, env); err != nil {
		return folderRefusal(err)
	}
	defer func() {
		if err != nil {
			clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			err = errors.Join(err, d.Remove(clean, next))
			m.host.dropTemporary(next, c.ID)
		}
	}()
	if c.ContainerID, err = d.Create(ctx, next, env); err != nil {
		return err
	}
	if c.Port, err = d.Binding(ctx, next); err != nil {
		return err
	}
	if err = db.RestoreBinding(next, *c); err != nil {
		return err
	}
	s.Active = *c
	return nil
}

// Stop removes routing before releasing the port. Start does the reverse.
// Reconciliation can repeat either operation using the last committed site.
func (m SiteManager) applyPower(ctx context.Context, db *inventory.Store, s site.Site, p inventory.Power, recovering bool) error {
	if s.Type == "static" {
		return m.staticPower(ctx, db, s, p, recovering)
	}
	stop := p.Operation == "site.stop"
	limit := graceTime(s.Active, 165*time.Second+s.MoreTime())
	if !stop && yields(s) {
		return errors.New("the next version of this site is still there; run keelstead site reconcile")
	}
	unready := !stop && s.Active.HasContents() && s.Active.Tree.Contents == ""
	if unready {
		limit += 5*time.Minute + s.Active.Tree.CommandTime()
	}
	moves := !stop && !recovering && s.Recovery && s.Stopped && s.WordPress.Mode != ""
	if moves {
		limit += 20 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	if unready {
		if err = m.readyAgain(ctx, db, d, &s); err != nil {
			return err
		}
	}
	s.Candidate = s.Active
	live, err := d.Inspect(ctx, s)
	if err != nil {
		return err
	}
	if !stop && s.Isolated() {
		if err := m.requireServices(); err != nil {
			return err
		}
	}
	if live.State != "running" && live.State != "stopped" && !(stop && live.State == "restarting") {
		return fmt.Errorf("cannot change container state %s", live.State)
	}
	if !recovering && stop == s.Stopped {
		if stop && live.State == "stopped" {
			return m.syncProcesses(ctx, db, s, true, "")
		}
		if !stop && live.State == "running" {
			if err = checkReady(ctx, d, s); err != nil {
				return err
			}
			if err = m.verify(ctx, s); err != nil {
				return err
			}
			return m.syncProcesses(ctx, db, s, false, "")
		}
	}
	next := s
	next.Stopped = stop
	before, after, err := renderChange(db, next)
	if err != nil {
		return err
	}
	if stop {
		// Before anything is recorded, so that a job that still runs leaves the
		// site as it was.
		if !recovering {
			if err = m.pauseCron(ctx, db, s); err != nil {
				return err
			}
		}
		if !recovering && db.RequestID() != "" {
			if err = db.RecordDrain(s.ID); err != nil {
				return err
			}
		}
		if err = m.syncProcesses(ctx, db, s, true, ""); err != nil {
			if !recovering && !s.Stopped {
				return errors.Join(err, m.resumeProcesses(db, s, true))
			}
			return err
		}
	}
	if moves {
		if err = m.copyMoves(ctx, db, s, nil); err != nil {
			return err
		}
	}
	if !recovering {
		p, err = db.BeginPower(s, stop)
		if err != nil {
			return err
		}
	}
	pending := func(e error) error {
		if e == nil {
			return nil
		}
		return fmt.Errorf("lifecycle change incomplete; run keelstead site reconcile: %w", e)
	}
	if stop {
		if err = m.router.Install(ctx, before, after, recovering); err != nil {
			if !recovering && errors.Is(err, routing.ErrUntouched) {
				return errors.Join(err, db.FinishPower(p, s, false), m.resumeProcesses(db, s, false))
			}
			return pending(err)
		}
		if err = m.verify(ctx, next); err != nil {
			return pending(err)
		}
		if err = stopInstance(ctx, d, s); err != nil {
			return pending(err)
		}
	} else {
		if live.State == "stopped" {
			if err = m.host.emptyTemporary(ctx, s); err == nil {
				err = d.Start(ctx, s)
			}
		}
		if err == nil {
			err = checkReady(ctx, d, s)
		}
		if err == nil && s.Stopped {
			err = checkRecoveryRuntime(ctx, d, s)
		}
		installed := false
		if err == nil {
			err = m.router.Install(ctx, before, after, recovering)
			installed = !errors.Is(err, routing.ErrUntouched)
		}
		if err == nil {
			err = m.verify(ctx, next)
		}
		if err == nil {
			err = checkReady(ctx, d, s)
		}
		if err != nil {
			// On failure preserve an intentionally stopped site, including after
			// a crash that might already have published its startup file.
			undo, cancel := context.WithTimeout(context.Background(), graceTime(s.Active, 30*time.Second))
			defer cancel()
			if installed || recovering {
				if e := m.router.Install(undo, after, before, true); e != nil {
					return errors.Join(err, pending(e))
				}
			}
			if s.Stopped {
				if e := stopInstance(undo, d, s); e != nil {
					return errors.Join(err, pending(e))
				}
			}
			return errors.Join(err, pending(db.FinishPower(p, s, false)))
		}
	}
	if err = db.FinishPower(p, s, true); err != nil {
		return pending(err)
	}
	if !stop {
		return m.syncProcesses(ctx, db, next, false, "")
	}
	return nil
}
