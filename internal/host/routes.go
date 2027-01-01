// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

type router interface {
	Restore(context.Context, routing.Config, routing.Config, site.Site) error
	Check(context.Context, routing.Config, site.Site) error
	Confirm(context.Context, routing.Config, site.Site) error
	Install(context.Context, routing.Config, routing.Config, bool) error
	Verify(context.Context, site.Site) error
}

// Activate promotes exactly the named, already checked candidate. Keep the
// write lock across rendering, reload, the TLS probe and the revision commit.
func (m SiteManager) Activate(ctx context.Context, domain, id, mode string, expected int64) error {
	return m.switchSite(ctx, domain, id, mode, expected, "site.activate")
}

// A restart can record the same release again. Resolve the first distinct
// release using the same rules at queue admission and execution.
func previousRelease(db *inventory.Store, s site.Site) (site.Candidate, error) {
	c, _, err := previousRevision(db, s)
	return c, err
}

// rollbackTarget is the previous release, if the rules in use leave its health
// path to the application.
func (m SiteManager) rollbackTarget(ctx context.Context, db *inventory.Store, s site.Site) (site.Candidate, error) {
	c, err := previousRelease(db, s)
	if err == nil {
		c, err = m.usableTarget(ctx, db, s, c)
	}
	if err == nil {
		err = checkHealthPath(s, s.As(c).Health)
	}
	return c, err
}

var errNoPrevious = errors.New("no earlier distinct release")

func previousRevision(db *inventory.Store, s site.Site) (site.Candidate, int64, error) {
	for rev := s.Revision - 1; rev > 0; rev-- {
		prior, _, err := db.Deployment(s, rev)
		if err != nil {
			return prior, rev, err
		}
		if prior.SameRelease(s.Active) {
			continue
		}
		return prior, rev, nil
	}
	return site.Candidate{}, 0, errNoPrevious
}

func (m SiteManager) Rollback(ctx context.Context, domain string, expected int64) error {
	domain, err := site.Domain(domain)
	if err != nil {
		return err
	}
	if expected < 2 {
		return errors.New("rollback requires two successful revisions")
	}
	r := agent.Request{Domain: domain, Operation: "rollback", ExpectedRevision: expected}
	if _, queued := ctx.Value(writerKey{}).(queuedWriter); !queued {
		if _, err := m.Bind(r); err != nil {
			return err
		}
	}
	ctx = m.rollbackWait(rememberTarget(ctx), r, nil)
	if err = m.switchSite(ctx, domain, "", "", expected, "site.rollback"); err != nil {
		return err
	}
	return m.settleRollback(ctx, domain)
}

// renewOp is a restart with the variables that are online now. A change saved
// for later stays saved for later.
const renewOp = "renew"

func (m SiteManager) renew(ctx context.Context, domain string) error {
	return m.switchSite(ctx, domain, "", "", 0, renewOp)
}

func (m SiteManager) switchSite(ctx context.Context, domain, id, mode string, expected int64, op string) error {
	renewing := op == renewOp
	if renewing {
		op = "site.restart"
	}
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if s.Direct() && op == "site.restart" {
			return errContainerOnly
		}
		if op == "site.restart" && expected == 0 {
			expected = s.Revision
		}
		if s.Revision != expected {
			return errors.New("active revision changed")
		}
		if s.Stopped {
			return errors.New("site is stopped; run site start first")
		}
		if op == "site.restart" {
			if s.Revision == 0 || s.Candidate.Open() {
				return errors.New("restart requires an active deployment and no open candidate")
			}
			mode = s.Mode
		} else if op == "site.rollback" {
			if s.Revision < 2 || s.Candidate.Open() {
				return errors.New("rollback requires two successful revisions and no open candidate")
			}
			mode = s.Mode
		} else if s.Candidate.ID != id || s.Candidate.Step != "ready" {
			return errors.New("expected the current ready candidate ID")
		} else if err := checkHealthPath(s, s.As(s.Candidate).Health); err != nil {
			return err // The rule came after this release.
		}
		if err := routing.CheckMode(s.Domain, mode); err != nil {
			return err
		}
		if s.Revision > 0 && mode != s.Mode {
			return errors.New("cannot change route visibility during activation")
		}
		if s.Direct() {
			return m.switchDirect(ctx, db, s, mode, op)
		}
		if err := m.requireServices(); err != nil {
			return err
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		starts, target := op == "site.restart" || op == "site.rollback", s.Active
		limit := 7*time.Minute + s.MoreTime()
		if starts {
			if op == "site.rollback" {
				prior, e := m.rollbackTarget(ctx, db, s)
				if e != nil {
					return e
				}
				// Go back to the earlier files, never to earlier variables. A
				// change saved for later stays saved for later.
				target, target.Names = prior, s.Active.Names
				s.Config = s.Active.Config
			}
			if renewing {
				s.Config = s.Active.Config
			}
			limit += target.Tree.CommandTime()
		}
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		if starts {
			if err := checkNewRelease(ctx, db, docker, s); err != nil {
				return err
			}
			s.Candidate, err = db.BeginRelease(s, target.Release(), expected)
			if err != nil {
				return err
			}
			s.Candidate.ImageID = target.ImageID
			s.Candidate, err = m.launch(ctx, db, docker, s, target.Runtime)
			if err != nil {
				return err
			}
		}
		if err = checkReady(ctx, docker, s); err != nil {
			return m.settleFirst(db, docker, s, err)
		}
		err = m.settleFirst(db, docker, s, m.publish(ctx, db, s, mode, op, docker))
		if op == "site.rollback" && err == nil {
			warnRollbackCapacity(ctx, db, docker, s)
		}
		return err
	})
}

func (m SiteManager) publish(ctx context.Context, db *inventory.Store, s site.Site, mode, op string, docker candidateEngine) error {
	return m.publishAs(ctx, db, s, "", mode, op, docker)
}

// publishAs also gives a private site its first public name.
func (m SiteManager) publishAs(ctx context.Context, db *inventory.Store, s site.Site, address, mode, op string, docker candidateEngine) error {
	// The new release already runs as the site it is about to become.
	renamed := op == "site.cutover" || op == publishOp
	if !s.Direct() {
		release := s
		if renamed {
			release.Recovery = false
		}
		if err := checkCandidateBridge(ctx, db, docker, release); err != nil {
			return err
		}
	}
	before, after, next, err := configsAs(db, s, address, mode)
	if err != nil {
		return err
	}
	var p inventory.Change
	var key []byte
	if op == publishOp {
		if key, err = os.ReadFile(m.host.key()); err != nil {
			return err
		}
		defer clear(key)
		p, err = db.BeginPublishRoute(s, address, mode)
	} else {
		p, err = db.BeginRoute(s, mode, op)
	}
	if err != nil {
		return err
	}
	if err = m.syncProcesses(ctx, db, s, true, ""); err != nil {
		return errors.Join(err, m.abortSwitch(db, p, s, true))
	}
	if err = m.checkPublication(ctx, db, s, mode); err != nil {
		cleanup := m.abortSwitch(db, p, s, true)
		// Only direct rollback staged this candidate solely for this switch.
		// Keep a user's activation candidate and any unsettled route intact.
		if cleanup == nil && op == "site.rollback" && s.Direct() {
			cleanup = db.DiscardArtifact(s)
		}
		return errors.Join(err, cleanup)
	}
	// Files that were lost must not stop the switch.
	if _, err = m.protect(db, next, inventory.VisitorChange{All: true}, false); err != nil {
		return errors.Join(err, m.abortSwitch(db, p, s, false))
	}
	if err = m.router.Install(ctx, before, after, false); err == nil {
		err = m.verify(ctx, next)
	} else if errors.Is(err, routing.ErrUntouched) {
		return errors.Join(err, m.abortSwitch(db, p, s, false))
	}
	if err != nil && op == publishOp {
		err = errors.Join(agent.Refusal("https_failed"), err)
	}
	if err == nil && !s.Direct() {
		probe := s
		if renamed {
			probe = next
		}
		err = checkReady(ctx, docker, probe)
	}
	if err != nil {
		return errors.Join(err, m.restore(db, p, s, before, after))
	}
	// A commit error can be ambiguous. Consult SQLite again on reconcile
	// rather than routing away from an already committed revision.
	if op == publishOp {
		next.Config, err = db.CommitPublish(p, s, key)
		next.Active.Config = next.Config
	} else {
		err = db.CommitRoute(p)
	}
	if errors.Is(err, inventory.CIStoppedKey) {
		// This refusal wrote nothing, so the earlier version still counts.
		return errors.Join(err, m.restore(db, p, s, before, after))
	}
	if err != nil {
		return fmt.Errorf("commit outcome uncertain; run keelstead site reconcile: %w", err)
	}
	if op == publishOp {
		if err = m.closePreview(ctx, db, p, next); err != nil {
			return err
		}
	}
	if s.Direct() {
		return db.FinishRoute(p.ID, true)
	}
	return m.finishSwitch(ctx, db, docker, p, next, s.Active)
}

func configs(db *inventory.Store, s site.Site, mode string) (routing.Config, routing.Config, site.Site, error) {
	return configsAs(db, s, "", mode)
}

// configsAs keeps the temporary address of a private site beside its public
// name. See closePreview.
func configsAs(db *inventory.Store, s site.Site, address, mode string) (routing.Config, routing.Config, site.Site, error) {
	next := s
	if address != "" || s.Recovery && mode == "public" {
		var e error
		if address != "" {
			next, e = db.PublishTarget(s, address)
		} else {
			next, e = db.CutoverTarget(s)
		}
		if e != nil {
			return routing.Config{}, routing.Config{}, site.Site{}, e
		}
	}
	// The site has the port, health path and limits of its new version from
	// the switch on. See commitServing in the inventory.
	next = next.As(s.Candidate)
	next.GraceSeconds = cmp.Or(s.Candidate.Serving.GraceSeconds, next.GraceSeconds)
	next.Revision++
	next.Mode = mode
	next.Active = s.Candidate
	routes := []site.Site{next}
	if address != "" {
		routes = append(routes, s)
	}
	before, after, err := renderChange(db, routes...)
	return before, after, next, err
}

// renderChange returns the routes as they are recorded and with one site as
// given. Only a site that is going online has two entries.
func renderChange(db *inventory.Store, next ...site.Site) (routing.Config, routing.Config, error) {
	items, err := db.Sites()
	if err != nil {
		return routing.Config{}, routing.Config{}, err
	}
	before, err := routing.Render(items)
	if err != nil {
		return routing.Config{}, routing.Config{}, err
	}
	var changed []site.Site
	for _, item := range items {
		if item.ServerID != next[0].ServerID {
			return routing.Config{}, routing.Config{}, errors.New("foreign site in route set")
		}
		if item.ID == next[0].ID {
			changed = append(changed, next...)
		} else {
			changed = append(changed, item)
		}
	}
	after, err := routing.Render(changed)
	return before, after, err
}

func (m SiteManager) verify(ctx context.Context, s site.Site) error {
	timeout := 12 * time.Second
	if s.Mode == "public" {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		err := m.router.Verify(ctx, s)
		if router, ok := m.router.(protectRouter); ok && err == nil {
			err = router.VerifyProtection(ctx, s)
		}
		if err == nil {
			return m.privateFiles(ctx, s)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("HTTPS verification failed: %w", err)
		case <-time.After(350 * time.Millisecond):
		}
	}
}

func (m SiteManager) restore(db *inventory.Store, p inventory.Change, s site.Site, before, after routing.Config) error {
	// Whatever happens to the route, the version online runs again.
	back := m.swapBack(db, s)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	err := m.router.Restore(ctx, after, before, s)
	if err != nil {
		return errors.Join(fmt.Errorf("route recovery incomplete; run keelstead site reconcile: %w", err), back)
	}
	return errors.Join(m.abortSwitch(db, p, s, false), back)
}

func (m SiteManager) abortSwitch(db *inventory.Store, p inventory.Change, s site.Site, partial bool) error {
	if err := db.FinishRoute(p.ID, false); err != nil {
		return err
	}
	return m.resumeProcesses(db, s, partial)
}

// A failed process start must not roll traffic back across a commit or
// leave the host-wide route journal blocking repairs on unrelated sites.
func (m SiteManager) finishSwitch(ctx context.Context, db *inventory.Store, d candidateEngine, p inventory.Change, s site.Site, previous site.Candidate) error {
	// Keep the journal pending through cleanup and any memory retry.
	release := sync.OnceValue(func() error { return removePrevious(d, s, previous) })
	pass := processPass{}
	if previous.ID != "" {
		pass.releaseWeb = release
	}
	// On recovery a failed runtime check must prevent new process starts
	// without leaving a committed switch blocking every other site.
	var err error
	if p.Step == "draining" && s.SameRuntime() {
		probe := s
		probe.Candidate = s.Active
		check, cancel := context.WithTimeout(ctx, 45*time.Second)
		err = checkReady(check, d, probe)
		cancel()
	}
	if err == nil {
		err = m.runProcesses(ctx, db, s, pass)
	}
	if err != nil {
		err = fmt.Errorf("route committed, switched to revision %d with background work pending: %w", s.Revision, err)
	}
	if cleanup := release(); cleanup != nil {
		return errors.Join(err, cleanup)
	}
	if err = errors.Join(err, db.FinishRoute(p.ID, true)); err == nil && previous.FromFiles() {
		// The folder for uploads of the version that is gone. One that a command
		// or a worker still has, and one that cannot be removed, waits for the
		// next sweep.
		if now, e := db.Site(s.Domain); e == nil {
			_ = m.sweepTemporary(ctx, db, now)
		}
	}
	return err
}

// graceTime is how long an operation may take that waits for a container to end.
func graceTime(c site.Candidate, rest time.Duration) time.Duration {
	return time.Duration(c.Grace())*time.Second + rest
}

func removePrevious(docker candidateEngine, s site.Site, previous site.Candidate) error {
	if previous.ID != "" {
		// The grace period that is online now applies, so a longer one already
		// helps the requests this container still has.
		previous.Serving.GraceSeconds = s.Active.Grace()
		ctx, cancel := context.WithTimeout(context.Background(), graceTime(previous, 20*time.Second))
		defer cancel()
		previous.Step = "draining"
		s.Candidate = previous
		if err := docker.Remove(ctx, s); err != nil {
			return fmt.Errorf("route committed, cleanup pending; run keelstead site reconcile: %w", err)
		}
	}
	return nil
}

// Reconcile always restores the last SQLite commit, including when a process
// died between writing the Caddyfile and recording the reload outcome.
func (m SiteManager) Reconcile(ctx context.Context) error {
	return m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) (err error) {
		busy, err := m.host.reservations(ctx)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, reconcileRequests(db, busy.Request, busy.WorkRequest)) }()
		broken := m.repairCertificates(db)
		reload, unprotected := m.repairProtection(db)
		defer func() { err = errors.Join(err, broken, unprotected) }()
		if p, e := db.PendingRetirement(); e != nil {
			return e
		} else if p.ID != "" {
			return fmt.Errorf("interrupted retirement; preview and confirm site delete %s again", p.Domain)
		}
		if p, err := db.PendingCommand(); err != nil {
			return err
		} else if p.ID != "" {
			if busy.has(p.Domain) {
				return errors.New("repair target reserved for capture")
			}
			s, err := db.Site(p.Domain)
			if err != nil {
				return err
			}
			if s.ServerID != h.ID || p.ID == s.Active.ID || p.ID == s.Candidate.ID {
				return errors.New("invalid interrupted job")
			}
			if p.Deploy {
				return errors.Join(m.settleStep(ctx, db, s, p.ID, false), m.reconcileCandidates(db, h, busy))
			}
			d, err := m.connect()
			if err != nil {
				return err
			}
			defer d.Close()
			s.Candidate = site.Candidate{ID: p.ID}
			return resumeCommand(db, d, s, p)
		}
		if power, err := db.PendingPower(); err != nil {
			return err
		} else if power.ID != "" {
			if busy.has(power.Domain) {
				return errors.New("repair target reserved for capture")
			}
			s, err := db.Site(power.Domain)
			if err != nil {
				return err
			}
			if s.ServerID != h.ID || s.Revision == 0 {
				return errors.New("invalid lifecycle job")
			}
			return m.applyPower(ctx, db, s, power, true)
		}
		if e, err := db.PendingRouteEdit(); err != nil || e.ID != "" {
			return errors.Join(err, m.repairRouteEdit(ctx, db, h, e, busy))
		}
		p, err := db.PendingRoute()
		if err != nil {
			return err
		}
		if p.ID == "" {
			if reload { // The files were lost or damaged. A change of a route loads them itself.
				defer func() { err = errors.Join(err, m.reloadProtection(ctx)) }()
			}
			return errors.Join(m.reconcileCandidates(db, h, busy), m.reconcileMoves(ctx, db, h, busy), m.reconcileParts(ctx, db, h, busy), m.reconcileProcesses(ctx, db, h, busy), m.sweepLeft(ctx, db, h, busy), m.sweepPackages(ctx, h), m.host.cleanCaptures())
		}
		if busy.has(p.Domain) {
			return errors.New("route reserved for capture")
		}
		return m.repairRoute(ctx, db, h, p)
	})
}

// repairRoute returns visitors to the last committed revision, or finishes the
// cleanup after a committed one.
func (m SiteManager) repairRoute(ctx context.Context, db *inventory.Store, h inventory.Server, p inventory.Change) error {
	s, err := db.Site(p.Domain)
	if err != nil {
		return err
	}
	if s.ServerID != h.ID {
		return errors.New("foreign route change")
	}
	if p.Step == "switching" && s.Candidate.ID == p.CandidateID && s.Revision+1 == p.Revision {
		before, after, _, err := configsAs(db, s, p.Address, p.Mode)
		if err != nil {
			return err
		}
		return errors.Join(m.restore(db, p, s, before, after), m.closeNext(db, s))
	}
	if p.Step != "draining" || s.Active.ID != p.CandidateID || s.Revision != p.Revision {
		return errors.New("inconsistent route journal")
	}
	if p.Address != "" {
		if err = m.closePreview(ctx, db, p, s); err != nil {
			return err
		}
	} else {
		committed, _, err := renderChange(db, s)
		if err != nil {
			return err
		}
		verifyCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err = m.router.Confirm(verifyCtx, committed, s); err != nil {
			return err
		}
	}
	if s.Direct() {
		return db.FinishRoute(p.ID, true)
	}
	docker, err := m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	var previous site.Candidate
	if p.Revision > 1 {
		previous, _, err = db.Deployment(s, p.Revision-1)
		if err != nil {
			return err
		}
	}
	return m.finishSwitch(ctx, db, docker, p, s, previous)
}
