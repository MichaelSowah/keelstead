// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Two versions must never write in the same kept folders. So the version online
// stops before the next one starts, and comes back if that one does not go
// online.
//
// Nothing of its own records that the old version stopped. It only ever does
// while the next one is open in the journal, and that one is closed only after
// it is gone and the old version runs again. Every repair goes through
// removeCandidate, so it ends the same way wherever an earlier one was cut off.

// yields reports an open version for which the one online stops, or has stopped.
func yields(s site.Site) bool {
	return s.Revision > 0 && s.Candidate.Open() && s.Candidate.ID != s.Active.ID && s.StopsFirst(s.Candidate)
}

type oneGoKey struct{}

// inOneGo marks a request that puts its new version online by itself. On a site
// that stops first nothing else can start one: it would wait for somebody while
// the site is off.
func inOneGo(ctx context.Context) context.Context { return context.WithValue(ctx, oneGoKey{}, true) }

var errStopsFirst = agent.Refusal("stops_first")

func canWait(ctx context.Context, s site.Site, next site.Candidate) error {
	if s.Revision == 0 || !s.StopsFirst(next) || ctx.Value(oneGoKey{}) != nil {
		return nil
	}
	return errors.Join(errStopsFirst, errors.New("this site has kept folders, so a new version cannot wait beside the one online; deploy it as an update"))
}

// giveWay stops the version online with its workers and cron jobs. The next one
// was made by then, but did not start yet.
func (m SiteManager) giveWay(ctx context.Context, db *inventory.Store, d candidateEngine, s site.Site) error {
	if !yields(s) {
		return nil
	}
	old, err := siteByID(db, s.ID) // The next one can have another name.
	if err != nil || old.Stopped {
		return err
	}
	if err = m.syncProcesses(ctx, db, old, true, ""); err != nil {
		return err
	}
	old.Candidate = old.Active
	if live, err := d.Inspect(ctx, old); err == nil && live.State == "missing" {
		return nil
	}
	return stopInstance(ctx, d, old)
}

// returnTime is how long the version that comes back may take. It ran before,
// and the host waits for it.
const returnTime = 2 * time.Minute

var errNotBack = agent.Refusal("previous_not_ready")

// comeBack starts the version online again. The next one must be gone or
// stopped. Back is false if a later try could still start it.
func (m SiteManager) comeBack(db *inventory.Store, d candidateEngine, s site.Site) (back bool, err error) {
	if !yields(s) {
		return true, nil
	}
	old, err := siteByID(db, s.ID)
	if err != nil {
		return false, err
	}
	if old.Stopped {
		return true, nil // Somebody stopped it before.
	}
	ctx, cancel := context.WithTimeout(context.Background(), returnTime)
	defer cancel()
	old.Candidate = old.Active
	live, err := d.Inspect(ctx, old)
	if err != nil {
		return false, err
	}
	switch live.State {
	case "missing":
		return true, errors.Join(errNotBack, errors.New("the container of the version online is missing; deploy a version again"))
	case "stopped":
		if err = m.host.emptyTemporary(ctx, old); err == nil {
			err = d.Start(ctx, old)
		}
		if err != nil {
			return false, errors.Join(errNotBack, err)
		}
	}
	if err = checkReady(ctx, d, old); err != nil {
		err = errors.Join(errNotBack, fmt.Errorf("the version before runs again, but its health page does not answer: %w", err))
	}
	return true, err
}

// swapBack stops the next version and starts the one online again, while the
// change of the route is still open.
func (m SiteManager) swapBack(db *inventory.Store, s site.Site) error {
	if !yields(s) {
		return nil
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	if err = stopNext(db, d, s); err != nil {
		return err
	}
	_, err = m.comeBack(db, d, s)
	return err
}

// closeNext removes the version whose switch was undone by a repair.
func (m SiteManager) closeNext(db *inventory.Store, s site.Site) error {
	now, err := siteByID(db, s.ID)
	if err != nil || !yields(now) {
		return err
	}
	if p, err := db.PendingRoute(); err != nil || p.ID != "" {
		return err // It is still needed to undo the route.
	}
	if now, err = asLaunched(db, now); err != nil {
		return err
	}
	d, err := m.connect()
	if err != nil {
		return err
	}
	defer d.Close()
	if now.Candidate.Failure == "" {
		now.Candidate.Failure = "interrupted deployment"
	}
	return m.removeCandidate(db, d, now, "failed")
}

// asLaunched is the site as its open version was started for it.
func asLaunched(db *inventory.Store, s site.Site) (site.Site, error) {
	_, renamed, err := db.OneSwitch(s.Candidate.ID)
	if renamed {
		s.Recovery = false
	}
	return s, err
}

// stopNext lets the application close its files.
func stopNext(db *inventory.Store, d candidateEngine, s site.Site) error {
	if s.Candidate.ContainerID == "" {
		return nil
	}
	s, err := asLaunched(db, s)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), graceTime(s.Candidate, 20*time.Second))
	defer cancel()
	if live, err := d.Inspect(ctx, s); err == nil && live.State == "missing" {
		return nil
	}
	return stopInstance(ctx, d, s)
}

// settleFirst brings the version online back after its switch failed. Any other
// site keeps the version that waits.
func (m SiteManager) settleFirst(db *inventory.Store, d candidateEngine, s site.Site, cause error) error {
	if cause == nil || !yields(s) {
		return cause
	}
	return m.settleSwitch(db, d, s, cause)
}

// dropWaiting does the same for an update that ended between two of its stages.
func (m SiteManager) dropWaiting(db *inventory.Store, domain, id string, cause error) error {
	s, err := db.Site(domain)
	if err != nil || !yields(s) || s.Candidate.ID != id {
		return errors.Join(cause, err)
	}
	ctx := context.WithValue(context.Background(), writerKey{}, queuedWriter{db, inventory.Server{ID: s.ServerID}})
	return errors.Join(cause, m.discard(ctx, domain, id))
}

// launchOnline starts a version of a staging copy that waits for its switch. If
// the version online had to stop for it, it cannot wait: its commands run and it
// goes online in the same request.
func (m SiteManager) launchOnline(ctx context.Context, db *inventory.Store, r agent.Request, launch func(context.Context) (site.Candidate, error)) (site.Candidate, error) {
	c, err := launch(inOneGo(ctx))
	if err != nil {
		return c, err
	}
	s, err := db.Site(r.Domain)
	if err != nil || !yields(s) {
		return c, err
	}
	chosen := *r.Selection
	chosen.Candidate, chosen.Visibility = c.ID, s.Mode
	r.Selection = &chosen
	if err = m.activateVersion(ctx, db, r); err != nil {
		err = m.dropWaiting(db, r.Domain, c.ID, err)
	}
	return c, err
}

// reviewOneGo adds what launchOnline does to the review of a version that would
// wait on any other site.
func reviewOneGo(db *inventory.Store, s site.Site, next site.Candidate, p *management.DeploymentPlan) error {
	if p.Interrupts = interrupts(s, next); !p.Interrupts || movedOnly(s, next) {
		return nil
	}
	if _, err := reviewCommands(db, s, next, "", p, nil); err != nil {
		return err
	}
	p.Migrate, p.BackupRequired = p.RetryMigration, false // As in reviewActivation.
	return nil
}

// stoppedFirst reports a site whose version online stopped for a next one that
// is still open.
func (m SiteManager) stoppedFirst(id string) (found bool) {
	_ = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := siteByID(db, id)
		found = err == nil && yields(s)
		return err
	})
	return
}

// keepVersions repairs sites whose change was cut off while the version online
// was stopped, and that no job of the agent repairs: a command in the terminal
// or a deployment from CI that was killed.
func (m SiteManager) keepVersions(ctx context.Context, tick <-chan time.Time) {
	for {
		_ = m.returnVersions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}

func (m SiteManager) returnVersions(ctx context.Context) error {
	var left []string
	look := func(db *inventory.Store, h inventory.Server) error {
		left = nil
		items, err := db.Sites()
		for _, s := range items {
			if s.ServerID == h.ID && yields(s) {
				left = append(left, s.ID)
			}
		}
		return err
	}
	if err := m.withInventory(false, look); err != nil || len(left) == 0 {
		return err
	}
	// Whoever still works on it has the writer lock or a reservation.
	ctx, cancel := context.WithTimeout(asCaller(ctx, agentWriter), 2*time.Second)
	defer cancel()
	return m.inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		if err := look(db, h); err != nil {
			return err
		}
		if p, err := db.PendingCommand(); err != nil || p.ID != "" {
			return err // Its command can still run. The recovery of its job waits for it.
		}
		busy, err := m.host.reservations(ctx)
		if err != nil {
			return err
		}
		var failures []error
		for _, id := range left {
			if s, err := siteByID(db, id); err != nil || busy.has(s.Domain) {
				failures = append(failures, err)
				continue
			}
			failures = append(failures, m.repairSite(db, h, id))
		}
		return errors.Join(failures...)
	})
}

// errStoppedItself is a new version whose program ended before it answered.
var errStoppedItself = agent.Refusal("container_stopped")

// errAdministrator is one whose last words were that it may not do something.
var errAdministrator = agent.Refusal("needs_administrator")

// pathError is a refusal about one folder. The path is all that is kept of what
// the image or its program said.
type pathError struct {
	agent.Refusal
	path string
}

func (e pathError) Error() string { return string(e.Refusal) + " " + e.path }
func (e pathError) Unwrap() error { return e.Refusal }

const lookEvery = time.Second

// waitRunning is wait for an application that may take minutes: it gives up as
// soon as the container ends or starts again.
func waitRunning(ctx context.Context, d candidateEngine, s site.Site, port uint16, wait func(context.Context, uint16) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- wait(ctx, port) }()
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	var started time.Time
	for {
		select {
		case err := <-done:
			if err != nil && hasEnded(context.WithoutCancel(ctx), d, s, &started) {
				return whyEnded(d, s)
			}
			return err
		case <-tick.C:
			if hasEnded(ctx, d, s, &started) {
				cancel()
				<-done
				return whyEnded(d, s)
			}
		}
	}
}

// hasEnded also reports a container that Docker started again: its program ended.
func hasEnded(ctx context.Context, d candidateEngine, s site.Site, started *time.Time) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	live, err := d.Inspect(ctx, s)
	if err != nil {
		return false
	}
	if live.State != "running" {
		return true
	}
	again := !started.IsZero() && !live.StartedAt.Equal(*started)
	*started = live.StartedAt
	return again
}

// noPort is a version whose port could not be read. Usually its program ended at
// once, and that says more.
func noPort(ctx context.Context, d candidateEngine, s site.Site, err error) error {
	if err == nil || !s.Candidate.Listed() {
		return err
	}
	ended := false
	if e, ok := d.(interface {
		Ended(ctx context.Context, s site.Site) bool
	}); ok {
		ended = e.Ended(ctx, s)
	} else {
		ended = hasEnded(ctx, d, s, new(time.Time))
	}
	if ended {
		return errors.Join(whyEnded(d, s), err)
	}
	return err
}

// whyEnded looks for a write outside the kept folders in the last lines.
func whyEnded(d candidateEngine, s site.Site) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out := tailBuffer{max: 64 << 10}
	_ = d.Logs(ctx, s, 100, false, &out, nil)
	if at, found := site.ReadOnlyPath(out.String()); found {
		return pathError{"read_only_folder", at}
	}
	if site.WantsAdministrator(out.String()) {
		return errAdministrator
	}
	return errStoppedItself
}

// tailBuffer keeps the end of what is written to it.
type tailBuffer struct {
	bytes.Buffer
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n, _ := b.Buffer.Write(p)
	if extra := b.Len() - b.max; extra > 0 {
		b.Next(extra)
	}
	return n, nil
}

// imageRefusal keeps the reason why an image cannot run on this site.
func imageRefusal(err error) error {
	var volume site.VolumeError
	if errors.As(err, &volume) {
		return errors.Join(pathError{agent.Refusal(volume.Code()), volume.Path}, err)
	}
	return folderRefusal(err)
}

// startFailure is the record of a failed start. It names a path only if the
// failure is about one.
func startFailure(reason string, err error) string {
	var at pathError
	if errors.As(err, &at) {
		return inventory.PathFailure(string(at.Refusal), at.path)
	}
	return reason
}
