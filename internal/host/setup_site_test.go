// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

const setupPassword = "mail-<value>-private"

type setupDocker struct {
	*replicaDocker
	pull, migrated, process func() error
	starting                func() error
	env                     site.Environment
	command                 site.Environment
	args                    []string
	mounts                  []string // Folders that some container has.
	migrations              int
	status                  int // Of the next one, after it ran.
	// What the image check answers, and whether migrations miss our database.
	definition string
	elsewhere  bool
	runtime    string
	// How often the image was asked for its database, and with what.
	asked   int
	target  []string
	say     func(token string) (string, int)
	pg      *setupPostgres
	lock    sync.Mutex
	running map[string][]string
	crash   func()
	deploy  commandLab
	wp      fakeWordPress
}

func (d *setupDocker) Runtime(_ context.Context, s site.Site) (string, error) {
	if s.Type == "node" {
		return cmp.Or(d.runtime, node26), nil
	}
	return cmp.Or(d.runtime, frankenRuntime), nil
}
func (d *setupDocker) Pull(ctx context.Context, image string) (string, error) {
	if d.pull != nil {
		if err := d.pull(); err != nil {
			return "", err
		}
	}
	return d.replicaDocker.Pull(ctx, image)
}
func (d *setupDocker) Create(ctx context.Context, s site.Site, env site.Environment) (string, error) {
	d.env = env
	d.hit()
	d.runs("web "+s.Candidate.ID, env.Values)
	_, e := d.replicaDocker.Create(ctx, s, env)
	return "container-" + s.Candidate.ID, e
}
func (d *setupDocker) Remove(ctx context.Context, s site.Site) error {
	if id := s.Candidate.ContainerID; id != "" && id != "container-"+s.Candidate.ID {
		return errors.New("wrong cleanup target")
	}
	d.hit()
	d.runs("web "+s.Candidate.ID, nil)
	s.Candidate.ContainerID = ""
	return d.replicaDocker.Remove(ctx, s)
}

// runs keeps the values of every copy of the site that is running.
func (d *setupDocker) runs(name string, values []string) {
	d.lock.Lock()
	defer d.lock.Unlock()
	if d.running == nil {
		d.running = map[string][]string{}
	}
	delete(d.running, name)
	if values != nil {
		d.running[name] = values
	}
}

func (d *setupDocker) hit() {
	if d.crash != nil {
		d.crash()
	}
}

func processName(p site.Process) string { return p.Role + " " + p.Group + " " + strconv.Itoa(p.Slot) }

func (d *setupDocker) DrainProcess(ctx context.Context, s site.Site, p site.Process) error {
	e := d.replicaDocker.DrainProcess(ctx, s, p)
	if e == nil {
		d.runs(processName(p), nil)
	}
	return e
}
func (d *setupDocker) Command(_ context.Context, s site.Site, env site.Environment, args []string, out io.Writer) (int, error) {
	if len(args) > 3 && args[3] == "keelstead-wordpress" {
		return d.wp.run(args, env, out)
	}
	if len(args) > 2 && args[1] == "-r" {
		d.asked++
		d.target = args[4:]
		text, code := "", 4
		if !d.elsewhere {
			text, code = answer(args[4]), 0
		}
		if d.say != nil {
			text, code = d.say(args[4])
		}
		// The engine hides every line that holds a secret value.
		for _, secret := range env.Mask {
			if strings.Contains(text, secret) {
				text = "[redacted]"
			}
		}
		d.command = env
		_, err := io.WriteString(out, "a notice\n"+text+"\n")
		return code, err
	}
	d.migrations++
	d.command, d.args = env, args
	if d.migrated != nil {
		if err := d.migrated(); errors.Is(err, engine.ErrCommandLimit) {
			return 143, err
		} else if err != nil {
			return 1, nil
		}
	}
	d.pg.tables = d.pg.tables || !d.elsewhere
	return d.status, nil
}
func (d *setupDocker) Start(ctx context.Context, s site.Site) error {
	if d.starting != nil {
		return d.starting()
	}
	return d.replicaDocker.Start(ctx, s)
}
func answer(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func (d *setupDocker) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	if d.process != nil {
		if err := d.process(); err != nil {
			return err
		}
	}
	d.hit()
	d.runs(processName(p), env.Values)
	return d.replicaDocker.StartProcess(ctx, s, p, env)
}
func (d *setupDocker) CheckDefinition(context.Context, site.Site, []string) string {
	return d.definition
}

type setupPostgres struct {
	managedPostgres
	provisions int
	removed    []string
	fail, dump func() error
	tables     bool
	// Names of databases that somebody else made on this server.
	taken []string
	down  error
	// Added users, and what each login's password is now.
	users  map[string]site.DatabaseUser
	logins map[string]string
	// Called after a login changed.
	did func()
	// Databases that let nobody in, and what is in each of them.
	closed  map[string]bool
	content map[string]string
	// Called right before every connection of a login ends.
	ends func(login string)
	// facts answers what the tables of a WordPress say.
	facts   func(prefix, administrator string, network bool) (wordpress.Facts, error)
	wpLogin wordpress.Login
}

// SaveLogin keeps the last one.
func (p *setupPostgres) SaveLogin(_ context.Context, d site.Database, password, prefix string, l wordpress.Login, _ time.Time) error {
	if p.down != nil || password == "" || prefix == "" || d.ID == "" {
		return errors.New("the database is down")
	}
	p.wpLogin = l
	return nil
}

func (p *setupPostgres) WordPress(_ context.Context, _ site.Database, password, prefix, administrator string, network bool) (wordpress.Facts, error) {
	if p.facts == nil || password == "" {
		return wordpress.Facts{}, errors.New("the database is down")
	}
	return p.facts(prefix, administrator, network)
}

func (p *setupPostgres) login(name, secret string) {
	if p.logins == nil {
		p.users, p.logins = map[string]site.DatabaseUser{}, map[string]string{}
	}
	p.logins[name] = secret
}

func (p *setupPostgres) FreeUser(_ context.Context, _ site.Database, u site.DatabaseUser) error {
	if p.down != nil {
		return p.down
	}
	if known, ok := p.users[u.Name]; ok && known != u || slices.Contains(p.taken, u.Name) {
		return site.ErrNameTaken
	}
	return nil
}

func (p *setupPostgres) work() error {
	if p.fail != nil {
		return p.fail()
	}
	return p.down
}

func (p *setupPostgres) AddUser(ctx context.Context, d site.Database, u site.DatabaseUser, verifier string) error {
	if e := errors.Join(p.work(), p.FreeUser(ctx, d, u)); e != nil {
		return e
	}
	p.login(u.Name, verifier)
	p.users[u.Name] = u
	p.done()
	return nil
}

func (p *setupPostgres) SetUserPassword(_ context.Context, _ site.Database, u site.DatabaseUser, verifier string) error {
	if e := p.work(); e != nil {
		return e
	}
	p.login(u.Name, verifier)
	return nil
}

func (p *setupPostgres) RemoveUser(_ context.Context, d site.Database, u site.DatabaseUser, owner string) error {
	if e := p.work(); e != nil {
		return e
	}
	if p.ends != nil {
		p.ends(u.Name)
	}
	delete(p.users, u.Name)
	delete(p.logins, u.Name)
	if u.Role == site.UserMigration {
		p.login(d.Role(true), owner)
	}
	p.done()
	return nil
}

func (p *setupPostgres) done() {
	if p.did != nil {
		p.did()
	}
}

func (p *setupPostgres) SetApplicationPassword(_ context.Context, d site.Database, password string) error {
	if e := p.work(); e != nil {
		return e
	}
	if p.ends != nil {
		p.ends(d.Role(false))
	}
	p.login(d.Role(false), password)
	p.done()
	return nil
}

func (p *setupPostgres) SetOwnerPassword(_ context.Context, d site.Database, password string) error {
	if e := p.work(); e != nil {
		return e
	}
	p.login(d.Role(true), password)
	return nil
}

func (p *setupPostgres) Free(_ context.Context, c site.DatabaseChoice) error {
	if p.down != nil {
		return p.down
	}
	c, e := c.Complete()
	if e == nil {
		e = c.Taken(slices.Contains(p.taken, c.Name), false, false)
	}
	return e
}

func (p *setupPostgres) Check(context.Context, site.Database, string, string) error { return nil }

func (p *setupPostgres) Close(_ context.Context, d site.Database) (database.Access, error) {
	if p.down != nil {
		return database.Access{}, p.down
	}
	if slices.Contains(p.removed, d.Physical()) {
		return database.Access{}, nil
	}
	a := database.Access{Exists: true, Open: !p.closed[d.Physical()], Limit: -1}
	if p.closed == nil {
		p.closed = map[string]bool{}
	}
	p.closed[d.Physical()] = true
	return a, nil
}

func (p *setupPostgres) Reopen(_ context.Context, d site.Database, _ database.Access) error {
	delete(p.closed, d.Physical())
	return p.down
}

// write is what an application does. It reports whether it was let in.
func (p *setupPostgres) write(d site.Database, row string) bool {
	if p.closed[d.Physical()] || slices.Contains(p.removed, d.Physical()) {
		return false
	}
	if p.content == nil {
		p.content = map[string]string{}
	}
	p.content[d.Physical()] += row + ";"
	return true
}

func (p *setupPostgres) Remove(_ context.Context, d site.Database) error {
	if e := p.work(); e != nil {
		return e
	}
	delete(p.closed, d.Physical())
	p.removed = append(p.removed, d.Physical())
	return nil
}

func (p *setupPostgres) Version(context.Context) (string, error) { return "16.10", nil }

func (p *setupPostgres) Logins(context.Context, site.Database) (map[string]string, error) {
	return maps.Clone(p.logins), p.down
}
func (p *setupPostgres) Dump(_ context.Context, d site.Database, f *os.File, at *time.Time, out io.Writer) error {
	if p.dump != nil {
		if e := p.dump(); e != nil {
			return e
		}
	}
	*at = time.Now().UTC()
	_, e := io.WriteString(out, "PGDMP lab "+p.content[d.Physical()])
	if e == nil {
		_, e = f.Seek(0, io.SeekStart)
	}
	return e
}

func (p *setupPostgres) Provision(_ context.Context, d site.Database, app, ddl string) error {
	p.provisions++
	if p.fail != nil {
		return p.fail()
	}
	p.login(d.Role(false), app)
	p.login(d.Role(true), ddl)
	return nil
}
func (p *setupPostgres) Empty(context.Context, site.Database) (bool, error) { return !p.tables, nil }

type setupHost struct {
	SiteManager
	docker *setupDocker
	pg     *setupPostgres
	units  string
	key    age.Identity
	ctl    func() error
}

func setupHostLab(t *testing.T, schema int) *setupHost {
	t.Helper()
	m, base, key := deploymentLabKey(t, schema)
	h := &setupHost{SiteManager: m, key: key, docker: &setupDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: base}, owners: map[string]string{}},
		live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}}, pg: &setupPostgres{}, units: t.TempDir()}
	h.docker.pg = h.pg
	var e error
	h.units, e = filepath.EvalSymlinks(h.units)
	must(t, e)
	h.connect = func() (candidateEngine, error) { return h.docker, nil }
	h.tools = siteTools{database: h.pg, timers: func() scheduler {
		return scheduler{dir: h.units, ctl: func(...string) error {
			if h.ctl != nil {
				return h.ctl()
			}
			return nil
		}}
	}}
	return h
}

func laravelForm() *management.Setup {
	folder := "public"
	return &management.Setup{Type: "php", Preset: management.Laravel, Access: "public", Domain: "store.test",
		Image: stageRepo + ":1.0", Digest: updateDigest, Port: 8080, Health: "/", Folder: &folder, Memory: 512,
		Database: true, Migrate: true, Key: &management.SetupKey{Mode: "generate"},
		Variables: []management.SetupVariable{{Name: "MAIL_PASSWORD", Value: setupPassword, Secret: true}, {Name: "APP_ENV", Value: "staging"}},
		Workers:   2, Scheduler: true, Daily: "02:00"}
}

func (h *setupHost) review(t *testing.T, id, op string, form *management.Setup) (management.DeploymentPlan, agent.Job, agent.Request) {
	t.Helper()
	in := management.Selection{Draft: uuid.NewString(), Setup: form}
	if op == "setup" {
		form.Environment = id
	}
	p, b, e := h.ManagementDeployment(t.Context(), id, op, in)
	must(t, e)
	r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: p.Domain, Binding: b, Operation: op, ExpectedRevision: p.Revision}
	j.Action = "signed"
	return p, j, r
}

func (h *setupHost) run(t *testing.T, id, op string, form *management.Setup) (agent.Job, agent.Result) {
	t.Helper()
	_, j, r := h.review(t, id, op, form)
	return j, h.Execute(t.Context(), j, r, func() bool { return true })
}

func (h *setupHost) stages(t *testing.T, j agent.Job, out agent.Result) (string, string) {
	t.Helper()
	list, next, _, e := h.ManagementSetup(t.Context(), j.ID, j.Environment, nil, out.State, out.Info)
	must(t, e)
	var text []string
	for _, v := range list {
		word := v.ID + "=" + v.State
		if v.Code != "" {
			word += ":" + v.Code
		}
		text = append(text, word)
	}
	return strings.Join(text, " "), next
}

func envValue(t *testing.T, env site.Environment, name string) string {
	t.Helper()
	found, value := 0, ""
	for _, v := range env.Values {
		if k, got, _ := strings.Cut(v, "="); k == name {
			found, value = found+1, got
		}
	}
	if found > 1 {
		t.Fatal(name, "set twice")
	}
	return value
}

func (h *setupHost) online(t *testing.T, id string) site.Site {
	t.Helper()
	s, e := h.recorded("store.test")
	must(t, e)
	if s.ID != id || s.Revision != 1 || s.Stopped || s.Candidate.Open() || s.Mode != "local" || s.Active.Image != stageRepo+"@"+updateDigest || s.Active.Folder != "public" || s.Active.Label != "1.0" {
		t.Fatalf("%+v", s)
	}
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if c, e := db.OpenChange(id); e != nil || c.ID != "" {
			t.Fatal("still open", c, e)
		}
		ps, e := db.Processes(s)
		workers, scheduler := 0, false
		for _, p := range ps {
			workers += map[bool]int{true: 1}[p.Enabled && p.Role == "worker"]
			scheduler = scheduler || p.Enabled && p.Role == "scheduler"
		}
		if workers != 2 || !scheduler {
			t.Fatal(ps)
		}
		return e
	}))
	if raw := string(read(t, filepath.Join(h.units, "keelstead-backup-"+id+".timer"))); !strings.Contains(raw, "02:00:00 UTC") {
		t.Fatal(raw)
	}
	return s
}

const allDone = "register=done repository=done database=done variables=done check=done migrate=done online=done workers=done schedule=done"

func TestDashboardSetup(t *testing.T) {
	h := setupHostLab(t, 29)
	id := uuid.NewString()
	p, j, r := h.review(t, id, "setup", laravelForm())
	if strings.Join(p.Stages, " ") != "register repository database variables check migrate online workers schedule" || p.Migrate || p.Environment != id || p.Visibility != "local" || p.Release != updateDigest || p.Database != "store" {
		t.Fatalf("%+v", p)
	}
	if strings.Join(p.Supplied, " ") != "APP_KEY APP_URL LOG_CHANNEL VIEW_COMPILED_PATH DATABASE_URL DB_URL DB_CONNECTION DB_HOST DB_PORT DB_DATABASE DB_USERNAME DB_PASSWORD" || !slices.Equal(p.LeftAlone, []string{"APP_ENV"}) {
		t.Fatal(p.Supplied, p.LeftAlone)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "private") {
		t.Fatal("review repeats a value")
	}
	out := h.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || h.Recover(j) != out {
		t.Fatal(out, h.Recover(j))
	}
	h.online(t, id)
	if got, next := h.stages(t, j, out); got != allDone || next != "" {
		t.Fatal(got, next)
	}
	web, migration := h.docker.env, h.docker.command
	key, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(envValue(t, web, "APP_KEY"), "base64:"))
	if e != nil || len(key) != 32 || !slices.Contains(web.Mask, envValue(t, web, "APP_KEY")) {
		t.Fatal("no usable key")
	}
	for name, want := range map[string]string{"APP_ENV": "staging", "APP_URL": "https://store.test:8443", "LOG_CHANNEL": "stderr", "VIEW_COMPILED_PATH": "/tmp/views", "MAIL_PASSWORD": setupPassword, "DB_CONNECTION": "pgsql"} {
		if got := envValue(t, web, name); got != want {
			t.Error(name, got)
		}
	}
	if web, ddl := envValue(t, web, "DB_USERNAME"), envValue(t, migration, "DB_USERNAME"); web == "" || ddl == "" || web == ddl {
		t.Fatal("migration user", web, ddl)
	}
	if !slices.Equal(h.docker.args, []string{"php", "artisan", "migrate", "--force"}) || h.docker.migrations != 1 {
		t.Fatal(h.docker.args)
	}
	// Values live only in the sealed settings, never in the plan.
	for _, path := range []string{h.host.database(), filepath.Join(h.host.data, "queue.db")} {
		data, e := os.ReadFile(path)
		if e == nil && strings.Contains(string(data), "-private") {
			t.Fatal("value in", path)
		}
	}
	ticketsAt(t, h.host.data, 0)
	// The same submission again is the same site.
	if again := h.Execute(t.Context(), j, r, func() bool { return true }); again.State != agent.Failed {
		t.Fatal(again)
	}
}

func TestSetupChoices(t *testing.T) {
	h := setupHostLab(t, 29)
	form := laravelForm()
	form.Preset, form.Key, form.Database, form.Migrate, form.Workers, form.Scheduler, form.Daily, form.Variables = management.GenericPHP, nil, false, false, 0, false, "", nil
	id := uuid.NewString()
	p, j, r := h.review(t, id, "setup", form)
	if strings.Join(p.Stages, " ") != "register repository check online" || len(p.Supplied)+len(p.LeftAlone) != 0 {
		t.Fatalf("%+v", p)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || h.pg.provisions != 0 || h.docker.migrations != 0 {
		t.Fatal(out)
	}
	if entries, _ := os.ReadDir(h.units); len(entries) != 0 {
		t.Fatal("unasked backup")
	}
	// A private site differs only in how it is reached.
	form = laravelForm()
	form.Access, form.Domain = "private", privateName
	id = uuid.NewString()
	p, j, r = h.review(t, id, "setup", form)
	if p.Visibility != "local" || p.Domain != privateName || p.Database != "site_3f9a1c20" {
		t.Fatalf("%+v", p)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	s, e := h.recorded(privateName)
	must(t, e)
	if s.ID != id || !s.Private || s.Mode != "local" || s.Revision != 1 || envValue(t, h.docker.env, "APP_URL") != "https://"+privateName+":9443" {
		t.Fatalf("%+v %s", s, envValue(t, h.docker.env, "APP_URL"))
	}
	// One connection name set by hand keeps every other one away.
	form = laravelForm()
	form.Domain, form.Migrate = "other.test", false
	form.Variables = []management.SetupVariable{{Name: "DB_HOST", Value: "db.internal"}}
	p, _, _ = h.review(t, uuid.NewString(), "setup", form)
	if strings.Join(p.Supplied, " ") != "APP_KEY APP_ENV APP_URL LOG_CHANNEL VIEW_COMPILED_PATH" || strings.Join(p.LeftAlone, " ") != "DATABASE_URL DB_URL DB_CONNECTION DB_HOST DB_PORT DB_DATABASE DB_USERNAME DB_PASSWORD" {
		t.Fatal(p.Supplied, p.LeftAlone)
	}
}

// Only a running private site has a preview to open.
func TestManagementPreview(t *testing.T) {
	h := setupHostLab(t, 29)
	refused := func(id string, want error) {
		t.Helper()
		if name, e := h.ManagementPreview(t.Context(), id); name != "" || !errors.Is(e, want) {
			t.Fatal(name, e)
		}
	}
	refused(uuid.NewString(), site.ErrMissing)
	public := uuid.NewString()
	if _, out := h.run(t, public, "setup", laravelForm()); out.State != agent.Success {
		t.Fatal(out)
	}
	refused(public, agent.Refusal("invalid"))
	form := laravelForm()
	form.Access, form.Domain, form.Variables, form.Workers, form.Scheduler = "private", privateName, nil, 0, false
	id := uuid.NewString()
	h.docker.pull = func() error { return errors.New("registry down") }
	if _, out := h.run(t, id, "setup", form); out.State == agent.Success {
		t.Fatal(out)
	}
	refused(id, agent.Refusal("deployment_required"))
	h.docker.pull = nil
	if _, out := h.run(t, id, "setup-continue", nil); out.State != agent.Success {
		t.Fatal(out)
	}
	name, e := h.ManagementPreview(t.Context(), id)
	if e != nil || name != privateName {
		t.Fatal(name, e)
	}
	for id, want := range map[string]bool{id: true, public: false} {
		got, e := h.ManagementEnvironment(t.Context(), id)
		if e != nil || got.Private != want {
			t.Fatal(got.Private, e)
		}
	}
	items, e := h.ManagementList(t.Context(), "", 10)
	must(t, e)
	for _, v := range items {
		if v.Private != (v.ID == id) {
			t.Fatal(v.Domain, v.Private)
		}
	}
	must(t, h.Lifecycle(t.Context(), privateName, "stop", 1))
	refused(id, agent.Refusal("site_stopped"))
}

func TestSetupReviewRefusals(t *testing.T) {
	refused := func(h *setupHost, form *management.Setup) string {
		t.Helper()
		form.Environment = uuid.NewString()
		_, _, e := h.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
		var code agent.Refusal
		if !errors.As(e, &code) {
			t.Fatal(e)
		}
		return string(code)
	}
	if got := refused(setupHostLab(t, 28), laravelForm()); got != "setup_upgrade" {
		t.Fatal(got)
	}
	h := setupHostLab(t, 29)
	_, j, r := h.review(t, uuid.NewString(), "setup", laravelForm())
	_, e := h.Create(site.Spec{Domain: "store.test", Type: "docker", Health: "/", Port: 8080})
	must(t, e)
	if got := refused(h, laravelForm()); got != "domain_taken" {
		t.Fatal(got)
	}
	// Taken between review and start.
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "domain_taken"}) {
		t.Fatal(out)
	}
	// Another name or choice is another plan. Another value is not.
	digest := func(change func(*management.Setup)) string {
		form := laravelForm()
		form.Domain = "new.test"
		change(form)
		p, _, _ := h.review(t, j.Environment, "setup", form)
		return p.Plan
	}
	base := digest(func(*management.Setup) {})
	if base != digest(func(f *management.Setup) { f.Variables[0].Value = "another" }) {
		t.Fatal("digest depends on a value")
	}
	for name, change := range map[string]func(*management.Setup){
		"name": func(f *management.Setup) { f.Variables[0].Name = "MAIL_KEY" }, "workers": func(f *management.Setup) { f.Workers = 1 },
		"key": func(f *management.Setup) { f.Key.Mode = "existing" }, "daily": func(f *management.Setup) { f.Daily = "03:00" },
		"memory": func(f *management.Setup) { f.Memory = 256 }, "migrate": func(f *management.Setup) { f.Migrate = false },
		"image": func(f *management.Setup) { f.Digest = "sha256:" + strings.Repeat("d", 64) },
	} {
		if digest(change) == base {
			t.Error("same digest for another", name)
		}
	}
}

type setupFailure struct {
	stage, code string
	arm, fix    func(*setupHost)
	password    bool
	missing     bool
	migrations  int
}

func setupFailures() []setupFailure {
	broken := func() error { return errors.New("refused by the lab") }
	return []setupFailure{
		{stage: "database", code: "database_incomplete", missing: true, migrations: 1,
			arm: func(h *setupHost) { h.pg.fail = broken }, fix: func(h *setupHost) { h.pg.fail = nil }},
		{stage: "check", code: "image_pull_failed", migrations: 1,
			arm: func(h *setupHost) {
				h.docker.pull = func() error { return errors.Join(engine.ErrImagePull, broken()) }
			}, fix: func(h *setupHost) { h.docker.pull = nil }},
		{stage: "migrate", code: "migration_failed", password: true, migrations: 2,
			arm: func(h *setupHost) { h.docker.migrated = func() error { h.pg.tables = true; return broken() } }, fix: func(h *setupHost) { h.docker.migrated = nil }},
		{stage: "online", code: "switch_failed", migrations: 1,
			arm: func(h *setupHost) { h.router = &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true} }, fix: func(h *setupHost) { h.router.(*brokenRoutes).broken = false }},
		{stage: "workers", code: "start_failed", migrations: 1,
			arm: func(h *setupHost) { h.docker.process = broken }, fix: func(h *setupHost) { h.docker.process = nil }},
		{stage: "schedule", code: "schedule_failed", migrations: 1,
			arm: func(h *setupHost) { h.ctl = broken }, fix: func(h *setupHost) { h.ctl = nil }},
	}
}

func stagesAfter(stage, code string) string {
	out, failed := []string{}, false
	for _, v := range strings.Fields(allDone) {
		name, _, _ := strings.Cut(v, "=")
		switch {
		case name == stage:
			failed = true
			out = append(out, name+"=failed:"+code)
		case failed:
			out = append(out, name+"=skipped")
		default:
			out = append(out, v)
		}
	}
	return strings.Join(out, " ")
}

// Whatever stops, earlier stages stay and Continue does only the rest.
func TestSetupContinue(t *testing.T) {
	for _, f := range setupFailures() {
		t.Run(f.stage, func(t *testing.T) {
			h := setupHostLab(t, 29)
			f.arm(h)
			id := uuid.NewString()
			j, out := h.run(t, id, "setup", laravelForm())
			if out != (agent.Result{State: agent.Failed, Info: f.code}) || h.Recover(j) != out {
				t.Fatal(out, h.Recover(j))
			}
			if _, _, files, err := h.ManagementSetup(t.Context(), j.ID, id, nil, out.State, out.Info); err != nil || files != "" {
				t.Fatal("a site from an image is said to have files", err)
			}
			if got, next := h.stages(t, j, out); got != stagesAfter(f.stage, f.code) || next != "continue" {
				t.Fatal(got, next)
			}
			h.docker.env = site.Environment{}
			settings := h.settings(t)
			f.fix(h)
			var form *management.Setup
			p, _, _ := h.review(t, id, "setup-continue", nil)
			if f.missing {
				if !slices.Equal(p.Missing, []string{"MAIL_PASSWORD", "APP_ENV"}) || p.MissingKey {
					t.Fatal(p.Missing, p.MissingKey)
				}
				_, stale := h.run(t, id, "setup-continue", nil)
				if stale.State != agent.Failed {
					t.Fatal("ran without its values", stale)
				}
				form = &management.Setup{Variables: laravelForm().Variables}
				p, _, _ = h.review(t, id, "setup-continue", form)
			}
			if len(p.Missing) != 0 || p.Migrate != f.password || p.Stages[0] != f.stage || p.Stages[len(p.Stages)-1] != "schedule" {
				t.Fatalf("%+v", p)
			}
			again, done := h.run(t, id, "setup-continue", form)
			if done.State != agent.Success || h.Recover(again) != done {
				t.Fatal(done)
			}
			// The password always comes with a new verified backup.
			if list := attemptsOf(t, h.SiteManager, again.ID); (len(list) == 1 && list[0].State == "complete") != f.password {
				t.Fatal("backups", list)
			}
			h.online(t, id)
			if got, next := h.stages(t, again, done); got != allDone || next != "" {
				t.Fatal(got, next)
			}
			// The first page keeps its own result and offers nothing more.
			if got, next := h.stages(t, j, out); got != stagesAfter(f.stage, f.code) || next != "" {
				t.Fatal(got, next)
			}
			if h.docker.migrations != f.migrations || h.pg.provisions > 2 {
				t.Fatal("repeated", h.docker.migrations, h.pg.provisions)
			}
			if after := h.settings(t); settings["APP_KEY"].Value != "" && after["APP_KEY"] != settings["APP_KEY"] || after["APP_KEY"].Value == "" {
				t.Fatal("another encryption key")
			}
			if _, _, e := h.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{}); e == nil {
				t.Fatal("continued a finished setup")
			}
		})
	}
}

func (h *setupHost) settings(t *testing.T) (all map[string]site.Setting) {
	t.Helper()
	key, e := os.ReadFile(h.host.key())
	must(t, e)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site("store.test")
		if e == nil {
			all, e = db.Settings(s, s.Config, key)
		}
		return e
	}))
	return
}

// Values that were never saved are asked for again, exactly those.
func TestSetupContinueValues(t *testing.T) {
	h := setupHostLab(t, 29)
	h.pg.fail = func() error { return errors.New("down") }
	key := "base64:" + base64.StdEncoding.EncodeToString(make([]byte, 32))
	form := laravelForm()
	form.Key = &management.SetupKey{Mode: "existing", Value: key}
	id := uuid.NewString()
	h.run(t, id, "setup", form)
	h.pg.fail = nil
	p, _, _ := h.review(t, id, "setup-continue", nil)
	if !p.MissingKey || len(p.Missing) != 2 {
		t.Fatalf("%+v", p)
	}
	again := &management.SetupKey{Mode: "existing", Value: key}
	for name, wrong := range map[string]*management.Setup{
		"no key":       {Variables: form.Variables},
		"another name": {Key: again, Variables: []management.SetupVariable{{Name: "OTHER"}, {Name: "APP_ENV"}}},
		"one short":    {Key: again, Variables: form.Variables[:1]},
		"another key":  {Key: &management.SetupKey{Mode: "generate"}, Variables: form.Variables},
	} {
		if _, _, e := h.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{Draft: uuid.NewString(), Setup: wrong}); !errors.Is(e, agent.Refusal("invalid")) {
			t.Error(name, e)
		}
	}
	// A variable stays what the form made it, whatever the browser says now.
	mixed := slices.Clone(form.Variables)
	for i := range mixed {
		mixed[i].Secret = !mixed[i].Secret
	}
	if _, out := h.run(t, id, "setup-continue", &management.Setup{Key: again, Variables: mixed}); out.State != agent.Success {
		t.Fatal(out)
	}
	got := h.settings(t)
	if got["APP_KEY"].Value != key || !got["APP_KEY"].Secret {
		t.Fatal("another key")
	}
	for _, v := range form.Variables {
		if got[v.Name].Value != v.Value || got[v.Name].Secret != v.Secret {
			t.Error("saved as another kind:", v.Name)
		}
	}
	// Whatever was saved in the meantime is the developer's.
	form.Domain = "store.test"
	batch := setupSettings(*form, map[string]site.Setting{"APP_KEY": {}, "LOG_CHANNEL": {}, "MAIL_PASSWORD": {}})
	if names := slices.Sorted(maps.Keys(batch)); !slices.Equal(names, []string{"APP_ENV", "APP_URL", "VIEW_COMPILED_PATH"}) {
		t.Fatal("replaces a value", names)
	}
}

// Tables from anywhere else need the password, even in a new setup.
func TestSetupNeverMigratesDataUnasked(t *testing.T) {
	h := setupHostLab(t, 29)
	h.pg.tables = true
	id := uuid.NewString()
	j, out := h.run(t, id, "setup", laravelForm())
	if out.Info != "database_not_empty" || h.docker.migrations != 0 {
		t.Fatal(out)
	}
	if _, next := h.stages(t, j, out); next != "continue" {
		t.Fatal(next)
	}
	if p, _, _ := h.review(t, id, "setup-continue", nil); !p.Migrate || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
}

// If the image was wrong, the operator prepares another one and continues.
// Only the setup may put it online, after its own migrations.
func TestSetupContinueWithAnotherImage(t *testing.T) {
	broken := func() error { return errors.New("refused by the lab") }
	for name, f := range map[string]struct {
		arm, fix   func(*setupHost)
		stages     string
		password   bool
		migrations int
	}{
		"before migrations": {
			arm: func(h *setupHost) {
				h.docker.pull = func() error { return errors.Join(engine.ErrImagePull, errors.New("gone")) }
			},
			fix: func(h *setupHost) { h.docker.pull = nil }, stages: "check migrate online workers schedule", migrations: 1},
		"failed migration": {
			arm:    func(h *setupHost) { h.docker.migrated = func() error { h.pg.tables = true; return broken() } },
			fix:    func(h *setupHost) { h.docker.migrated = nil },
			stages: "check migrate online workers schedule", password: true, migrations: 2},
		// The first image finished its migrations. The other one has its own.
		"after migrations": {
			arm:    func(h *setupHost) { h.router = &brokenRoutes{testRoutes: h.router.(*testRoutes), broken: true} },
			fix:    func(h *setupHost) { h.router.(*brokenRoutes).broken = false },
			stages: "check migrate online workers schedule", password: true, migrations: 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := setupHostLab(t, 29)
			f.arm(h)
			id := uuid.NewString()
			if _, out := h.run(t, id, "setup", laravelForm()); out.State != agent.Failed {
				t.Fatal(out)
			}
			f.fix(h)
			other := stageRepo + "@" + secondDigest
			c, e := h.LaunchFolder(t.Context(), "store.test", other, choose("web"), 0)
			must(t, e)
			if !c.Names || envValue(t, h.docker.env, "DB_CONNECTION") != "pgsql" {
				t.Fatal("the other image does not get the names the setup promised", c.Names)
			}
			if e = h.Activate(t.Context(), "store.test", c.ID, "local", 0); !errors.Is(e, site.ErrSetupOpen) {
				t.Fatal("online before its migrations", e)
			}
			if _, _, e = h.ManagementDeployment(t.Context(), id, "activate", management.Selection{Candidate: c.ID, Visibility: "local"}); !errors.Is(e, agent.Refusal("setup_pending")) {
				t.Fatal(e)
			}
			// A failure keeps the choice of the operator for the next try.
			h.docker.migrated = func() error { h.pg.tables = true; return broken() }
			before := h.docker.migrations
			for try := range 2 {
				p, j, r := h.review(t, id, "setup-continue", nil)
				// The second time its check is already done.
				stages := f.stages
				if try == 1 {
					stages = strings.TrimPrefix(stages, "check ")
				}
				if p.Release != secondDigest || strings.Join(p.Stages, " ") != stages || p.Folder == nil || *p.Folder != "web" {
					t.Fatalf("%+v", p)
				}
				if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "migration_failed" {
					t.Fatal(out)
				}
				if s, e := h.recorded("store.test"); e != nil || s.Revision != 0 || s.Candidate.Open() {
					t.Fatal(s, e)
				}
			}
			h.docker.migrated = nil
			p, j, r := h.review(t, id, "setup-continue", nil)
			if !p.Migrate {
				t.Fatal("no password")
			}
			if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
				t.Fatal(out)
			}
			s, e := h.recorded("store.test")
			must(t, e)
			if s.Revision != 1 || s.Active.Image != other || s.Active.Folder != "web" || s.Active.Label != "" || h.docker.migrations != before+3 {
				t.Fatal(s.Revision, s.Active, h.docker.migrations)
			}
			history, e := h.Migrations("store.test")
			must(t, e)
			if !strings.HasSuffix(history[0].Image, secondDigest) || history[0].Step != "exit-0" {
				t.Fatal(history[0])
			}
		})
	}
}

// A database that something else created may matter, even if it is empty.
func TestSetupDatabaseFromElsewhere(t *testing.T) {
	h := setupHostLab(t, 29)
	h.pg.fail = func() error { panic("killed") }
	id := uuid.NewString()
	form := laravelForm()
	_, j, r := h.review(t, id, "setup", form)
	func() {
		defer func() { recover() }()
		h.Execute(t.Context(), j, r, func() bool { return true })
	}()
	h.Recover(j)
	// This is the setup's own database, stopped halfway: no password.
	if p, _, _ := h.review(t, id, "setup-continue", nil); p.Migrate {
		t.Fatal("asked for the password of its own empty database")
	}
	labSQL(t, h.SiteManager, "UPDATE jobs SET request_id=NULL WHERE operation='database.create'")
	if _, _, e := h.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{}); !errors.Is(e, agent.Refusal("database_incomplete")) {
		t.Fatal("half a database from elsewhere", e)
	}
	h.pg.fail = nil
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(form.Domain)
		must(t, e)
		return setupRun{m: h.SiteManager, db: db, form: plannedForm{Setup: *form}}.database(t.Context(), s)
	}))
	p, j, r := h.review(t, id, "setup-continue", &management.Setup{Variables: form.Variables})
	if !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if list := attemptsOf(t, h.SiteManager, j.ID); len(list) != 1 || list[0].State != "complete" {
		t.Fatal("no verified backup", list)
	}
}

// Migrations only ever run against the database Keelstead created.
func TestMigrationsKeepTheirDatabase(t *testing.T) {
	own := map[string]site.Setting{"DB_CONNECTION": {Value: "sqlite"}}
	h := setupHostLab(t, 29)
	h.docker.pull = func() error { return errors.Join(engine.ErrImagePull, errors.New("gone")) }
	id := uuid.NewString()
	h.run(t, id, "setup", laravelForm())
	h.docker.pull = nil
	_, e := h.ChangeSettings("store.test", own)
	must(t, e)
	if _, _, e = h.ManagementDeployment(t.Context(), id, "setup-continue", management.Selection{}); !errors.Is(e, agent.Refusal("migration_target")) {
		t.Fatal(e)
	}

	h, s := migrationLab(t)
	_, e = h.ChangeSettings(s.Domain, own)
	must(t, e)
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "update", migrating()); !errors.Is(e, agent.Refusal("migration_target")) {
		t.Fatal(e)
	}
	// An older release never received the names, so its settings are unknown.
	h, s = migrationLab(t)
	labSQL(t, h.SiteManager, "DELETE FROM release_details")
	if _, _, e = h.ManagementDeployment(t.Context(), s.ID, "update", migrating()); !errors.Is(e, agent.Refusal("migration_target")) {
		t.Fatal(e)
	}
	if h.docker.migrations != 0 {
		t.Fatal("migrated")
	}

	// The image itself can name another database. It is asked first.
	h = setupHostLab(t, 29)
	h.docker.elsewhere = true
	j, out := h.run(t, uuid.NewString(), "setup", laravelForm())
	if out.Info != "migration_target" || h.Recover(j) != out || h.docker.migrations != 0 {
		t.Fatal(out, h.Recover(j), h.docker.migrations)
	}
	if s, e = h.recorded("store.test"); e != nil || s.Revision != 0 || s.Candidate.Open() {
		t.Fatal("online without its tables", s, e)
	}
}

// Tables from before prove nothing about where the next migration would go.
func TestMigrationsAskTheImage(t *testing.T) {
	for name, say := range map[string]func(string) (string, int){
		"another database": func(string) (string, int) { return "", 4 },
		"cached":           func(string) (string, int) { return "", 3 },
		"no answer":        func(string) (string, int) { return "", 0 },
		"echo":             func(token string) (string, int) { return token, 0 },
		"late failure":     func(token string) (string, int) { return answer(token), 1 },
	} {
		t.Run(name, func(t *testing.T) {
			h, s := migrationLab(t)
			h.docker.say = say
			j, out := h.update(t, s, migrating())
			if out.State != agent.Failed || out.Info != "migration_target" || h.docker.migrations != 0 {
				t.Fatal(out, h.docker.migrations)
			}
			if list := attemptsOf(t, h.SiteManager, j.ID); len(list) != 1 {
				t.Fatal(list)
			}
			if now := h.closed(t, 1); now.Active != s.Active {
				t.Fatal("the running release changed")
			}
			if history, e := h.Migrations(s.Domain); e != nil || len(history) != 1 {
				t.Fatal("recorded a migration that never ran", history, e)
			}
			// A corrected image migrates, and an update without migrations never asks.
			h.docker.say = nil
			if _, out = h.update(t, s, migrating()); out.State != agent.Success || h.docker.migrations != 1 {
				t.Fatal(out, h.docker.migrations)
			}
		})
	}

	h, s := migrationLab(t)
	h.docker.elsewhere, h.docker.asked = true, 0
	if _, out := h.update(t, s, management.Selection{Digest: secondDigest}); out.State != agent.Success || h.docker.asked != 0 {
		t.Fatal(out, h.docker.asked)
	}

	// Continue after a migration that stopped halfway.
	h = setupHostLab(t, 29)
	id := uuid.NewString()
	h.docker.migrated = func() error { h.pg.tables = true; return errors.New("stopped") }
	if _, out := h.run(t, id, "setup", laravelForm()); out.Info != "migration_failed" {
		t.Fatal(out)
	}
	h.docker.migrated, h.docker.elsewhere, h.docker.migrations = nil, true, 0
	_, j, r := h.review(t, id, "setup-continue", nil)
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.Info != "migration_target" || h.docker.migrations != 0 {
		t.Fatal(out, h.docker.migrations)
	}
	s, e := h.recorded("store.test")
	must(t, e)
	if s.Revision != 0 || s.Candidate.Open() {
		t.Fatal("went online", s.Revision)
	}
	// The question uses the database and user of the migration itself.
	h.docker.elsewhere = false
	_, j, r = h.review(t, id, "setup-continue", nil)
	if out := h.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if want := []string{s.Database.Physical(), s.Database.Role(true), "postgresql"}; !slices.Equal(h.docker.target[1:], want) || !slices.Contains(h.docker.command.Values, "DB_USERNAME="+want[1]) {
		t.Fatal(h.docker.target)
	}
}

// A secret as short as one digit occurs in almost every answer.
func TestMigrationsShortSecrets(t *testing.T) {
	h := setupHostLab(t, 29)
	form := laravelForm()
	for i := range 10 {
		form.Variables = append(form.Variables, management.SetupVariable{Name: "FLAG_" + strconv.Itoa(i), Value: strconv.Itoa(i), Secret: true})
	}
	id := uuid.NewString()
	if _, out := h.run(t, id, "setup", form); out.State != agent.Success || h.docker.asked != 1 || h.docker.migrations != 1 {
		t.Fatal(out, h.docker.asked, h.docker.migrations)
	}
	// Everything a person can read still hides them.
	if !slices.Contains(h.docker.command.Mask, "7") || !slices.Contains(h.docker.command.Mask, setupPassword) {
		t.Fatal("the migration's own output is not masked")
	}
	if _, e := h.Run(t.Context(), "store.test", RunOptions{Args: []string{"php", "-r", "echo 7;", "--", "7"}}, io.Discard); e != nil || !slices.Contains(h.docker.command.Mask, "7") {
		t.Fatal("a command's output is not masked", e)
	}
}

// Without artisan there is no migration to offer or to run.
func TestMigrationsNeedArtisan(t *testing.T) {
	h := setupHostLab(t, 29)
	h.docker.definition = "artisan_missing"
	j, out := h.run(t, uuid.NewString(), "setup", laravelForm())
	if out.Info != "artisan_missing" || h.Recover(j) != out || h.docker.migrations != 0 {
		t.Fatal(out, h.docker.migrations)
	}

	h, s := migrationLab(t)
	offered := func(want string) {
		t.Helper()
		list, e := h.ManagementDatabases(t.Context(), s.ID)
		must(t, e)
		if len(list) != 1 || list[0].Migrations != want {
			t.Fatalf("%q, want %q", list[0].Migrations, want)
		}
	}
	offered("ready")
	// The version online has artisan, the new one does not.
	h.docker.pull = func() error { h.docker.definition = "artisan_missing"; return nil }
	if _, out := h.update(t, s, migrating()); out.Info != "artisan_missing" || h.docker.migrations != 0 {
		t.Fatal(out)
	}
	h.closed(t, 1)
	offered("")
	if _, _, e := h.ManagementDeployment(t.Context(), s.ID, "update", migrating()); !errors.Is(e, agent.Refusal("artisan_missing")) {
		t.Fatal(e)
	}
	h.docker.definition = ""
	_, e := h.ChangeSettings(s.Domain, map[string]site.Setting{"DB_HOST": {Value: "elsewhere"}})
	must(t, e)
	offered("own_connection")
}

// The agent dies inside each stage. Nothing is repeated, nothing is lost
// and Continue finishes the site.
func TestSetupCrash(t *testing.T) {
	die := func() error { panic("killed") }
	for name, arm := range map[string]func(*setupHost){
		"database":         func(h *setupHost) { h.pg.fail = die },
		"check":            func(h *setupHost) { h.docker.pull = die },
		"migrate question": func(h *setupHost) { h.docker.say = func(string) (string, int) { panic("killed") } },
		"migrate":          func(h *setupHost) { h.docker.migrated = die },
		"workers":          func(h *setupHost) { h.docker.process = die },
		"schedule":         func(h *setupHost) { h.ctl = die },
	} {
		stage, _, _ := strings.Cut(name, " ")
		t.Run(name, func(t *testing.T) {
			h := setupHostLab(t, 29)
			arm(h)
			id := uuid.NewString()
			_, j, r := h.review(t, id, "setup", laravelForm())
			func() {
				defer func() {
					if recover() != "killed" {
						t.Fatal("not killed")
					}
				}()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			h.pg.fail, h.docker.pull, h.docker.say, h.docker.migrated, h.docker.process, h.ctl = nil, nil, nil, nil, nil, nil
			out := h.Recover(j)
			if out != (agent.Result{State: agent.Failed, Info: "setup_interrupted"}) || h.Recover(j) != out {
				t.Fatal(out)
			}
			if got, next := h.stages(t, j, out); got != stagesAfter(stage, "setup_interrupted") || next != "continue" {
				t.Fatal(got, next)
			}
			// Nothing may put a release online whose migration did not finish.
			if s, e := h.recorded("store.test"); e != nil || s.Revision == 0 && s.Candidate.Open() {
				t.Fatal("a private release still waits", s.Candidate, e)
			}
			var form *management.Setup
			if stage == "database" {
				form = &management.Setup{Variables: laravelForm().Variables}
			}
			if _, done := h.run(t, id, "setup-continue", form); done.State != agent.Success {
				t.Fatal(done)
			}
			h.online(t, id)
		})
	}
	// Never registered: nothing exists, so there is nothing to continue.
	h := setupHostLab(t, 29)
	_, j, r := h.review(t, uuid.NewString(), "setup", laravelForm())
	if out := h.Recover(j); out.State != agent.Failed || out.Info != "refused before changes" {
		t.Fatal(out)
	}
	must(t, h.withInventory(true, func(db *inventory.Store, s inventory.Server) error {
		return db.BeginRequest(r.ID, "setup", s.ID, [32]byte{})
	}))
	if out := h.Recover(j); out != (agent.Result{State: agent.Failed, Info: "unavailable"}) {
		t.Fatal(out)
	}
	if got, next := h.stages(t, j, agent.Result{State: agent.Failed, Info: "unavailable"}); got != "" || next != "" {
		t.Fatal(got, next)
	}
}

// Before it starts, the page shows what was approved.
func TestSetupStagesWaiting(t *testing.T) {
	h := setupHostLab(t, 29)
	_, j, r := h.review(t, uuid.NewString(), "setup", laravelForm())
	list, next, _, e := h.ManagementSetup(t.Context(), j.ID, j.Environment, r.Selection.Setup, "queued", "")
	must(t, e)
	if len(list) != 9 || next != "" || list[0] != (management.Stage{ID: "register", State: "pending"}) {
		t.Fatal(list, next)
	}
}

type lookupDocker struct {
	*testDocker
	err error
}

func (d *lookupDocker) Lookup(context.Context, string) (string, string, error) {
	return updateDigest, "linux/arm64", d.err
}

func TestManagementImage(t *testing.T) {
	m, base := deploymentLab(t)
	d := &lookupDocker{testDocker: base}
	m.connect = func() (candidateEngine, error) { return d, nil }
	got, e := m.ManagementImage(t.Context(), "nginx:alpine")
	if e != nil || got.Repository != "docker.io/library/nginx" || got.Digest != updateDigest || got.Platform != "linux/arm64" || got.CheckedAt == "" {
		t.Fatal(got, e)
	}
	for cause, code := range map[error]string{engine.ErrImageMissing: "image_not_found", engine.ErrImagePrivate: "image_private", engine.ErrImagePlatform: "wrong_platform", engine.ErrRegistry: "registry_unreachable", context.DeadlineExceeded: "registry_unreachable"} {
		d.err = cause
		if _, e = m.ManagementImage(t.Context(), "nginx:alpine"); !errors.Is(e, agent.Refusal(code)) {
			t.Error(code, e)
		}
	}
}

// Mounted answers from the folders that a test gives to some container.
func (d *setupDocker) Mounted(_ context.Context, folder string) (bool, error) {
	return slices.Contains(d.mounts, folder), nil
}
