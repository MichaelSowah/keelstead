// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

const (
	registryUser  = "deploy-robot"
	registryToken = "ghp_Zq7-very/private+token_0451"
)

// privateDocker runs containers as the other tests do. Images and logins go
// through the real client to a registry that knows one account.
type privateDocker struct {
	*setupDocker
	images *engine.Docker
	login  func()
}

func (d *privateDocker) Pull(ctx context.Context, image string) (string, error) {
	return d.images.Pull(ctx, image)
}
func (d *privateDocker) LocalImage(ctx context.Context, image, id string) error {
	return d.images.LocalImage(ctx, image, id)
}
func (d *privateDocker) Lookup(ctx context.Context, image string) (string, string, error) {
	return d.images.Lookup(ctx, image)
}
func (d *privateDocker) Login(ctx context.Context, l engine.Login) error {
	if d.login != nil {
		d.login()
	}
	return d.images.Login(ctx, l)
}

type privateLab struct {
	*setupHost
	registry *testutil.Registry
	daemon   *testutil.Docker
	images   *privateDocker
	// The image of the tests, in two versions.
	first, second string
}

func (x *privateLab) through(t *testing.T, m *SiteManager, containers *setupDocker) *privateDocker {
	t.Helper()
	d := &privateDocker{setupDocker: containers}
	m.connect = func() (candidateEngine, error) { return d, nil }
	client, err := engine.Open(x.daemon.URL)
	must(t, err)
	d.images = m.withSaved(client)
	return d
}

func newPrivateLab(t *testing.T, schema int) *privateLab {
	t.Helper()
	x := &privateLab{setupHost: setupHostLab(t, schema), registry: testutil.NewRegistry(t, registryUser, registryToken)}
	x.daemon = testutil.NewDocker(t, map[string]*testutil.Registry{"ghcr.io": x.registry})
	x.first, x.second = x.registry.Push(t, "team/shop", "1.0", nil), x.registry.Push(t, "team/shop", "2.0", nil)
	x.images = x.through(t, &x.SiteManager, x.docker)
	return x
}

func (x *privateLab) change(t *testing.T, op string, in management.Selection) (management.DeploymentPlan, agent.Result) {
	t.Helper()
	p, j, r := x.credential(t, op, in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if back := x.Recover(j); back != out {
		t.Fatal("another answer after a restart", out, back)
	}
	return p, out
}

func (x *privateLab) credential(t *testing.T, op string, in management.Selection) (management.DeploymentPlan, agent.Job, agent.Request) {
	t.Helper()
	p, b, err := x.ManagementDeployment(t.Context(), "", op, in)
	must(t, err)
	r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: "ks-" + p.ServerID + ".localhost", PlanDigest: p.Plan, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: r.Domain, Binding: b, Operation: op}
	j.Action = "signed"
	return p, j, r
}

func addShop(token string) management.Selection {
	return management.Selection{Registry: "ghcr.io", Owner: "team", Username: registryUser, Token: &token}
}

func (x *privateLab) add(t *testing.T) management.SavedCredential {
	t.Helper()
	if _, out := x.change(t, "credential-add", addShop(registryToken)); out != (agent.Result{State: agent.Success, Info: "complete"}) {
		t.Fatal(out)
	}
	return x.saved(t)[0]
}

func (x *privateLab) saved(t *testing.T) []management.SavedCredential {
	t.Helper()
	list, err := x.ManagementCredentials(t.Context())
	must(t, err)
	return list.Items
}

// site brings a site online whose image needs the login.
func (x *privateLab) site(t *testing.T) site.Site {
	t.Helper()
	_, err := x.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	must(t, x.Authorize(stageSource, stageRepo))
	c, err := x.Launch(t.Context(), stageSource, stageRepo+"@"+x.first, 0)
	must(t, err)
	must(t, x.Activate(t.Context(), stageSource, c.ID, "local", 0))
	s, err := x.recorded(stageSource)
	must(t, err)
	return s
}

// noToken reads every file that Keelstead wrote.
func noToken(t *testing.T, root string, more ...any) {
	t.Helper()
	check := func(name string, data []byte) {
		for _, form := range testutil.Encoded(registryUser, registryToken) {
			if bytes.Contains(data, []byte(form)) {
				t.Errorf("%s holds the token", name)
			}
		}
	}
	files := 0
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		files++
		check(path, data)
		return err
	}))
	if files < 3 {
		t.Fatal("found nothing to search in", root)
	}
	for _, v := range more {
		data, err := json.Marshal(v)
		must(t, err)
		check("an answer", data)
	}
}

func labRoot(m SiteManager) string { return filepath.Dir(m.host.data) }

func TestCredentialLifecycle(t *testing.T) {
	x := newPrivateLab(t, 31)
	if len(x.saved(t)) != 0 {
		t.Fatal("not empty")
	}
	plan, out := x.change(t, "credential-add", addShop(registryToken))
	if out != (agent.Result{State: agent.Success, Info: "complete"}) || plan.Credential == nil || *plan.Credential != (management.CredentialUse{Registry: "ghcr.io", Owner: "team"}) || plan.Domain != "SERVER" {
		t.Fatalf("%+v %+v", plan, out)
	}
	one := x.saved(t)[0]
	if one.Registry != "ghcr.io" || one.Owner != "team" || one.Username != registryUser || one.LastCheck != "ok" || one.CreatedAt == "" || one.CheckedAt == "" || len(one.Sites) != 0 {
		t.Fatalf("%+v", one)
	}
	if _, _, err := x.ManagementDeployment(t.Context(), "", "credential-add", addShop(registryToken)); err != agent.Refusal("credential_exists") {
		t.Fatal(err)
	}
	s := x.site(t)
	if one = x.saved(t)[0]; !slices.Equal(one.Sites, []string{s.Domain}) {
		t.Fatal(one.Sites)
	}
	// A longer path takes the site over.
	whole := addShop(registryToken)
	whole.Owner = "team/shop"
	if _, out = x.change(t, "credential-add", whole); out.State != agent.Success {
		t.Fatal(out)
	}
	for _, c := range x.saved(t) {
		if (len(c.Sites) == 1) != (c.Owner == "team/shop") {
			t.Fatal(c)
		}
	}
	for _, c := range x.saved(t) {
		p, out := x.change(t, "credential-remove", management.Selection{Credential: c.ID})
		if out.State != agent.Success || !slices.Equal(p.Sites, c.Sites) || p.Credential.ID != c.ID {
			t.Fatal(p, out)
		}
	}
	if len(x.saved(t)) != 0 {
		t.Fatal("still there")
	}
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if _, e := db.Secret(read(t, x.host.key()), inventory.CredentialScope(one.ID)); e == nil {
			t.Fatal("the token stayed")
		}
		return nil
	}))
	for _, op := range []string{"credential-remove", "credential-replace"} {
		in := management.Selection{Credential: one.ID}
		if op == "credential-replace" {
			in.Username, in.Token = registryUser, new(string)
		}
		if _, _, err := x.ManagementDeployment(t.Context(), "", op, in); err != agent.Refusal("not_found") {
			t.Fatal(err)
		}
	}
	noToken(t, labRoot(x.SiteManager), plan, x.saved(t))
}

// A refused or unreachable registry saves nothing, and replacing keeps the
// login that works.
func TestCredentialRefused(t *testing.T) {
	x := newPrivateLab(t, 31)
	before := func(code string, op string, in management.Selection) {
		t.Helper()
		list := x.saved(t)
		if _, out := x.change(t, op, in); out != (agent.Result{State: agent.Failed, Info: code}) {
			t.Fatal(out)
		}
		if after := x.saved(t); len(after) != len(list) || len(list) == 1 && (after[0].Username != list[0].Username || after[0].LastCheck != "ok") {
			t.Fatal(after)
		}
	}
	before("credential_refused", "credential-add", addShop("wrong"))
	x.daemon.BadLogin = true
	before("credential_refused", "credential-add", addShop("wrong"))
	x.daemon.BadLogin = false
	other := addShop(registryToken)
	other.Registry = "registry.example.org"
	before("registry_unreachable", "credential-add", other)
	c := x.add(t)
	wrong := "wrong"
	before("credential_refused", "credential-replace", management.Selection{Credential: c.ID, Username: "someone", Token: &wrong})
	if l, err := (logins{x.SiteManager}).For(t.Context(), stageRepo); err != nil || l.Username != registryUser || l.Token != registryToken {
		t.Fatal("lost the working login", l.Username, err)
	}
	x.registry.Account("robot-2", "second")
	next := "second"
	if _, out := x.change(t, "credential-replace", management.Selection{Credential: c.ID, Username: "robot-2", Token: &next}); out.State != agent.Success {
		t.Fatal(out)
	}
	if after := x.saved(t)[0]; after.ID != c.ID || after.Username != "robot-2" || after.CreatedAt != c.CreatedAt {
		t.Fatal(after)
	}
	if l, err := (logins{x.SiteManager}).For(t.Context(), stageRepo); err != nil || l.Token != "second" {
		t.Fatal(l.Username, err)
	}
	noToken(t, labRoot(x.SiteManager))
}

// What was approved must still be true when the job starts.
func TestCredentialChangedMeanwhile(t *testing.T) {
	x := newPrivateLab(t, 31)
	_, j, r := x.credential(t, "credential-add", addShop(registryToken))
	c := x.add(t)
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "credential_exists"}) {
		t.Fatal(out)
	}
	_, j, r = x.credential(t, "credential-remove", management.Selection{Credential: c.ID})
	x.site(t)
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || len(x.saved(t)) != 1 {
		t.Fatal("removed without naming the new site", out)
	}
}

func TestCredentialCrash(t *testing.T) {
	x := newPrivateLab(t, 31)
	_, j, r := x.credential(t, "credential-add", addShop(registryToken))
	x.images.login = func() { panic("killed") }
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	x.images.login = nil
	want := agent.Result{State: agent.Failed, Info: "refused before changes"}
	if out := x.Recover(j); out != want || x.Recover(j) != out || len(x.saved(t)) != 0 {
		t.Fatal(out)
	}
	// Killed right after the write: the answer was saved with it.
	_, j, r = x.credential(t, "credential-add", addShop(registryToken))
	key := read(t, x.host.key())
	must(t, x.withInventory(true, func(db *inventory.Store, s inventory.Server) error {
		must(t, db.BeginRequest(r.ID, r.Operation, s.ID, [32]byte{}))
		return db.AddCredential(t.Context(), key, inventory.Credential{ID: uuid.NewString(), Registry: "ghcr.io", Path: "team", Username: registryUser}, registryToken)
	}))
	if out := x.Recover(j); out.State != agent.Success || len(x.saved(t)) != 1 {
		t.Fatal(out)
	}
	noToken(t, labRoot(x.SiteManager))
}

func TestImageLookupWithLogin(t *testing.T) {
	x := newPrivateLab(t, 31)
	image := stageRepo + ":1.0"
	if _, err := x.ManagementImage(t.Context(), image); err != agent.Refusal("image_private") {
		t.Fatal(err)
	}
	if use, err := x.ImageCredential(t.Context(), image); err != nil || use != (management.CredentialUse{Registry: "ghcr.io"}) {
		t.Fatal(use, err)
	}
	c := x.add(t)
	found, err := x.ManagementImage(t.Context(), image)
	must(t, err)
	if found.Digest != x.first || found.Credential == nil || *found.Credential != (management.CredentialUse{ID: c.ID, Registry: "ghcr.io", Owner: "team", LastCheck: "ok"}) {
		t.Fatalf("%+v", found)
	}
	// The token ran out. The list says so, and never what the registry said.
	x.registry.Account(registryUser, "renewed")
	x.registry.Set(testutil.Mode{Noise: 2000})
	if _, err = x.ManagementImage(t.Context(), image); err != agent.Refusal("credential_refused") {
		t.Fatal(err)
	}
	if got := x.saved(t)[0]; got.LastCheck != "refused" {
		t.Fatal(got)
	}
	noToken(t, labRoot(x.SiteManager), found)
	// A waiting writer never makes the search wait.
	busy, err := tryLock(x.host.data)
	must(t, err)
	defer busy.Close()
	x.registry.Account(registryUser, registryToken)
	x.registry.Set(testutil.Mode{})
	start := time.Now()
	if _, err = x.ManagementImage(t.Context(), image); err != nil || time.Since(start) > 3*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestSetupWithPrivateImage(t *testing.T) {
	x := newPrivateLab(t, 31)
	form := laravelForm()
	form.Digest = x.first
	id := uuid.NewString()
	if p, _, _ := x.review(t, id, "setup", form); p.Credential != nil {
		t.Fatal("no login is saved", p.Credential)
	}
	j, out := x.run(t, id, "setup", form)
	if out != (agent.Result{State: agent.Failed, Info: "image_private"}) {
		t.Fatal(out)
	}
	if use, err := x.SiteCredential(t.Context(), id); err != nil || use.Registry != "ghcr.io" || use.ID != "" {
		t.Fatal(use, err)
	}
	if _, next := x.stages(t, j, out); next != "continue" {
		t.Fatal(next)
	}
	c := x.add(t)
	p, j, r := x.review(t, id, "setup-continue", nil)
	if p.Credential == nil || p.Credential.ID != c.ID {
		t.Fatal(p.Credential)
	}
	if out = x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	if x.docker.migrations != 1 {
		t.Fatal("no migration")
	}
	s, err := x.recorded("store.test")
	must(t, err)
	if s.Revision != 1 || s.Active.Image != stageRepo+"@"+x.first || !slices.Equal(x.saved(t)[0].Sites, []string{"store.test"}) {
		t.Fatal(s)
	}
	// A migration by hand downloads its own image, and workers start from the
	// one that is online.
	x.daemon.Forget()
	x.daemon.Sent()
	var said bytes.Buffer
	code, err := x.Run(t.Context(), s.Domain, RunOptions{Migration: true, MigrationID: "two", BackupConfirmed: true, Image: stageRepo + "@" + x.second, Args: []string{"php", "artisan", "migrate"}}, &said)
	if err != nil || code != 0 || x.docker.migrations != 2 || len(x.daemon.Sent()) == 0 {
		t.Fatal(code, err)
	}
	update := management.Selection{Digest: x.second}
	s = applyDeployment(t, x.SiteManager, s, "update", update)
	if ps := workerRecords(t, x.SiteManager, s.Domain); s.Active.Image != stageRepo+"@"+x.second || !slices.ContainsFunc(ps, func(p site.Process) bool { return p.Role == "worker" && p.Enabled }) {
		t.Fatal(s.Active, ps)
	}
	noToken(t, labRoot(x.SiteManager), p, said.String())
}

func TestStagingWithPrivateImage(t *testing.T) {
	x := newPrivateLab(t, 31)
	c := x.add(t)
	prod := x.site(t)
	ctx := t.Context()
	in := management.Selection{StageDomain: stageTarget}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(ctx, prod.ID)
	must(t, err)
	in.Baseline = facts.BaselineID
	prod = applyDeployment(t, x.SiteManager, prod, "stage-create", in)
	st, err := x.recorded(stageTarget)
	must(t, err)
	st = applyDeployment(t, x.SiteManager, st, "stage-approve-repository", management.Selection{Repository: stageRepo})
	launch := management.Selection{Digest: x.first}
	p, _, err := x.ManagementDeployment(ctx, st.ID, "stage-launch", launch)
	must(t, err)
	if p.Credential == nil || p.Credential.ID != c.ID {
		t.Fatal(p.Credential)
	}
	// Its image was cleaned up meanwhile, so it is downloaded again.
	x.daemon.Forget()
	x.daemon.Sent()
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", launch)
	if !st.Candidate.Open() || len(x.daemon.Sent()) == 0 {
		t.Fatal(st.Candidate)
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	if x.saved(t)[0].Sites == nil || st.Revision != 1 {
		t.Fatal(st)
	}
	noToken(t, labRoot(x.SiteManager), p)
}

func TestUpdateWithPrivateImage(t *testing.T) {
	x := newPrivateLab(t, 31)
	c := x.add(t)
	s := x.site(t)
	ctx := t.Context()
	in := management.Selection{Digest: x.second}
	uses := func(op string, in management.Selection, want bool) {
		t.Helper()
		p, _, err := x.ManagementDeployment(ctx, s.ID, op, in)
		must(t, err)
		if (p.Credential != nil && p.Credential.ID == c.ID) != want {
			t.Fatal(op, p.Credential)
		}
	}
	uses("update", in, true)
	uses("launch", in, true)
	// Without the login the running version stays.
	x.registry.Account(registryUser, "renewed")
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	if out := x.Execute(ctx, j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "credential_refused"}) {
		t.Fatal(out)
	}
	if x.saved(t)[0].LastCheck != "refused" {
		t.Fatal(x.saved(t))
	}
	x.registry.Account(registryUser, registryToken)
	s = applyDeployment(t, x.SiteManager, s, "update", in)
	if s.Active.Image != stageRepo+"@"+x.second || x.saved(t)[0].LastCheck != "ok" {
		t.Fatal(s.Active, x.saved(t))
	}
	// Nothing that repairs a site ever asks.
	uses("restart", management.Selection{}, false)

	// The login goes. The site stays, with its commands and the way back.
	if _, out := x.change(t, "credential-remove", management.Selection{Credential: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	after, err := x.recorded(s.Domain)
	must(t, err)
	if after.Active.ID != s.Active.ID || after.Stopped {
		t.Fatal(after)
	}
	if code, err := x.Run(ctx, s.Domain, RunOptions{Args: []string{"php", "artisan", "about"}}, &bytes.Buffer{}); err != nil || code != 0 {
		t.Fatal(code, err)
	}
	s = applyDeployment(t, x.SiteManager, s, "restart", management.Selection{})
	must(t, x.Rollback(ctx, s.Domain, s.Revision))
	s, err = x.recorded(s.Domain)
	must(t, err)
	if s.Active.Image != stageRepo+"@"+x.first {
		t.Fatal(s.Active.Image)
	}
	noToken(t, labRoot(x.SiteManager))
}

func TestCIWithPrivateImage(t *testing.T) {
	x := newPrivateLab(t, 31)
	x.add(t)
	s := x.site(t)
	ctx := t.Context()
	g := Grant{Domain: s.Domain, SiteID: s.ID, Mode: "local", Actor: "actor"}
	result, err := x.DeployCI(ctx, g, stageRepo+"@"+x.second, 1)
	must(t, err)
	if result.Revision != 2 {
		t.Fatal(result)
	}
	var sent bool
	for _, v := range x.daemon.Sent() {
		if v.Path == "/auth" {
			continue
		}
		if v.Server != "ghcr.io" || v.Username != registryUser || v.Password != registryToken {
			t.Fatal("wrong login at", v.Path, v.Server)
		}
		sent = true
	}
	if !sent {
		t.Fatal("the login was never used")
	}
	noToken(t, labRoot(x.SiteManager), result)
}

func TestCredentialsBeforeUpgrade(t *testing.T) {
	x := newPrivateLab(t, 30)
	if _, err := x.ManagementCredentials(t.Context()); err != agent.Refusal("upgrade_required") {
		t.Fatal(err)
	}
	if _, _, err := x.ManagementDeployment(t.Context(), "", "credential-add", addShop(registryToken)); err != agent.Refusal("upgrade_required") {
		t.Fatal(err)
	}
	// Public images work as before.
	x.registry.Set(testutil.Mode{Public: true})
	if got, err := x.ManagementImage(t.Context(), stageRepo+":1.0"); err != nil || got.Digest != x.first || got.Credential != nil {
		t.Fatal(got, err)
	}
	s := x.site(t)
	s = applyDeployment(t, x.SiteManager, s, "update", management.Selection{Digest: x.second})
	if s.Revision != 2 {
		t.Fatal(s)
	}
	if use, err := x.SiteCredential(t.Context(), s.ID); err != nil || use.ID != "" || use.Registry != "ghcr.io" {
		t.Fatal(use, err)
	}
}

func TestCredentialBackupAndRestore(t *testing.T) {
	x := newPrivateLab(t, 31)
	c := x.add(t)
	x.site(t)
	for _, scope := range []string{stageSource, ""} {
		r, _, plain := openBackup(t, x.SiteManager, x.key, scope)
		has := bytes.Contains(plain, []byte(c.ID))
		if has != (scope == "") {
			t.Errorf("backup of %q names the credential: %v", scope, has)
		}
		for _, form := range testutil.Encoded(registryUser, registryToken) {
			if bytes.Contains(plain, []byte(form)) {
				t.Errorf("backup of %q holds the token", scope)
			}
		}
		if scope != "" {
			continue
		}
		data := plain
		for name, renewed := range map[string]bool{"token works": false, "token ran out": true} {
			t.Run(name, func(t *testing.T) {
				x.daemon.Forget()
				defer x.registry.Account(registryUser, registryToken)
				if renewed {
					x.registry.Account(registryUser, "renewed")
				}
				target, _ := newServer(t)
				target.services = func() []Check { return nil }
				x.through(t, &target, x.docker)
				path := filepath.Join(t.TempDir(), "restore.tar")
				must(t, os.WriteFile(path, data, 0600))
				key := read(t, x.host.key())
				try := func(token string) (RestorePlan, error) {
					return target.Restore(t.Context(), r.ID, path, token, bytes.NewReader(key))
				}
				plan, err := try("")
				must(t, err)
				_, err = try(plan.Confirmation)
				if renewed {
					if err == nil || !strings.Contains(err.Error(), "docker pull "+stageRepo) || !strings.Contains(err.Error(), "credential_refused") {
						t.Fatal(err)
					}
					noToken(t, labRoot(target), err.Error())
					// The operator downloads it by hand, with a login of their own.
					x.registry.Account(registryUser, registryToken)
					_, err = x.images.images.Pull(t.Context(), stageRepo+"@"+x.first)
					must(t, err)
					x.registry.Account(registryUser, "renewed")
					_, err = try(plan.Confirmation)
				}
				must(t, err)
				if bytes.Equal(read(t, target.host.key()), key) {
					t.Fatal("same key")
				}
				l, err := (logins{target}).For(t.Context(), stageRepo)
				if err != nil || l.Token != registryToken || l.ID != c.ID {
					t.Fatal(l.ID, err)
				}
				noToken(t, labRoot(target))
			})
		}
	}
}
