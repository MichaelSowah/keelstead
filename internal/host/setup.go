// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// siteTools are the parts of the server a setup changes beside Docker and
// Caddy. The zero value is the real server.
type siteTools struct {
	database setupDatabase
	timers   func() scheduler
	points   func(ctx context.Context, name string) (string, error)
}

type setupDatabase interface {
	// Free reports site.ErrNameTaken when the server has one of these names.
	Free(context.Context, site.DatabaseChoice) error
	// Check opens the database with both logins.
	Check(ctx context.Context, d site.Database, app, ddl string) error
	Provision(ctx context.Context, d site.Database, app, ddl string) error
	// Empty reports that nothing was ever created in the database.
	Empty(context.Context, site.Database) (bool, error)
	Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error
	// Logins gives what the server keeps in place of each login's password.
	Logins(context.Context, site.Database) (map[string]string, error)
	// Version is the exact version of the database server.
	Version(context.Context) (string, error)

	// FreeUser reports site.ErrNameTaken when the server has another login
	// with this name.
	FreeUser(context.Context, site.Database, site.DatabaseUser) error
	AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error
	SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error
	SetApplicationPassword(ctx context.Context, d site.Database, password string) error
	RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, owner string) error
	SetOwnerPassword(ctx context.Context, d site.Database, password string) error
	// Close lets nobody in and ends every connection. Reopen undoes it.
	Close(context.Context, site.Database) (database.Access, error)
	Reopen(context.Context, site.Database, database.Access) error
	// Remove deletes the database and its logins, or what is left of them.
	Remove(context.Context, site.Database) error
}

type managedPostgres struct{}

func (managedPostgres) Free(ctx context.Context, c site.DatabaseChoice) error {
	return postgres.Free(ctx, c)
}
func (managedPostgres) Check(ctx context.Context, d site.Database, app, ddl string) error {
	return postgres.Check(ctx, d, app, ddl)
}

func (managedPostgres) Provision(ctx context.Context, d site.Database, app, ddl string) error {
	return postgres.ProvisionManaged(ctx, d, app, ddl)
}
func (managedPostgres) Logins(ctx context.Context, d site.Database) (map[string]string, error) {
	return postgres.Logins(ctx, d)
}
func (managedPostgres) Empty(ctx context.Context, d site.Database) (bool, error) {
	return postgres.Empty(ctx, d)
}

func (managedPostgres) Dump(ctx context.Context, d site.Database, f *os.File, at *time.Time, to io.Writer) error {
	return postgres.DumpSnapshotTo(ctx, d, f, at, to)
}

func (managedPostgres) Close(ctx context.Context, d site.Database) (database.Access, error) {
	return postgres.Close(ctx, d)
}

func (managedPostgres) Reopen(ctx context.Context, d site.Database, a database.Access) error {
	return postgres.Reopen(ctx, d, a)
}

func (managedPostgres) Remove(ctx context.Context, d site.Database) error {
	return postgres.Remove(ctx, d)
}

func (managedPostgres) Version(ctx context.Context) (string, error) { return postgres.Version(ctx) }

func (managedPostgres) FreeUser(ctx context.Context, d site.Database, u site.DatabaseUser) error {
	return postgres.FreeUser(ctx, d, u)
}

func (managedPostgres) AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return postgres.AddUser(ctx, d, u, verifier)
}

func (managedPostgres) SetApplicationPassword(ctx context.Context, d site.Database, password string) error {
	return postgres.SetApplicationPassword(ctx, d, password)
}

func (managedPostgres) SetUserPassword(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	return postgres.SetUserPassword(ctx, d, u, verifier)
}

func (managedPostgres) RemoveUser(ctx context.Context, d site.Database, u site.DatabaseUser, owner string) error {
	return postgres.RemoveUser(ctx, d, u, owner)
}

func (managedPostgres) SetOwnerPassword(ctx context.Context, d site.Database, password string) error {
	return postgres.SetOwnerPassword(ctx, d, password)
}

func (t siteTools) postgres() setupDatabase {
	if t.database == nil {
		return managedPostgres{}
	}
	return t.database
}

func (t siteTools) scheduler() scheduler {
	if t.timers != nil {
		return t.timers()
	}
	return scheduler{dir: scheduleDir, ctl: func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return helper.Command(ctx, "/usr/bin/systemctl", args...).Run()
	}}
}

// ManagementImage asks the registry what a typed image means now. The site
// later runs the digest shown, even if the tag moves.
func (m SiteManager) ManagementImage(ctx context.Context, image string) (out management.ImageLookup, err error) {
	ref, err := site.ParseImage(image)
	if err != nil {
		return out, agent.Refusal("invalid")
	}
	d, err := m.connect()
	if err != nil {
		return out, agent.Refusal("unavailable")
	}
	defer d.Close()
	registry, ok := d.(interface {
		Lookup(context.Context, string) (string, string, error)
	})
	if !ok {
		return out, agent.Refusal("unavailable")
	}
	out.Repository = ref.Repository
	out.Digest, out.Platform, err = registry.Lookup(ctx, image)
	out.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, engine.ErrImageMissing):
		err = agent.Refusal("image_not_found")
	case errors.Is(err, engine.ErrImagePrivate):
		err = agent.Refusal("image_private")
	case errors.Is(err, engine.ErrImagePlatform):
		err = agent.Refusal("wrong_platform")
	default:
		err = agent.Refusal("registry_unreachable")
	}
	return management.ImageLookup{}, err
}

var (
	_ agent.UpdateReader = SiteManager{}
	_ agent.SetupReader  = SiteManager{}
)

func isSetup(op string) bool { return op == "setup" || op == "setup-continue" }

// Operations of several stages may lose the host between two of them.
func inStages(op string) bool { return op == "update" || isSetup(op) }

var laravelDefaults = []string{"APP_KEY", "APP_ENV", "APP_URL", "LOG_CHANNEL", "VIEW_COMPILED_PATH"}

// setupNames lists what Keelstead supplies and what it leaves alone. A value
// set by the developer always wins, and one connection name turns all off.
func setupNames(f management.Setup) (supplied, left []string) {
	set := map[string]site.Setting{}
	for _, v := range f.Variables {
		set[v.Name] = site.Setting{}
	}
	if f.Preset == management.Laravel {
		for _, name := range laravelDefaults {
			if _, own := set[name]; own {
				left = append(left, name)
			} else if name != "APP_KEY" || f.Key.Mode == "generate" {
				supplied = append(supplied, name)
			}
		}
	}
	if f.Database {
		if names := f.Spec().ConnectionNames(set); names != nil {
			supplied = append(supplied, names...)
		} else {
			left = append(left, f.Spec().ConnectionNames(nil)...)
		}
	}
	return
}

// setupSettings returns the variables still to save. Whatever the site has
// already stays, so a second key can never replace the first.
func setupSettings(f management.Setup, saved map[string]site.Setting) map[string]site.Setting {
	batch := map[string]site.Setting{}
	add := func(name string, v site.Setting) {
		if _, exists := saved[name]; exists {
			return
		}
		if _, exists := batch[name]; !exists {
			batch[name] = v
		}
	}
	for _, v := range f.Variables {
		add(v.Name, site.Setting{Value: v.Value, Secret: v.Secret, Visible: !v.Secret})
	}
	if f.Preset == management.Laravel {
		key := f.Key.Value
		if f.Key.Mode == "generate" {
			raw := make([]byte, 32)
			rand.Read(raw)
			key = "base64:" + base64.StdEncoding.EncodeToString(raw)
			clear(raw)
		}
		add("APP_KEY", site.Setting{Value: key, Secret: true})
		add("APP_ENV", site.Setting{Value: "production", Visible: true})
		address := "https://" + f.Domain
		if f.Access == "private" {
			address = site.PreviewURL(f.Domain)
		}
		add(site.AddressVariable, site.Setting{Value: address, Visible: true})
		add("LOG_CHANNEL", site.Setting{Value: "stderr", Visible: true})
		add("VIEW_COMPILED_PATH", site.Setting{Value: "/tmp/views", Visible: true})
	}
	return batch
}

func setupStages(f management.Setup) (stages []string) {
	for _, v := range []struct {
		name string
		want bool
	}{
		{"register", true}, {"repository", true}, {"database", f.Database},
		{"variables", f.Preset == management.Laravel || len(f.Variables) > 0}, {"check", true}, {"migrate", f.Migrate},
		{"online", true}, {"workers", f.Workers > 0 || f.Scheduler}, {"schedule", f.Daily != ""},
	} {
		if v.want {
			stages = append(stages, v.name)
		}
	}
	return
}

// databaseName derives a readable name from an address.
func databaseName(domain string) string {
	label, _, _ := strings.Cut(domain, ".")
	name := strings.ReplaceAll(label, "-", "_")
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "app_" + name
	}
	return name[:min(len(name), 31)]
}

func reservedName(name string) error {
	_, err := site.DatabaseChoice{Name: name}.Complete()
	return err
}

// freeDatabaseName is for a database that nobody named. If another site or
// somebody else has the name, it takes the next one: store, then store_2.
func (m SiteManager) freeDatabaseName(ctx context.Context, db *inventory.Store, domain string) (string, error) {
	base := databaseName(domain)
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 || errors.Is(reservedName(base), site.ErrNameReserved) {
			end := "_" + strconv.Itoa(max(i, 2))
			name = base[:min(len(base), 31-len(end))] + end
		}
		c, err := site.DatabaseChoice{Name: name}.Complete()
		if err != nil {
			return "", err
		}
		if err = db.NamesFree(c); err == nil {
			err = m.tools.postgres().Free(ctx, c)
		}
		if !errors.Is(err, site.ErrNameTaken) {
			return name, err
		}
	}
	return "", site.ErrNameTaken
}

func setupMode(domain string) string {
	if strings.HasSuffix(domain, ".test") || site.PreviewHost(domain) {
		return "local"
	}
	return "public"
}

func setupPlan(op string, f management.Setup, id string) management.DeploymentPlan {
	image, _ := site.ParseImage(f.Image)
	p := management.DeploymentPlan{Action: op, Environment: id, Domain: f.Domain, Type: f.Type, Health: f.Health,
		Repository: image.Repository, Release: f.Digest, Memory: f.Memory, Visibility: setupMode(f.Domain),
		Workers: f.Workers, Scheduler: f.Scheduler, Folder: f.Folder, Stages: setupStages(f)}
	if f.Database {
		p.Database = databaseName(f.Domain)
	}
	p.Supplied, p.LeftAlone = setupNames(f)
	return p
}

// planDatabaseName shows the name that the setup will use. A database server
// that does not answer is no reason to refuse the review.
func (m SiteManager) planDatabaseName(ctx context.Context, db *inventory.Store, p *management.DeploymentPlan) error {
	named, err := db.ChosenNames()
	if err != nil || !named || p.Database == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	name, err := m.freeDatabaseName(ctx, db, p.Domain)
	if name != "" {
		p.Database = name
		return nil
	}
	return err
}

// setupReview changes nothing. The digest covers every choice and the names,
// but no value: those stay bound to this session's draft and are then sealed.
func (m SiteManager) setupReview(ctx context.Context, db *inventory.Store, h inventory.Server, id string, in management.Selection) (p management.DeploymentPlan, b agent.Binding, err error) {
	f := in.Setup
	b = agent.Binding{Server: h.ID, Environment: id}
	if f == nil || id == "" || f.Environment != id {
		return p, b, agent.Refusal("invalid")
	}
	ready, err := db.SetupsReady()
	if err != nil {
		return p, b, err
	}
	if !ready {
		return p, b, agent.Refusal("setup_upgrade")
	}
	if b.Inventory, err = db.InventoryID(); err != nil {
		return p, b, err
	}
	taken, err := db.DomainTaken(ctx, f.Domain)
	if err != nil {
		return p, b, err
	}
	if taken {
		return p, b, agent.Refusal("domain_taken")
	}
	if registrationReady(db) != nil {
		return p, b, agent.Refusal("unavailable")
	}
	p = setupPlan("setup", *f, id)
	if err = m.planDatabaseName(ctx, db, &p); err != nil {
		return p, b, err
	}
	p.Plan = planHash("setup/v1", b, p, f.WithoutValues())
	return p, b, nil
}

// plannedSetup reads back what was approved, without any value.
func plannedSetup(c inventory.PlannedChange) (f management.Setup, err error) {
	err = json.Unmarshal([]byte(c.Options), &f)
	return
}

// adoptRelease makes the release that waits on the site the one its setup
// continues with. The operator prepared it because the first one was wrong.
func adoptRelease(c inventory.PlannedChange, f management.Setup, s site.Site) (inventory.PlannedChange, management.Setup, bool, error) {
	w := s.Candidate
	if !w.Open() || s.Revision > 0 || w.SameRelease(site.Candidate{Image: c.Image, Folder: *f.Folder}) {
		return c, f, false, nil
	}
	if w.Step != "ready" {
		return c, f, false, agent.Refusal("candidate_pending")
	}
	_, digest, _ := strings.Cut(w.Image, "@")
	f.Image, f.Digest, f.Folder = w.Image, digest, &w.Folder
	options, e := json.Marshal(f)
	if e != nil {
		return c, f, false, e
	}
	c.Image, c.Options, c.Stages = w.Image, string(options), slices.Clone(c.Stages)
	for i, v := range c.Stages {
		if v.Name == "check" || v.Name == "migrate" || v.Name == "online" {
			c.Stages[i].State = "planned"
		}
	}
	return c, f, true, nil
}

func stageOpen(c inventory.PlannedChange, name string) bool {
	return slices.ContainsFunc(c.Stages, func(v inventory.PlannedStage) bool { return v.Name == name && v.State != "done" })
}

// continueReview covers only the stages still to do. Values that were never
// saved are asked for again, exactly those.
func (m SiteManager) continueReview(ctx context.Context, db *inventory.Store, s site.Site, b agent.Binding, in management.Selection) (management.DeploymentPlan, error) {
	var p management.DeploymentPlan
	c, e := db.OpenChange(s.ID)
	if e != nil {
		return p, e
	}
	if c.ID == "" || c.Kind != "setup" {
		return p, agent.Refusal("stale_plan")
	}
	f, e := plannedSetup(c)
	if e != nil {
		return p, e
	}
	if s.Stopped {
		return p, agent.Refusal("site_stopped")
	}
	if registrationReady(db) != nil {
		return p, agent.Refusal("unavailable")
	}
	if s.Candidate.Open() && (s.Candidate.Step != "ready" || s.Revision > 0) {
		return p, agent.Refusal("candidate_pending")
	}
	if c, f, _, e = adoptRelease(c, f, s); e != nil {
		return p, e
	}
	p = setupPlan("setup-continue", f, s.ID)
	p.Revision, p.Config, p.Continuing, p.Stages = s.Revision, s.Config, true, nil
	for _, v := range c.Stages {
		if v.State != "done" {
			p.Stages = append(p.Stages, v.Name)
		}
	}
	if stageOpen(c, "variables") {
		saved, e := db.Settings(s, s.Config, nil)
		if e != nil {
			return p, e
		}
		for _, v := range f.Variables {
			if _, exists := saved[v.Name]; !exists {
				p.Missing = append(p.Missing, v.Name)
			}
		}
		_, exists := saved["APP_KEY"]
		p.MissingKey = !exists && f.Key != nil && f.Key.Mode == "existing"
	} else {
		p.Supplied, p.LeftAlone = nil, nil
	}
	if given := in.Setup; given != nil {
		names := []string{}
		for _, v := range given.Variables {
			names = append(names, v.Name)
		}
		if !slices.Equal(slices.Sorted(slices.Values(names)), slices.Sorted(slices.Values(p.Missing))) || (given.Key != nil) != p.MissingKey || p.MissingKey && given.Key.Mode != "existing" {
			return p, agent.Refusal("invalid")
		}
		p.Missing, p.MissingKey = nil, false
	}
	own := true
	if s.Database.ID == "" {
		if e = m.planDatabaseName(ctx, db, &p); e != nil {
			return p, e
		}
	} else {
		p.Database = s.Database.Name
		if own, e = db.SetupDatabase(s); e != nil {
			return p, e
		}
		if !own && s.Database.State != "complete" {
			return p, agent.Refusal("database_incomplete")
		}
	}
	if stageOpen(c, "migrate") {
		if e = migrationTarget(db, s, true); e != nil {
			return p, e
		}
		tried, e := db.Migrations(s.ID)
		if e != nil {
			return p, e
		}
		// An empty database of this setup has nothing to lose. Any other one
		// needs the password and a new backup.
		p.Migrate = len(tried) > 0 || !own
		if !p.Migrate && s.Database.State == "complete" {
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			empty, e := m.tools.postgres().Empty(probe, s.Database)
			p.Migrate = e != nil || !empty
		}
	}
	b.Action = ""
	p.Plan = planHash("setup-continue/v1", b, p, c, s.Repository, s.Active, s.Candidate, s.Database)
	return p, nil
}

// sameKinds takes the values that were asked for again. Whether one is secret
// was decided in the form and does not change with the answer.
func sameKinds(given, form []management.SetupVariable) []management.SetupVariable {
	given = slices.Clone(given)
	for i := range given {
		given[i].Secret = !slices.ContainsFunc(form, func(v management.SetupVariable) bool { return v.Name == given[i].Name && !v.Secret })
	}
	return given
}

// setupRun is one request working through the stages of one setup.
type setupRun struct {
	m      SiteManager
	db     *inventory.Store
	server string
	form   management.Setup
	image  string
	// The operator gave the password for a database that may hold data.
	approved bool
	request  string
}

func (m SiteManager) setupRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	guard := ctx.Value(captureKey{}).(*captureOwner).guard
	h, err := db.Server()
	if err != nil {
		return interrupted
	}
	id := ""
	if r.Operation == "setup" {
		f := *r.Selection.Setup
		id = f.Environment
		image, _ := site.ParseImage(f.Image)
		options, e := json.Marshal(f.WithoutValues())
		if e != nil {
			return agent.Result{State: agent.Failed, Info: "unavailable"}
		}
		c := inventory.PlannedChange{SiteID: id, Kind: "setup", Image: image.Repository + "@" + f.Digest, Options: string(options), Digest: r.PlanDigest}
		for _, name := range setupStages(f) {
			c.Stages = append(c.Stages, inventory.PlannedStage{Name: name})
		}
		if err = db.RegisterSetup(h.ID, f.Spec(), c); err != nil {
			if errors.Is(err, site.ErrConflict) {
				return agent.Result{State: agent.Failed, Info: "domain_taken"}
			}
			// A commit can fail after it was made. Believe only the record.
			if found, e := db.RequestChange(r.ID); e != nil {
				return interrupted
			} else if found.ID == "" {
				return agent.Result{State: agent.Failed, Info: "unavailable"}
			}
		}
	} else {
		s, e := db.Site(r.Domain)
		if e != nil {
			return interrupted
		}
		c, e := db.OpenChange(s.ID)
		if e != nil {
			return interrupted
		}
		f, e := plannedSetup(c)
		if e != nil {
			return interrupted
		}
		next, _, replaced, e := adoptRelease(c, f, s)
		if e == nil && replaced {
			e = db.ReplaceImage(next)
		}
		if e == nil {
			e = db.ResumeChange(c.ID)
		}
		if e != nil {
			return agent.Result{State: agent.Failed, Info: "stale_plan"}
		}
		id = s.ID
	}
	run := setupRun{m: m, db: db, server: h.ID, request: r.ID, approved: r.Selection.Migrate}
	var before site.Site
	for first := true; ; first = false {
		c, e := db.RequestChange(r.ID)
		if e != nil || c.ID == "" {
			return interrupted
		}
		stage := c.Next()
		if stage == "" {
			return agent.Result{State: agent.Success, Info: "complete"}
		}
		if run.form, e = plannedSetup(c); e != nil {
			return interrupted
		}
		run.image = c.Image
		if given := r.Selection.Setup; given != nil {
			run.form.Variables = sameKinds(given.Variables, run.form.Variables)
			if given.Key != nil {
				run.form.Key = given.Key
			}
		}
		if first {
			before, e = db.Site(r.Domain)
		} else if e = guard.takeTurn(ctx, m.host.data); e == nil {
			// Another change may have used the gap between two stages.
			var now site.Site
			if now, e = db.Site(r.Domain); e == nil && !now.Equal(before) {
				e = agent.Refusal("stale_plan")
			}
		}
		if e == nil && before.ID != id {
			return interrupted
		}
		if guard.writer == nil || db.AdvanceStage(c.ID, stage, "started") != nil {
			return interrupted
		}
		if e == nil && first && before.Revision == 0 && before.Candidate.Open() {
			// Its variables or database may be older. The check starts it anew.
			if e = m.discard(ctx, r.Domain, before.Candidate.ID); e == nil {
				before, e = db.Site(r.Domain)
			}
		}
		if e == nil && first && run.approved {
			// Tables exist, whoever made them. The password never comes alone.
			_, e = m.trackRequest(r.ID, "manual", r.Domain, func() (Receipt, error) { return m.backup(ctx, r.Domain, agent.Version, "", "") })
			if e != nil && !storageError(e) {
				e = errors.Join(agent.Refusal("backup_failed"), e)
			}
			if guard.writer == nil {
				return interrupted
			}
		}
		if e == nil {
			e = run.stage(ctx, stage, c.ID, before)
		}
		if e != nil {
			return run.stopped(c.ID, stage, before, e)
		}
		if stage != "variables" || stageOpenIn(db, r.ID, stage) {
			if db.AdvanceStage(c.ID, stage, "done") != nil {
				return interrupted
			}
		}
		if before, e = db.Site(r.Domain); e != nil {
			return interrupted
		}
	}
}

func stageOpenIn(db *inventory.Store, request, stage string) bool {
	c, e := db.RequestChange(request)
	return e != nil || stageOpen(c, stage)
}

// stopped leaves the site as the last finished stage left it. A checked
// release is dropped, so that variables can be corrected before continuing.
func (x setupRun) stopped(change, stage string, before site.Site, cause error) agent.Result {
	s, e := x.db.Site(before.Domain)
	if e != nil {
		return interrupted
	}
	ctx := context.WithValue(context.Background(), writerKey{}, queuedWriter{x.db, inventory.Server{ID: x.server}})
	if s.Candidate.Open() && s.Candidate.Step == "ready" && s.Revision == 0 {
		e = x.m.discard(ctx, s.Domain, s.Candidate.ID)
	}
	if e != nil || requireSettled(x.db) != nil {
		e = x.m.repairSite(x.db, inventory.Server{ID: x.server}, s.ID)
	}
	if x.db.AdvanceStage(change, stage, "failed") != nil || e != nil || requireSettled(x.db) != nil {
		return interrupted
	}
	if errors.Is(cause, errYield) {
		return agent.Result{State: agent.Cancelled, Info: "stopped for a rollback of this site"}
	}
	return agent.Result{State: agent.Failed, Info: stageCode(stage, cause)}
}

// stageCode never repeats what an image, a registry or a service said.
func stageCode(stage string, err error) string {
	var code agent.Refusal
	var bridge *engine.BridgeCapacityError
	switch {
	case errors.As(err, &code):
		return string(code)
	case errors.Is(err, engine.ErrImagePull):
		return "image_pull_failed"
	case errors.Is(err, engine.ErrNoPostgres):
		return "pdo_pgsql_missing"
	case errors.Is(err, engine.ErrPHPVersion):
		return "php_unsupported"
	case errors.As(err, &bridge), errors.Is(err, engine.ErrBridgePool), errors.Is(err, engine.ErrNoAddress), errors.Is(err, engine.ErrOvercommit), errors.Is(err, engine.ErrInsufficientMemory):
		return "capacity"
	case storageError(err):
		return "storage"
	}
	switch stage {
	case "database":
		return "database_incomplete"
	case "check":
		return "start_failed"
	case "migrate":
		return "migration_failed"
	case "online":
		return "switch_failed"
	case "workers":
		return "start_failed"
	case "schedule":
		return "schedule_failed"
	}
	return "unavailable"
}

func (x setupRun) stage(ctx context.Context, name, change string, s site.Site) error {
	switch name {
	case "repository":
		repository, _, _ := strings.Cut(x.image, "@")
		if s.Repository != repository {
			if e := x.db.Authorize(s, repository); e != nil {
				return e
			}
		}
		if s.MemoryLimit() != x.form.Memory {
			return x.db.SetMemory(s, x.form.Memory)
		}
		return nil
	case "database":
		return x.database(ctx, s)
	case "variables":
		key, e := os.ReadFile(x.m.host.key())
		if e != nil {
			return e
		}
		defer clear(key)
		saved, e := x.db.Settings(s, s.Config, key)
		if e != nil {
			return e
		}
		batch := setupSettings(x.form, saved)
		if len(batch) == 0 {
			return nil
		}
		return x.db.SaveSetupVariables(s, key, batch, change)
	case "check":
		_, e := x.release(ctx, s)
		return e
	case "migrate":
		return x.migrate(ctx, s)
	case "online":
		c, e := x.release(ctx, s)
		if e != nil || s.Revision > 0 {
			return e
		}
		e = x.m.Activate(ctx, s.Domain, c.ID, setupMode(s.Domain), 0)
		if e == nil {
			return nil
		}
		// Cleanup after the switch can fail. Visitors already reach the site.
		if now, check := x.db.Site(s.Domain); check == nil && now.Revision == 1 && now.Active.ID == c.ID && requireSettled(x.db) == nil {
			return nil
		}
		return e
	case "workers":
		return x.workers(ctx, s)
	case "schedule":
		return x.schedule(s)
	}
	return errors.New("unknown setup stage")
}

func (x setupRun) database(ctx context.Context, s site.Site) error {
	if s.Database.State == "complete" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	named, e := x.db.ChosenNames()
	if e != nil {
		return e
	}
	d := s.Database
	if d.ID == "" {
		name := databaseName(s.Domain)
		if named {
			if name, e = x.m.freeDatabaseName(ctx, x.db, s.Domain); e != nil {
				return e
			}
		}
		if d, e = x.m.reserve(x.db, s, site.DatabaseChoice{Name: name}); e != nil {
			return e
		}
	}
	_, e = x.m.provision(ctx, x.db, s, d)
	return e
}

// release returns the private release of this setup, started and checked. A
// site already online by another way keeps what the operator chose.
func (x setupRun) release(ctx context.Context, s site.Site) (site.Candidate, error) {
	if s.Revision > 0 {
		return s.Active, nil
	}
	image, _ := site.ParseImage(x.form.Image)
	return x.m.launchPrivate(ctx, x.db, s, site.Release{Image: x.image, Folder: *x.form.Folder, Label: image.Tag, Names: true}, 0, "")
}

func (x setupRun) migrate(ctx context.Context, s site.Site) error {
	c, e := x.release(ctx, s)
	if e != nil {
		return e
	}
	if !x.approved {
		own, e := x.db.SetupDatabase(s)
		if e != nil {
			return e
		}
		if !own {
			return agent.Refusal("stale_plan")
		}
		empty, e := x.m.tools.postgres().Empty(ctx, s.Database)
		if e != nil {
			return errors.Join(agent.Refusal("unavailable"), e)
		}
		if !empty {
			return agent.Refusal("database_not_empty")
		}
	}
	return x.m.migrateLaravel(ctx, x.db, s, c, "setup-"+x.request, x.approved)
}

func (x setupRun) workers(ctx context.Context, s site.Site) error {
	running, e := x.db.Processes(s)
	if e != nil {
		return e
	}
	var wanted []site.Process
	if x.form.Workers > 0 {
		wanted = append(wanted, site.Process{Role: "worker", Group: "default", Replicas: x.form.Workers, Args: management.ResolveDefinition("worker", "laravel-queue-v1", "default", "")})
	}
	if x.form.Scheduler {
		wanted = append(wanted, site.Process{Role: "scheduler", Args: management.ResolveDefinition("scheduler", "laravel-scheduler-v1", "", "")})
	}
	for _, p := range wanted {
		p.Enabled, p.GraceSeconds = true, 30
		// What was saved before an interruption, or by hand, is only started.
		if i := slices.IndexFunc(running, func(v site.Process) bool { return v.Role == p.Role && v.Group == p.Group && v.Enabled }); i >= 0 {
			p.Args, p.GraceSeconds, p.Replicas = running[i].Args, running[i].GraceSeconds, running[i].Replicas
		} else if code := x.m.definition(ctx, s, s.Active, p.Args); code != "" {
			return agent.Refusal(code)
		}
		if e = x.m.SetProcess(ctx, s.Domain, p); e != nil {
			if code := processCode(e); code == "drain_pending" || code == "start_failed" {
				return errors.Join(agent.Refusal(code), e)
			}
			return e
		}
	}
	return nil
}

// definition checks the running container of one release for a command.
func (m SiteManager) definition(ctx context.Context, s site.Site, c site.Candidate, args []string) string {
	d, e := m.connect()
	if e != nil {
		return "unavailable"
	}
	defer d.Close()
	check, ok := d.(interface {
		CheckDefinition(context.Context, site.Site, []string) string
	})
	if !ok {
		return "image_unverified"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.Active, s.Candidate = c, c
	return check.CheckDefinition(ctx, s, args)
}

func (x setupRun) schedule(s site.Site) error {
	t := x.m.tools.scheduler()
	if e := x.m.checkTimerReservation(s.ID); e != nil {
		return e
	}
	disk, e := timerTarget{x.server, s.ID, s.ID, t.dir}.disk()
	if e != nil {
		return e
	}
	if disk.timer && (disk.Daily != x.form.Daily || disk.Offsite) {
		// The operator already chose another schedule for this site.
		return nil
	}
	return t.install(s.ID, x.server, s.ID, x.form.Daily)
}

// resumeStageCommand settles the migration of a killed agent. One that is
// still running stays open and needs a review.
func (m SiteManager) resumeStageCommand(db *inventory.Store, domain string) {
	p, e := db.PendingCommand()
	if e != nil || p.ID == "" || p.Domain != domain {
		return
	}
	s, e := db.Site(domain)
	if e != nil || p.ID == s.Active.ID || p.ID == s.Candidate.ID {
		return
	}
	d, e := m.connect()
	if e != nil {
		return
	}
	defer d.Close()
	s.Candidate = site.Candidate{ID: p.ID}
	_ = resumeCommand(db, d, s, p)
}

// passedBefore reports that a request got beyond a stage which another
// release repeated later. Its own result says how far it came.
func passedBefore(stage, code string) bool {
	switch code {
	case "switch_failed":
		return stage == "check" || stage == "migrate"
	case "migration_failed", "migration_target", "database_not_empty":
		return stage == "check"
	}
	return false
}

// ManagementSetup reads the stages one request saw. Form is the sealed form
// of a setup that has not registered its site yet.
func (m SiteManager) ManagementSetup(ctx context.Context, request, id string, form *management.Setup, state, code string) (stages []management.Stage, next string, err error) {
	var c inventory.PlannedChange
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		c, e = db.SetupChange(id, request)
		return e
	})
	if err != nil {
		return nil, "", err
	}
	ended := state != "queued" && state != "waiting" && state != "running" && state != "background"
	if c.ID == "" {
		if form != nil && !ended {
			for _, name := range setupStages(*form) {
				stages = append(stages, management.Stage{ID: name, State: "pending"})
			}
		}
		return stages, "", nil
	}
	if ended && !slices.ContainsFunc(c.Stages, func(v inventory.PlannedStage) bool { return v.Order >= 0 }) {
		// This request was refused before it took over any stage.
		if c.Open {
			next = "continue"
		}
		return nil, next, nil
	}
	stopped, later := false, false
	for _, v := range c.Stages {
		later = later || v.Order > 0
		out := management.Stage{ID: v.Name}
		switch {
		case !stopped && (v.State == "done" && v.Order <= 0 || v.Order > 0 && passedBefore(v.Name, code)):
			out.State = "done"
		case !ended && v.Order == 0 && v.State == "started":
			out.State = "running"
		case !ended:
			out.State = "pending"
		case stopped:
			out.State = "skipped"
		case state == agent.Failed || state == agent.Cancelled:
			out.State, out.Code, stopped = "failed", code, true
		default:
			out.State, stopped = "unknown", true
		}
		stages = append(stages, out)
	}
	if ended && stopped && c.Open && !later {
		next = "continue"
	}
	return stages, next, nil
}
