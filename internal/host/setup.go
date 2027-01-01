// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/firewall"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/messages"
	"github.com/keelstead/keelstead/internal/sftp"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sitefiles"
	"github.com/keelstead/keelstead/internal/sshkeys"
	"github.com/keelstead/keelstead/internal/tree"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// siteTools are the parts of the server a setup changes beside Docker and
// Caddy. The zero value is the real server.
type siteTools struct {
	database databaseServer
	timers   func() scheduler
	points   func(ctx context.Context, name string) (string, error)
	// lookup asks DNS, and cloudflare answers in place of Cloudflare.
	lookup     func(ctx context.Context, name string) ([]netip.Addr, error)
	cloudflare http.RoundTripper
	// upstream asks the service of a proxy, and reaches says what this server
	// uses itself. clock replaces the time of its changes.
	upstream site.Prober
	reaches  ownPorts
	clock    func() time.Time
	ssh      func() sshkeys.Service
	firewall func() firewall.Service
	address  func() string
	// additions replaces phpAddition in a test.
	additions func(site.Site, site.Candidate) (site.Addition, error)
	// github answers in place of GitHub, and archives in place of the helper that
	// reads them. Only tests set them, so nothing else can change an address.
	github http.RoundTripper
	// wordpress answers in place of wordpress.org.
	wordpress http.RoundTripper
	// program reads WP-CLI.
	program  func() ([]byte, error)
	archives func(context.Context) (io.ReadWriteCloser, error)
	// files works in place of the helper for the files of a site.
	files func(...sitefiles.Place) (*sitefiles.Session, error)
	// sftp works in place of the second SSH service.
	sftp sftp.Service
	// images are the PHP images of this release, and the others those of their
	// type. Only tests set them.
	images       func() []engine.OwnImage
	nodeImages   func() []engine.OwnImage
	pythonImages func() []engine.OwnImage
	goImages     func() []engine.OwnImage
	packages     packageTools
	// messages are the addresses of the email services and Slack. Only tests set it.
	messages *messages.Sender
	// agent answers in place of the running one. Only tests set it.
	agent func(agent.Message) (agent.Reply, error)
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
		if use, e := m.ImageCredential(ctx, image); e == nil && use.ID != "" {
			out.Credential = &use
		}
		if out.ImageDescription, err = describeImage(ctx, d, out); err != nil {
			return management.ImageLookup{}, err
		}
		return out, nil
	case errors.Is(err, engine.ErrCredential):
		err = agent.Refusal("credential_refused")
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
	if f.WordPress != nil {
		supplied = append(supplied, wordpress.KeyVariable, site.AddressVariable)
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
		if names := f.ConnectionNames(set); names != nil {
			supplied = append(supplied, names...)
		} else {
			left = append(left, f.ConnectionNames(nil)...)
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
		add(v.Name, site.Setting{Value: v.Value, Secret: v.Secret, Visible: !v.Secret, Link: v.Link})
	}
	if f.WordPress != nil {
		add(wordpress.KeyVariable, site.Setting{Value: newWordPressKey(), Secret: true})
		add(site.AddressVariable, site.Setting{Value: setupAddress(f), Visible: true})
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
		add(site.AddressVariable, site.Setting{Value: setupAddress(f), Visible: true})
		add("LOG_CHANNEL", site.Setting{Value: "stderr", Visible: true})
		views := "/tmp/views"
		if slices.ContainsFunc(f.Writable, func(w management.WritableFolder) bool { return w.Path == "bootstrap/cache" }) {
			views = site.ProjectFolder + "/bootstrap/cache/views"
		}
		add("VIEW_COMPILED_PATH", site.Setting{Value: views, Visible: true})
	}
	return batch
}

func setupStages(f management.Setup) (stages []string) {
	for _, v := range []struct {
		name string
		want bool
	}{
		{"register", true}, {"repository", f.Type != "static" && f.Type != "proxy"}, {"database", f.Database},
		{"variables", f.Preset == management.Laravel || f.WordPress != nil || len(f.Variables) > 0}, {"wordpress", f.WordPress != nil}, {"check", true}, {"migrate", f.Migrate || f.Commands != nil && !f.Commands.Empty()},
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
func (m SiteManager) freeDatabaseName(ctx context.Context, db *inventory.Store, domain, engine string) (string, error) {
	base := databaseName(domain)
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 || errors.Is(reservedName(base), site.ErrNameReserved) {
			end := "_" + strconv.Itoa(max(i, 2))
			name = base[:min(len(base), 31-len(end))] + end
		}
		c, err := site.DatabaseChoice{Name: name, Engine: engine}.Complete()
		if err != nil {
			return "", err
		}
		if err = db.NamesFree(c); err == nil {
			err = m.tools.on(c.Engine).Free(ctx, c)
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
		if p.Database = f.DatabaseName; p.Database == "" {
			p.Database = databaseName(f.Domain)
		}
	}
	p.Supplied, p.LeftAlone = setupNames(f)
	return p
}

// planDatabaseName shows the name that the setup will use. A database server
// that does not answer is no reason to refuse the review.
func (m SiteManager) planDatabaseName(ctx context.Context, db *inventory.Store, f management.Setup, p *management.DeploymentPlan) error {
	if p.Database == "" {
		return nil
	}
	named, err := db.ChosenNames()
	if err != nil {
		return err
	}
	if !named {
		if f.DatabaseName != "" || f.DatabaseEngine == site.MySQL {
			return agent.Refusal("database_upgrade")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if f.DatabaseName != "" {
		return m.chosenDatabase(ctx, db, f.NewDatabase())
	}
	name, err := m.freeDatabaseName(ctx, db, p.Domain, f.DatabaseEngine)
	if errors.Is(err, errEngineMissing) {
		return err
	}
	if name != "" {
		p.Database = name
		return nil
	}
	return err
}

// chosenDatabase says about a name in the form what the database page says
// about it there.
func (m SiteManager) chosenDatabase(ctx context.Context, db *inventory.Store, c site.DatabaseChoice) error {
	c, err := c.Complete()
	if err == nil {
		err = db.NamesFree(c)
	}
	if err == nil {
		err = m.tools.on(c.Engine).Free(ctx, c)
	}
	if err == nil {
		return nil
	}
	err = nameRefusal(err)
	var code agent.Refusal
	if site.RefusedField(err) == "" || !errors.As(err, &code) {
		return err
	}
	return site.InField(site.FieldDatabaseName, code)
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
	// Before it, a database of this site would have other names than promised.
	if err = db.KnowsType(f.Type, f.Prepared != ""); err != nil {
		return p, b, folderRefusal(err)
	}
	if f.SiteWordPress().Mode != "" {
		if err = appsReady(db); err != nil {
			return p, b, err
		}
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
	form, files := plannedForm{Setup: *f}, newFiles{}
	var public publicFiles
	if f.Type == "static" {
		if public, _, err = m.checkedPublic(db, *f); err != nil {
			return p, b, err
		}
		form = form.publish(public)
	} else if f.Prepared != "" {
		if files, _, err = m.checkedFiles(db, *f); err != nil {
			return p, b, err
		}
		form = form.use(files)
		if err = form.takes(f.Variables); err != nil {
			return p, b, err
		}
	}
	p = setupPlan("setup", form.Setup, id)
	if f.Type == "static" {
		m.reviewPublic(site.Site{Spec: f.Spec()}, public, &p)
	} else if f.Prepared != "" {
		if err = m.reviewFiles(site.Site{}, form.names(p), files, &p); err != nil {
			return p, b, err
		}
		p.TargetCode = m.codeOf(form.candidate(files.image.Image))
	} else if f.Type == "docker" {
		if form, err = form.ownImage(); err != nil {
			return p, b, err
		}
		reviewImage(site.Site{}, form.candidate(""), form.Writable, &p)
	}
	if f.Type == "proxy" {
		return p, b, m.reviewForward(ctx, db, site.Site{Spec: f.Spec(), ID: id, EnvironmentName: "production"}, form, &p, in.ReviewedPlan, func(p management.DeploymentPlan) string {
			return planHash("setup/v1", b, p, f.WithoutValues())
		})
	}
	if f.Commands != nil {
		if ready, err = db.CommandsReady(); err != nil {
			return p, b, err
		}
		if !ready {
			return p, b, needs32(db)
		}
		list, err := f.Commands.List()
		if err != nil {
			return p, b, agent.Refusal("invalid")
		}
		// The password for this review approves them.
		listCommands(&p, inventory.SavedCommands{Number: 1, Approved: true}, list, nil)
	}
	if err = m.planDatabaseName(ctx, db, *f, &p); err != nil {
		return p, b, err
	}
	p.Plan = planHash("setup/v1", b, p, f.WithoutValues())
	return p, b, nil
}

// plannedSetup reads back what was approved, without any value.
func plannedSetup(c inventory.PlannedChange) (f plannedForm, err error) {
	err = json.Unmarshal([]byte(c.Options), &f)
	return
}

// adoptRelease makes the release that waits on the site the one its setup
// continues with. The operator prepared it because the first one was wrong.
func adoptRelease(c inventory.PlannedChange, f plannedForm, s site.Site) (inventory.PlannedChange, plannedForm, bool, error) {
	w := s.Candidate
	if !w.Open() || s.Revision > 0 || w.SameRelease(f.candidate(c.Image)) {
		return c, f, false, nil
	}
	if w.Step != "ready" || s.Direct() {
		// Nothing keeps the sent files of a waiting static version.
		return c, f, false, agent.Refusal("candidate_pending")
	}
	_, digest, _ := strings.Cut(w.Image, "@")
	f.Image, f.Digest, f.Folder = w.Image, digest, &w.Folder
	f.Prepared, f.Writable, f.Tree, f.Start = "", nil, nil, ""
	if w.HasContents() {
		folders, e := w.WritableFolders()
		if e != nil {
			return c, f, false, e
		}
		files := w.Tree.Choice()
		f.Writable, f.Tree = management.FolderRows(folders), &files
		f.Start = files.StartLine()
	}
	next, e := replan(c, f, w.Image)
	return next, f, e == nil, e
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
	// Settings can have corrected them since the form, and so can this request.
	if in.Setup != nil && in.Setup.Serving() != (site.Serving{}) {
		if s.Type == "static" {
			return p, agent.Refusal("invalid")
		}
		if s.Revision > 0 {
			return p, agent.Refusal("stale_plan")
		}
		if e = checkServingChoice(db, s, in.Setup.Serving()); e != nil {
			return p, e
		}
		s.Port, s.Health = cmp.Or(in.Setup.Port, s.Port), cmp.Or(in.Setup.Health, s.Health)
	}
	f.Port, f.Health = s.Port, s.Health
	if registrationReady(db) != nil {
		return p, agent.Refusal("unavailable")
	}
	if s.Candidate.Open() && (s.Candidate.Step != "ready" || s.Revision > 0) {
		return p, agent.Refusal("candidate_pending")
	}
	if c, f, _, e = adoptRelease(c, f, s); e != nil {
		return p, e
	}
	if in.Setup != nil && in.Setup.Prepared == "" && (in.Setup.Writable != nil || in.Setup.Start != "") && s.Type != "docker" {
		return p, agent.Refusal("invalid") // The files of other types come with them.
	}
	var files newFiles
	var public publicFiles
	if s.Type == "static" && in.Setup != nil && in.Setup.Prepared != "" {
		if c, f, public, e = m.otherPublic(ctx, db, s, c, f, in.Setup); e != nil {
			return p, e
		}
	} else if in.Setup != nil && in.Setup.Prepared != "" {
		if c, f, files, e = m.otherFiles(ctx, db, s, c, f, in.Setup); e != nil {
			return p, e
		}
	} else if s.Type == "docker" {
		if c, f, _, e = m.otherImage(db, s, c, f, in.Setup); e != nil {
			return p, e
		}
	} else if f.Tree != nil {
		if _, e = tree.Read(m.host.treeRoot(), f.Tree.Files); e != nil {
			return p, errors.Join(agent.Refusal("prepared_changed"), e)
		}
		if c, f, files.nextSettings, _, e = m.savedAgain(db, s, c, f); e != nil {
			return p, e
		}
	}
	p = setupPlan("setup-continue", f.Setup, s.ID)
	p.TargetCode = m.codeOf(f.candidate(c.Image))
	p.Revision, p.Config, p.Continuing, p.Stages = s.Revision, s.Config, true, nil
	p.Next = &management.Serving{Port: s.Port, Health: s.Health}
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
			// A link holds no value, so there is nothing to enter again.
			if _, exists := saved[v.Name]; !exists && v.Link == "" {
				p.Missing = append(p.Missing, v.Name)
			}
		}
		_, exists := saved["APP_KEY"]
		p.MissingKey = !exists && f.Key != nil && f.Key.Mode == "existing"
	} else {
		p.Supplied, p.LeftAlone = nil, nil
	}
	p.MissingAdmin = f.WordPress != nil && stageOpen(c, "wordpress")
	if public.prepared.ID != "" {
		m.reviewPublic(s, public, &p)
	} else if f.Static != nil {
		p.Static = staticAnswers(s, f.candidate(""))
	} else if files.prepared.ID != "" {
		names, e := givenNames(db, s)
		if e == nil {
			e = m.reviewFiles(s, append(f.names(p), names...), files, &p)
		}
		if e != nil {
			return p, e
		}
	} else if s.Type == "docker" {
		if s.Revision == 0 {
			reviewImage(s, f.candidate(c.Image), f.Writable, &p)
		}
	} else if f.Tree != nil && s.Revision == 0 {
		if e = files.review(&p); e != nil {
			return p, e
		}
	}
	if given := in.Setup; given != nil {
		names := []string{}
		if e = f.takes(given.Variables); e != nil {
			return p, e
		}
		for _, v := range given.Variables {
			names = append(names, v.Name)
		}
		if !slices.Equal(slices.Sorted(slices.Values(names)), slices.Sorted(slices.Values(p.Missing))) || (given.Key != nil) != p.MissingKey || p.MissingKey && given.Key.Mode != "existing" ||
			(given.WordPress != nil) != p.MissingAdmin {
			return p, agent.Refusal("invalid")
		}
		p.Missing, p.MissingKey, p.MissingAdmin = nil, false, false
	}
	own := true
	if s.Database.ID == "" {
		if e = m.planDatabaseName(ctx, db, f.Setup, &p); e != nil {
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
	set, e := db.Commands(s.ID)
	if e != nil {
		return p, e
	}
	migration := set.Number == 0
	if stageOpen(c, "migrate") && set.Number > 0 {
		list, e := set.List()
		if e != nil {
			return p, e
		}
		if listCommands(&p, set, list, nil) && !set.Approved {
			return p, errUnapproved
		}
		if migration = migrates(p); migration {
			if p.RetryMigration, e = db.MigrationDoubt(s.ID); e != nil {
				return p, e
			}
		}
	}
	if stageOpen(c, "migrate") && migration {
		if e = migrationTarget(db, s, true); e != nil {
			return p, e
		}
		tried, e := db.Migrations(s.ID)
		if e != nil {
			return p, e
		}
		// An empty database of this setup has nothing to lose. Any other one
		// needs the password and a new backup.
		p.Migrate = len(tried) > 0 || !own || p.RetryMigration
		if !p.Migrate && s.Database.State == "complete" {
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			empty, e := m.tools.on(s.Database.Engine).Empty(probe, s.Database)
			p.Migrate = e != nil || !empty
		}
		p.NoUndo = p.Migrate && s.Database.MySQL()
	}
	b.Action = ""
	if s.Type == "proxy" {
		return p, m.reviewForward(ctx, db, s, f, &p, in.ReviewedPlan, func(p management.DeploymentPlan) string {
			return planHash("setup-continue/v1", b, p, c, s.Candidate)
		})
	}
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
	form   plannedForm
	image  string
	// The operator gave the password for a database that may hold data.
	approved bool
	request  string
}

func (m SiteManager) setupRequest(ctx context.Context, db *inventory.Store, r agent.Request, approved site.Origin) agent.Result {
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
		form := plannedForm{Setup: f.WithoutValues()}
		form.Commands = nil // They are saved as the first set of the site.
		c := inventory.PlannedChange{SiteID: id, Commands: f.Commands, Kind: "setup", Image: image.Repository + "@" + f.Digest, Digest: r.PlanDigest, WordPress: f.SiteWordPress()}
		if f.Type == "static" {
			public, from, e := m.checkedPublic(db, f)
			if e == nil {
				e = m.verifiedTree(ctx, public.prepared.Files)
			}
			if e != nil {
				return deploymentRefusal(e)
			}
			form = form.publish(public)
			c.Image, c.Source, c.Access = "", from, public.prepared.Access
		} else if f.Type == "proxy" {
			form.Origin, c.Image = &approved, ""
		} else if f.Prepared != "" {
			// The plan is the reviewed one, so these are the files it showed. From
			// this record on, the site names them itself.
			files, from, e := m.checkedFiles(db, f)
			if e == nil {
				e = files.verified(ctx, m)
			}
			if e != nil {
				return deploymentRefusal(e)
			}
			form = form.use(files)
			c.Image, c.Source, c.Access, c.Folders = files.image.Image, from, files.prepared.Access, siteFolders(files.Folders)
			c.Files, c.Groups = true, files.groups
		} else if f.Type == "docker" {
			own, e := form.ownImage()
			if e != nil {
				return deploymentRefusal(e)
			}
			form, c.Folders = own, siteFolders(own.Writable)
		}
		options, e := json.Marshal(form)
		if e != nil {
			return agent.Result{State: agent.Failed, Info: "unavailable"}
		}
		c.Options = string(options)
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
		next, form, replaced, e := adoptRelease(c, f, s)
		if e == nil && s.Type == "proxy" {
			form.Origin, replaced = &approved, true
			next, e = replan(next, form, "")
		}
		if given := r.Selection.Setup; e == nil && given != nil && given.Prepared != "" && s.Type == "static" {
			var files publicFiles
			if next, _, files, e = m.otherPublic(ctx, db, s, next, form, given); e == nil {
				e = m.verifiedTree(ctx, files.prepared.Files)
			}
			replaced = true
		} else if e == nil && given != nil && given.Prepared != "" {
			var files newFiles
			if next, _, files, e = m.otherFiles(ctx, db, s, next, form, given); e == nil {
				e = files.verified(ctx, m)
			}
			replaced = true
		} else if e == nil {
			changed := false
			if s.Type == "docker" {
				next, _, changed, e = m.otherImage(db, s, next, form, given)
			} else {
				next, _, _, changed, e = m.savedAgain(db, s, next, form)
			}
			replaced = replaced || changed
		}
		if e == nil && replaced {
			e = db.ReplaceImage(next)
		}
		if given := r.Selection.Setup; e == nil && given != nil && given.Serving() != (site.Serving{}) {
			e = db.MoveFirst(s, given.Serving())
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
			links := slices.DeleteFunc(slices.Clone(run.form.Variables), func(v management.SetupVariable) bool { return v.Link == "" })
			run.form.Variables = append(sameKinds(given.Variables, run.form.Variables), links...)
			if given.Key != nil {
				run.form.Key = given.Key
			}
			if given.WordPress != nil && run.form.WordPress != nil {
				w := *run.form.WordPress
				w.Password = given.WordPress.Password
				run.form.WordPress = &w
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
			_, e = m.trackRequest(r.ID, "manual", r.Domain, func() (Receipt, error) {
				return m.backup(ctx, r.Domain, agent.Version, "", "")
			})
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
		if guard.writer == nil {
			return interrupted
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
	case pullRefusal(err) != "":
		return pullRefusal(err)
	case errors.Is(err, engine.ErrImagePull):
		return "image_pull_failed"
	case errors.Is(err, engine.ErrNoPostgres):
		return "pdo_pgsql_missing"
	case errors.Is(err, engine.ErrNoMySQL):
		return "mysql_driver_missing"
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
	case "wordpress":
		return "wordpress_install_failed"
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
		batch := setupSettings(x.form.Setup, saved)
		if len(batch) == 0 {
			return nil
		}
		return x.db.SaveSetupVariables(s, key, batch, change)
	case "wordpress":
		return x.wordpress(ctx, s)
	case "check":
		c, e := x.release(ctx, s)
		if e == nil && s.Type == "proxy" && s.Revision == 0 {
			s.Candidate = c
			e = folderRefusal(x.db.Follow(s, x.form.Follow))
		}
		return e
	case "migrate":
		return x.migrate(ctx, s)
	case "online":
		c, e := x.release(ctx, s)
		if e != nil || s.Revision > 0 {
			return e
		}
		// Started anew after its commands had finished. They do not run again.
		if _, e = x.db.KeepVersion(s, c); e != nil {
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
		c := x.form.NewDatabase()
		if c.Engine == site.MySQL {
			if e = x.driver(ctx, s); e != nil {
				return e
			}
		}
		switch {
		case c.Name == "" && !named:
			c.Name = databaseName(s.Domain)
		case c.Name == "":
			if c.Name, e = x.m.freeDatabaseName(ctx, x.db, s.Domain, c.Engine); e != nil {
				return e
			}
		case named:
			if e = x.m.chosenDatabase(ctx, x.db, c); e != nil {
				return e
			}
		}
		if d, e = x.m.reserve(x.db, s, c); e != nil {
			return nameRefusal(e)
		}
	}
	_, e = x.m.provision(ctx, x.db, s, d)
	return e
}

// driver looks for pdo_mysql in the image before there is any database. Only a
// clear yes counts. Every other type brings its client with the project.
func (x setupRun) driver(ctx context.Context, s site.Site) error {
	if s.Type != "php" {
		return nil
	}
	token := uuid.NewString()
	sum := sha256.Sum256([]byte(token))
	out := reply{want: hex.EncodeToString(sum[:])}
	code, e := x.m.runLocked(ctx, x.db, s, RunOptions{probe: true, Image: x.image,
		Args: []string{"php", "-r", `echo PHP_EOL, extension_loaded("pdo_mysql") ? hash("sha256", $argv[1]) : "", PHP_EOL;`, "--", token}}, &out)
	if e == nil && (code != 0 || !out.found) {
		e = engine.ErrNoMySQL
	}
	return e
}

// release returns the private release of this setup, started and checked. A
// site already online by another way keeps what the operator chose.
func (x setupRun) release(ctx context.Context, s site.Site) (site.Candidate, error) {
	if s.Revision > 0 {
		return s.Active, nil
	}
	if s.Type == "static" {
		out, err := x.m.PrepareRelease(ctx, s.Domain, x.form.planned().release(0))
		return out.Candidate, err
	}
	if s.Type == "proxy" {
		return x.forward(ctx, s)
	}
	image, _ := site.ParseImage(x.form.Image)
	next := x.form.candidate(x.image)
	return x.m.launchPrivate(ctx, x.db, s, site.Release{Image: x.image, Folder: next.Folder, Label: image.Tag, Names: true, Tree: next.Tree, Saved: x.form.Tree != nil}, 0, "")
}

func (x setupRun) migrate(ctx context.Context, s site.Site) error {
	c, e := x.release(ctx, s)
	if e != nil {
		return e
	}
	set, e := x.db.Commands(s.ID)
	if e != nil || set.Number > 0 && (set.Empty() || s.Revision > 0) {
		return e
	}
	if !x.approved && (set.Number == 0 || set.Migration != nil) {
		own, e := x.db.SetupDatabase(s)
		if e != nil {
			return e
		}
		if !own {
			return agent.Refusal("stale_plan")
		}
		empty, e := x.m.tools.on(s.Database.Engine).Empty(ctx, s.Database)
		if e != nil {
			return errors.Join(agent.Refusal("unavailable"), e)
		}
		if !empty {
			return agent.Refusal("database_not_empty")
		}
	}
	if set.Number > 0 {
		if s, e = x.db.Site(s.Domain); e != nil {
			return e
		}
		return x.m.deployCommands(ctx, x.db, s, set, nil, x.m.turn(ctx, x.db, s))
	}
	if e = x.m.migrateLaravel(ctx, x.db, s, c, "setup-"+x.request, x.approved); e != nil || s.Revision > 0 {
		return e
	}
	if s, e = x.db.Site(s.Domain); e != nil {
		return e
	}
	d, e := x.m.connect()
	if e != nil {
		return e
	}
	defer d.Close()
	if e = checkReady(context.WithoutCancel(ctx), d, s); e != nil {
		return notReady(x.db, s, e)
	}
	return nil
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
	if e = t.install(s.ID, x.server, s.ID, x.form.Daily); e != nil {
		return e
	}
	if row, e := x.db.BackupSchedule(s.ID); e != nil || row.ID != "" {
		return e
	}
	return saveScheduleRow(x.db, s.ID, x.form.Daily, management.ScheduleSettings{Frequency: management.Daily}, "")
}

// resumeStageCommand settles the command of a killed agent. One that is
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
	if p.Deploy {
		_ = m.settleStep(context.Background(), db, s, p.ID, false)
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
	case "migration_failed", "migration_target", "database_not_empty", "command_failed", "command_timeout", "command_unknown", "program_missing":
		return stage == "check"
	}
	return false
}

// ManagementSetup reads the stages one request saw. Form is the sealed form
// of a setup that has not registered its site yet. Files says where the files
// of the version to continue with come from, if it is not a finished image.
func (m SiteManager) ManagementSetup(ctx context.Context, request, id string, form *management.Setup, state, code string) (stages []management.Stage, next string, files string, err error) {
	var c inventory.PlannedChange
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		c, e = db.SetupChange(id, request)
		return e
	})
	if err != nil {
		return nil, "", "", err
	}
	ended := state != "queued" && state != "waiting" && state != "running" && state != "background"
	if c.ID == "" {
		if form != nil && !ended {
			for _, name := range setupStages(*form) {
				stages = append(stages, management.Stage{ID: name, State: "pending"})
			}
		}
		return stages, "", "", nil
	}
	if f, e := plannedSetup(c); e == nil && f.Tree != nil {
		files = f.Tree.Origin
	}
	if ended && !slices.ContainsFunc(c.Stages, func(v inventory.PlannedStage) bool { return v.Order >= 0 }) {
		// This request was refused before it took over any stage.
		if c.Open {
			next = "continue"
		}
		return nil, next, files, nil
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
	return stages, next, files, nil
}
