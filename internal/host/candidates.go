// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type candidateEngine interface {
	CheckNewBridges(context.Context, int) error
	CheckBridge(context.Context, site.Site, []site.Process, int) error
	CommandExit(context.Context, site.Site) (int, error)
	Command(context.Context, site.Site, site.Environment, []string, io.Writer) (int, error)
	Runtime(context.Context, site.Site) (string, error)
	Pull(context.Context, string) (string, error)
	LocalImage(ctx context.Context, image, recorded string) error
	CheckFolder(context.Context, site.Site) (string, error)
	SweepFolderChecks(context.Context, string, func(string) bool) error
	Create(context.Context, site.Site, site.Environment) (string, error)
	Start(context.Context, site.Site) error
	Binding(context.Context, site.Site) (uint16, error)
	Remove(context.Context, site.Site) error
	Inspect(context.Context, site.Site) (site.Runtime, error)
	Stop(context.Context, site.Site) error
	Logs(context.Context, site.Site, int, bool, io.Writer, []string) error
	UsedFolders(context.Context) ([]engine.UsedFolder, error)
	Close() error
}

type unfinishedOperation struct {
	id, kind string
}

func (e *unfinishedOperation) Error() string {
	return "unfinished " + e.kind + "; run keelstead site reconcile"
}

func requireSettled(db *inventory.Store) error {
	if p, err := db.PendingCommand(); err != nil {
		return err
	} else if p.ID != "" {
		return &unfinishedOperation{p.ID, "one-off command"}
	}
	if p, err := db.PendingPower(); err != nil {
		return err
	} else if p.ID != "" {
		return &unfinishedOperation{p.ID, "start or stop"}
	}
	if p, err := db.PendingRoute(); err != nil {
		return err
	} else if p.ID != "" {
		return &unfinishedOperation{p.ID, "route change"}
	}
	if e, err := db.PendingRouteEdit(); err != nil {
		return err
	} else if e.ID != "" {
		return &unfinishedOperation{e.ID, "change of names, certificates or routing"}
	}
	return nil
}

func (m SiteManager) writeSite(domain string, fn func(*inventory.Store, site.Site) error) error {
	return m.updateSite(context.Background(), domain, false, fn)
}
func (m SiteManager) updateSite(ctx context.Context, domain string, retiring bool, fn func(*inventory.Store, site.Site) error) error {
	domain, err := site.Domain(domain)
	if err != nil {
		return err
	}
	return m.inventoryContext(targets(ctx, domain), true, func(db *inventory.Store, h inventory.Server) error {
		if err := requireSettled(db); err != nil {
			return err
		}
		item, err := db.Site(domain)
		if err != nil {
			return err
		}
		if item.ServerID != h.ID {
			return errors.New("site belongs to another server")
		}
		if p, e := db.PendingRetirement(); e != nil {
			return e
		} else if p.ID != "" && (!retiring || p.SiteID != item.ID) {
			return fmt.Errorf("interrupted retirement; preview and confirm site delete %s again", p.Domain)
		}
		return fn(db, item)
	})
}

func (m SiteManager) Authorize(domain, repo string) error {
	return m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
		if s.Direct() {
			return errContainerOnly
		}
		if s.EnvironmentName == "staging" && s.Repository == "" {
			if !s.Container() {
				return errors.New("unsupported staging runtime")
			}
			prod, err := db.StagingSource(s)
			if err != nil {
				return err
			}
			if repo != prod.Repository {
				return errors.New("authorize the source repository explicitly on staging")
			}
		}
		return db.Authorize(s, repo)
	})
}

func (m SiteManager) Launch(ctx context.Context, domain, image string, expected int64) (site.Candidate, error) {
	return m.LaunchFolder(ctx, domain, image, nil, expected)
}

// LaunchFolder prepares a release that starts in, or serves, the chosen
// folder. Nil keeps the active choice and an empty value clears it.
func (m SiteManager) LaunchFolder(ctx context.Context, domain, image string, folder *string, expected int64) (site.Candidate, error) {
	return m.LaunchServing(ctx, domain, image, folder, site.Serving{}, expected)
}

// LaunchServing also names another port or health path for this release. The
// site itself gets them when the release goes online.
func (m SiteManager) LaunchServing(ctx context.Context, domain, image string, folder *string, serving site.Serving, expected int64) (site.Candidate, error) {
	var result site.Candidate
	err := m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		var e error
		result, e = m.launchPrivate(ctx, db, s, site.Release{Image: image, Folder: chosenFolder(s, folder), Names: s.Active.Names, Serving: serving}, expected, "")
		return e
	})
	return result, err
}

func chosenFolder(s site.Site, folder *string) string {
	if folder == nil {
		return s.Active.Folder
	}
	return s.PlainFolder(*folder)
}

func checkFolderChoice(db *inventory.Store, s site.Site, c site.Candidate) error {
	return folderRefusal(db.CheckFolder(s, c))
}

// checkServingChoice refuses a port, health path or limit that the site cannot
// have, or this inventory cannot save, before anything is started.
func checkServingChoice(db *inventory.Store, s site.Site, v site.Serving) error {
	if err := s.ValidateServing(v); err != nil {
		return errors.Join(agent.Refusal("invalid"), err)
	}
	if err := checkHealthPath(s, cmp.Or(v.Health, s.Health)); err != nil {
		return err
	}
	ready, err := db.ServingReady()
	if err != nil || ready || s.Serve(v) == s.Serve(site.Serving{}) {
		return err
	}
	return errors.Join(agent.Refusal("upgrade_required"), site.ServingUpgrade)
}

// folderRefusal keeps the reason for the agent and dashboard.
func folderRefusal(err error) error {
	var code site.FolderError
	var folders site.FoldersError
	var files site.FilesError
	var start site.StartError
	var page site.StaticError
	var origin site.OriginError
	var said agent.Refusal
	switch {
	case errors.As(err, &said):
		return err
	case errors.Is(err, site.OriginStatus):
		return errors.Join(agent.Refusal(site.OriginStatus), err)
	case errors.As(err, &origin):
		return errors.Join(agent.Refusal(origin), err)
	case errors.As(err, &code):
		return errors.Join(agent.Refusal(code), err)
	case errors.As(err, &folders):
		return errors.Join(agent.Refusal(folders), err)
	case errors.As(err, &files):
		return errors.Join(agent.Refusal(files), err)
	case errors.As(err, &start):
		return errors.Join(agent.Refusal(start), err)
	case errors.As(err, &page):
		return errors.Join(agent.Refusal(page), err)
	}
	return err
}

func savedRefusal(err error) error {
	if errors.Is(err, inventory.ErrSavedFiles) {
		return errors.Join(agent.Refusal("stale_plan"), err)
	}
	return err
}

func (m SiteManager) requireServices() error {
	for _, check := range m.services() {
		if check.Err != nil {
			return fmt.Errorf("%s: %w", check.Name, check.Err)
		}
	}
	return nil
}

func (m SiteManager) launchPrivate(ctx context.Context, db *inventory.Store, s site.Site, r site.Release, expected int64, tested string) (site.Candidate, error) {
	if s.Direct() {
		return site.Candidate{}, errContainerOnly
	}
	if err := s.Allows(r.Image); err != nil {
		return site.Candidate{}, err
	}
	if expected != s.Revision {
		return site.Candidate{}, errors.New("active revision changed")
	}
	r = s.Inherit(r)
	if err := db.TakeClients(&s, r); err != nil {
		return site.Candidate{}, savedRefusal(err)
	}
	r, err := db.NextRelease(s, r)
	if err != nil {
		return site.Candidate{}, folderRefusal(err)
	}
	next := site.Candidate{Image: r.Image, Folder: r.Folder, Tree: r.Tree}
	if err := canWait(ctx, s, next); err != nil {
		return site.Candidate{}, err
	}
	if err := checkFolderChoice(db, s, next); err != nil {
		return site.Candidate{}, err
	}
	c := s.Candidate
	if err := checkServingChoice(db, s, r.Serving); err != nil {
		return site.Candidate{}, err
	}
	next.Serving = s.Serve(r.Serving)
	if c.Open() && (c.Step != "ready" || !c.SameRelease(next) || s.As(c).Moves(next.Serving)) {
		return site.Candidate{}, inventory.Waiting(s)
	}
	if err := m.requireServices(); err != nil {
		return site.Candidate{}, err
	}
	if err := ctx.Err(); err != nil {
		return site.Candidate{}, err
	}
	docker, err := m.connect()
	if err != nil {
		return site.Candidate{}, err
	}
	defer docker.Close()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute+r.Tree.CommandTime()+s.As(next).MoreTime())
	defer cancel()
	if c.Step == "ready" {
		if s.SameRuntime() && tested != "" && c.Runtime != tested {
			return site.Candidate{}, errors.New("candidate runtime differs from the tested release")
		}
		if err = checkCandidateBridge(ctx, db, docker, s); err != nil {
			return site.Candidate{}, err
		}
		if err = firstCheck(ctx, db, docker, s); err != nil {
			return site.Candidate{}, notReady(db, s, err)
		}
		return c, nil
	}
	if err = checkNewRelease(ctx, db, docker, s); err != nil {
		return site.Candidate{}, err
	}
	if p := pushOf(ctx); p != nil {
		s.Candidate, err = db.BeginCIRelease(s, r, expected, p.grant.Actor, p.grant.Mode)
		err = keyError(err)
	} else {
		s.Candidate, err = db.BeginRelease(s, r, expected)
	}
	if err != nil {
		return site.Candidate{}, savedRefusal(err)
	}
	return m.start(ctx, db, docker, s, tested, func(ctx context.Context, db *inventory.Store, docker candidateEngine, s site.Site) error {
		if s.Revision == 0 {
			if err := m.copyMoves(ctx, db, s, &s.Candidate); err != nil {
				return err
			}
		}
		return firstCheck(ctx, db, docker, s)
	})
}

// firstCheck is the check of a private version. The first version of a site
// or a staging copy may fail as long as its commands still have to run, because
// they make its tables. The full check follows them, before it goes online.
func firstCheck(ctx context.Context, db *inventory.Store, docker candidateEngine, s site.Site) error {
	early, err := commandsAhead(db, s)
	if err != nil {
		return err
	}
	if early {
		return checkAnswer(ctx, docker, s, s.WaitAnswer)
	}
	return checkReady(ctx, docker, s)
}

// commandsAhead reports a first version whose commands or migration did not
// run yet.
func commandsAhead(db *inventory.Store, s site.Site) (bool, error) {
	if s.Revision > 0 {
		return false, nil
	}
	c, err := db.OpenChange(s.ID)
	if err != nil || c.ID != "" {
		return stageOpen(c, "migrate"), err
	}
	set, err := db.Commands(s.ID)
	if err != nil || set.Empty() || !set.Approved {
		return false, err
	}
	_, known, err := db.VersionDone(s.Candidate.ID)
	return !known, err
}

// notReady refuses a version that will be removed, and keeps what it answered
// for the page of the job.
func notReady(db *inventory.Store, s site.Site, err error) error {
	return errors.Join(unready(err), db.SaveFailure(s.Candidate, startFailure(readinessFailed(err), err)))
}

// unready keeps a better reason than a health page without an answer.
func unready(err error) error {
	var code agent.Refusal
	if errors.As(err, &code) {
		return err
	}
	return errors.Join(agent.Refusal("readiness_failed"), err)
}

func readinessFailed(err error) string {
	var last *site.NotReady
	if errors.As(err, &last) {
		return inventory.ReadinessFailure(last.Status)
	}
	return inventory.ReadinessFailure(0)
}

func checkReady(ctx context.Context, docker candidateEngine, s site.Site) error {
	return checkAnswer(ctx, docker, s, s.WaitReady)
}

func checkAnswer(ctx context.Context, docker candidateEngine, s site.Site, wait func(context.Context, uint16) error) error {
	port, err := docker.Binding(ctx, s)
	if err != nil || port != s.Candidate.Port {
		return errors.Join(errors.New("candidate binding changed"), noPort(ctx, docker, s, err))
	}
	if s.StartTime() > site.ReadyTime {
		err = waitRunning(ctx, docker, s, port, wait)
	} else {
		err = wait(ctx, port)
	}
	if err != nil {
		return err
	}
	if current, err := docker.Binding(ctx, s); err != nil || current != port {
		return errors.Join(errors.New("candidate changed during readiness check"), noPort(ctx, docker, s, err))
	}
	// A fresh probe is recorded by launch. Recheck persisted candidates
	// and active releases before relying on an earlier probe.
	if s.SameRuntime() && s.Candidate.Step != "probing" {
		runtime, err := docker.Runtime(ctx, s)
		if err != nil {
			return fmt.Errorf("%s runtime check failed: %w", languages[s.Type].name, err)
		}
		if runtime != s.Candidate.Runtime || !s.ValidRuntime(runtime) {
			return errors.New(languages[s.Type].name + " runtime differs from the tested release")
		}
	}
	return nil
}

// launch starts a version that goes online at once, so it must be well.
func (m SiteManager) launch(ctx context.Context, db *inventory.Store, docker candidateEngine, s site.Site, tested string) (site.Candidate, error) {
	return m.start(ctx, db, docker, s, tested, func(ctx context.Context, _ *inventory.Store, docker candidateEngine, s site.Site) error {
		return checkReady(ctx, docker, s)
	})
}

func (m SiteManager) start(ctx context.Context, db *inventory.Store, docker candidateEngine, s site.Site, tested string, check func(context.Context, *inventory.Store, candidateEngine, site.Site) error) (site.Candidate, error) {
	c := &s.Candidate
	failed := func(reason string, cause error) (site.Candidate, error) {
		c.Failure = startFailure(reason, cause)
		cleanupErr := m.removeCandidate(db, docker, s, "failed")
		return site.Candidate{}, errors.Join(fmt.Errorf("%s: %w", reason, cause), cleanupErr)
	}
	// Only a release that already ran here has a recorded image.
	id, err := c.ImageID, error(nil)
	c.ImageID = ""
	known := engine.Keeping(ctx, s, *c)
	if id == "" || docker.LocalImage(known, c.Image, id) != nil {
		id, err = docker.Pull(withLogins(known, db, nil), c.Image)
	}
	if err != nil {
		return failed("image verification failed", imageRefusal(err))
	}
	if err = db.AdvanceCandidate(c, "creating", "linux/"+runtime.GOARCH, id); err != nil {
		return failed("release recording failed", err)
	}
	if c.Folder != "" || s.StopsFirst(*c) {
		if _, err = docker.CheckFolder(ctx, s); err != nil {
			return failed("folder check failed", folderRefusal(err))
		}
	}
	env, err := m.environment(db, s, *c)
	if err != nil {
		return failed("configuration failed", err)
	}
	if err = m.openVersion(ctx, db, &s, env); err != nil {
		return failed("files not ready", folderRefusal(err))
	}
	c.ContainerID, err = docker.Create(ctx, s, env)
	if err != nil {
		return failed("creation failed", err)
	}
	if err = db.AdvanceCandidate(c, "starting", "", ""); err != nil {
		return failed("container recording failed", err)
	}
	// A long image pull may outlive the initial policy check.
	if s.Isolated() {
		if err = m.requireServices(); err != nil {
			return failed("staging prerequisites changed", err)
		}
	}
	if err = m.giveWay(ctx, db, docker, s); err != nil {
		return failed("the version online did not stop", err)
	}
	if err = docker.Start(ctx, s); err != nil {
		return failed("start failed", err)
	}
	c.Port, err = docker.Binding(ctx, s)
	if err != nil {
		return failed("binding verification failed", noPort(ctx, docker, s, err))
	}
	if err = db.AdvanceCandidate(c, "probing", "", ""); err != nil {
		return failed("port recording failed", err)
	}
	if err = check(ctx, db, docker, s); errors.Is(err, wordpressAddress) {
		return failed("database address failed", err)
	} else if err != nil {
		return failed(readinessFailed(err), unready(err))
	}
	if s.Type != "docker" {
		c.Runtime, err = docker.Runtime(ctx, s)
		if err != nil {
			return failed("runtime check failed", err)
		}
		if s.SameRuntime() && (!s.ValidRuntime(c.Runtime) || tested != "" && c.Runtime != tested) {
			return failed("runtime check failed", errors.New(languages[s.Type].name+" runtime invalid or different from the tested release"))
		}
	}
	if err = db.AdvanceCandidate(c, "ready", "", ""); err != nil {
		return failed("readiness recording failed", err)
	}
	return *c, nil
}

func (m SiteManager) removeCandidate(db *inventory.Store, docker candidateEngine, s site.Site, final string) error {
	c := &s.Candidate
	if c.Step != "removing" {
		if err := db.AdvanceCandidate(c, "removing", "", ""); err != nil {
			return err
		}
	}
	first := yields(s)
	if first {
		_ = stopNext(db, docker, s) // What does not stop is removed below.
	}
	// Use a fresh deadline for compensation even after a canceled pull or probe.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := errors.Join(docker.Remove(ctx, s), endFileCommands(ctx, docker, s)); err != nil {
		return fmt.Errorf("cleanup incomplete, retry site discard: %w", err)
	}
	m.host.dropTemporary(s, c.ID)
	if !first {
		return db.AdvanceCandidate(c, final, "", "")
	}
	back, err := m.comeBack(db, docker, s)
	if !back {
		return fmt.Errorf("the version before did not start again, run site reconcile: %w", err)
	}
	if e := db.AdvanceCandidate(c, final, "", ""); e != nil {
		return errors.Join(err, e)
	}
	old, e := siteByID(db, s.ID)
	if e == nil && !old.Stopped {
		e = m.resumeProcesses(db, old, true)
	}
	return errors.Join(err, e)
}

func (m SiteManager) Discard(domain, id string) error {
	return m.discard(context.Background(), domain, id)
}
func (m SiteManager) discard(ctx context.Context, domain, id string) error {
	return m.updateSite(ctx, domain, false, func(db *inventory.Store, s site.Site) error {
		if !s.Candidate.Open() || s.Candidate.ID != id {
			return errors.New("no matching private candidate")
		}
		if s.Direct() {
			return db.DiscardArtifact(s)
		}
		docker, err := m.connect()
		if err != nil {
			return err
		}
		defer docker.Close()
		_, renamed, e := db.OneSwitch(id)
		if e != nil {
			return e
		}
		if renamed {
			s.Recovery = false
		}
		return m.removeCandidate(db, docker, s, "discarded")
	})
}

// waitsForOperator reports a private release that somebody can put online. Any
// other one belongs to a request that still works, or to nobody.
func waitsForOperator(db *inventory.Store, c site.Candidate) (bool, error) {
	if c.Step != "ready" {
		return false, nil
	}
	// If its commands did not all finish, it can never go online.
	if done, known, err := db.VersionDone(c.ID); err != nil || known && !done {
		return false, err
	}
	if single, _, err := db.OneSwitch(c.ID); err != nil || single {
		return false, err
	}
	if promotion, err := db.IsPromotion(c.ID); err != nil || promotion {
		return false, err
	}
	restart, err := db.RestartOnly(c.ID)
	return !restart, err
}

// With the writer lock held and no route change pending, any incomplete
// launch is abandoned. Only ordinary ready candidates are operator checkpoints.
func (m SiteManager) reconcileCandidates(db *inventory.Store, h inventory.Server, busy ticketScope) error {
	if err := m.sweepRouteFiles(db); err != nil {
		return err
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	var docker candidateEngine
	for _, s := range items {
		if busy.has(s.Domain) {
			continue
		}
		c := &s.Candidate
		if !c.Open() {
			continue
		}
		if !yields(s) {
			if waits, e := waitsForOperator(db, *c); e != nil {
				return e
			} else if waits {
				continue
			}
		}
		_, renamed, e := db.OneSwitch(c.ID)
		if e != nil {
			return e
		}
		if renamed {
			s.Recovery = false
		}
		done, known, err := db.VersionDone(c.ID)
		if err != nil {
			return err
		}
		if s.ServerID != h.ID || c.ID == s.Active.ID || (c.ContainerID != "" && c.ContainerID == s.Active.ContainerID) {
			return errors.New("invalid cleanup target")
		}
		if s.Direct() {
			if err := db.DiscardArtifact(s); err != nil {
				return err
			}
			continue
		}
		if docker == nil {
			docker, err = m.connect()
			if err != nil {
				return err
			}
			defer docker.Close()
		}
		final := "failed"
		if c.Step == "ready" && known && !done {
			final = "discarded" // It passed its checks.
		} else if c.Failure == "" {
			c.Failure = "interrupted deployment"
		}
		if err = m.removeCandidate(db, docker, s, final); err != nil {
			return err
		}
	}
	return nil
}

// Only a killed folder check leaves its container behind. It never started
// and has no journal of its own because it changes nothing. Commands without a
// record go in the same pass.
func (m SiteManager) sweepFolderChecks(ctx context.Context, db *inventory.Store, h inventory.Server, busy ticketScope) error {
	if ready, err := db.FoldersReady(); err != nil || !ready {
		return err
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	files, err := db.FilesReady()
	if err != nil {
		return err
	}
	skip := map[string]bool{}
	containers := false
	for _, s := range items {
		containers = containers || s.Container()
		skip[s.ID] = busy.has(s.Domain)
		if files && !skip[s.ID] {
			if err = db.AbandonFiles(s.ID); err != nil {
				return err
			}
		}
	}
	if !containers {
		return nil
	}
	docker, err := m.connect()
	if err != nil {
		return err
	}
	defer docker.Close()
	reserved := func(id string) bool { return skip[id] }
	return errors.Join(docker.SweepFolderChecks(ctx, h.ID, reserved), m.sweepCommands(ctx, db, h, docker, reserved))
}
