// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

var nextCache = []management.WritableFolder{{Path: ".next/cache", Kind: management.VersionFolder}, {Path: ".data", Kind: management.KeptFolder}}

func build(text string, more map[string]string) map[string]string {
	files := map[string]string{"server.js": text, "worker.js": text, ".next/BUILD_ID": text}
	for name, v := range more {
		files[name] = v
	}
	return files
}

// newNodeDeployLab has a Node.js site whose first version came from a ZIP.
func newNodeDeployLab(t *testing.T) *deployLab {
	t.Helper()
	x := &deployLab{sourceLab: newNodeCheckLab(t)}
	x.domain = "api.test"
	_, err := x.Create(site.Spec{Domain: x.domain, Type: "node", Health: "/", Port: 3000})
	must(t, err)
	must(t, x.Authorize(x.domain, "ghcr.io/keelstead/node"))
	c := x.nodeZip(t, build("one", nil), management.CheckInput{Writable: nextCache})
	v, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 0)
	must(t, err)
	must(t, x.Activate(t.Context(), x.domain, v.ID, "local", 0))
	x.first = x.now()
	return x
}

func (x *deployLab) nodeZip(t *testing.T, files map[string]string, in management.CheckInput) management.FileCheck {
	t.Helper()
	in.Source, in.Upload = "files", x.upload(t, zipFiles(t, files))
	c := x.checked(t, x.now().ID, in)
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return c
}

func (x *deployLab) update(t *testing.T, in management.Selection) agent.Result {
	t.Helper()
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if x.Recover(j) != out {
		t.Fatal("another answer after a restart", out, x.Recover(j))
	}
	return out
}

func TestDeployNodeFiles(t *testing.T) {
	x := newNodeDeployLab(t)
	v := x.first.Active
	if v.Tree.StartLine() != "node server.js" || v.Image != labNodeImages()[0].Image || v.Tree.PHP != "" {
		t.Fatalf("%+v", v)
	}
	list, err := v.SavedContents()
	must(t, err)
	if want := []string{"HOST=0.0.0.0", "HOSTNAME=0.0.0.0", "PORT=3000"}; !slices.Equal(list.Values, want) {
		t.Fatal(list.Values)
	}
	// Hidden folders are the site's own, and nothing takes them for a draft.
	for at, name := range map[string]string{"/app/.next/cache": "+.next+cache", "/app/.data": "+.data"} {
		dir := x.mount(v, at)
		if filepath.Base(dir) != name {
			t.Error(at, dir)
		}
		must(t, os.WriteFile(filepath.Join(dir, "saved"), []byte("1"), 0644))
	}
	must(t, x.cleanFiles(t.Context()))
	if _, err = os.Stat(filepath.Join(x.mount(v, "/app/.data"), "saved")); err != nil {
		t.Fatal(err)
	}

	// The next version keeps the command.
	c := x.nodeZip(t, build("two", map[string]string{"dist/main.js": ""}), management.CheckInput{})
	p := x.review(t, management.Selection{Prepared: c.ID})
	if p.StartChange != nil || slices.Contains(management.Requires(p), "password") || p.PHP != nil || p.CurrentPHP != "" || p.CurrentNode != "26" || p.CurrentCode.Start != "node server.js" || p.TargetCode.Start != "node server.js" || p.TargetCode.Node != "26" {
		t.Fatalf("%+v %+v", p, p.TargetCode)
	}
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	two := x.now().Active
	if two.Tree.StartLine() != "node server.js" || x.mount(two, "/app/.data") != x.mount(v, "/app/.data") || x.mount(two, "/app/.next/cache") == x.mount(v, "/app/.next/cache") {
		t.Fatalf("%+v", two)
	}

	// Another command belongs to its check, and is another plan.
	files := build("three", map[string]string{"dist/main.js": "3"})
	c = x.nodeZip(t, files, management.CheckInput{Start: "node  --enable-source-maps dist/main.js"})
	p = x.review(t, management.Selection{Prepared: c.ID})
	if p.StartChange == nil || *p.StartChange != (management.StartChange{Current: "node server.js", Next: c.Command}) || !slices.Contains(management.Requires(p), "password") {
		t.Fatalf("%+v", p.StartChange)
	}
	if c.Command != "node --enable-source-maps dist/main.js" || p.CurrentCode.Start != "node server.js" || p.TargetCode.Start != c.Command {
		t.Fatalf("%+v %+v", c, p.TargetCode)
	}
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success || x.now().Active.Tree.StartLine() != c.Command {
		t.Fatal(out, x.now().Active.Tree)
	}
	// Rollback returns the earlier one.
	must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
	if got := x.now().Active; got.Tree.Files != two.Tree.Files || got.Tree.StartLine() != "node server.js" {
		t.Fatalf("%+v", got)
	}
}

// The command of the site can be another one since the check.
func TestNodeCommandChangedSinceTheCheck(t *testing.T) {
	x := newNodeDeployLab(t)
	old := x.nodeZip(t, build("two", nil), management.CheckInput{})
	c := x.nodeZip(t, build("three", map[string]string{"dist/main.js": ""}), management.CheckInput{Start: "node dist/main.js"})
	in := management.Selection{Prepared: old.ID}
	x.review(t, in)
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", in)
	v, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 1)
	must(t, err)
	must(t, x.Activate(t.Context(), x.domain, v.ID, "local", 1))
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed {
		t.Fatal(out)
	}
	x.refused(t, in, "start_missing")
}

func TestNodeVariablesOfTheSite(t *testing.T) {
	x := newNodeDeployLab(t)
	set := func(name, value string) error {
		_, err := x.ChangeSettings(x.domain, map[string]site.Setting{name: {Value: value}})
		return err
	}
	for _, name := range []string{"PORT", "HOST", "HOSTNAME"} {
		if err := set(name, "1"); !errors.Is(err, site.FilesSetting) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
	}
	must(t, set("NODE_ENV", "staging"))
	config := x.now().Config
	for name, value := range map[string]string{"NODE_OPTIONS": "--require=./.data/a.js", "NODE_PATH": "/uploads"} {
		if err := set(name, value); !errors.Is(err, site.NodeSetting) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
		for _, in := range []management.Selection{
			{Name: name, Kind: "setting", Mode: "add", Value: &value, Draft: uuid.NewString()},
			{Variables: []management.NewVariable{{Name: "A", Kind: "setting", Mode: "add", Value: &value}, {Name: name, Kind: "secret", Mode: "add", Value: &value}}, Draft: uuid.NewString()},
		} {
			if _, _, err := x.ManagementDeployment(t.Context(), x.now().ID, "env-set", in); !errors.Is(err, agent.Refusal(site.NodeSetting)) || in.Variables != nil && site.RefusedField(err) != name {
				t.Error(name, err)
			}
		}
	}
	if x.now().Config != config {
		t.Fatal("saved")
	}
	// A folder that becomes writable later counts at the next start.
	c := x.nodeZip(t, build("two", map[string]string{"lib/a.js": ""}), management.CheckInput{})
	must(t, set("NODE_PATH", "/app/lib"))
	must(t, x.updateSite(t.Context(), x.domain, false, func(db *inventory.Store, s site.Site) error {
		return db.SaveFolders(s, []inventory.SiteFolder{{Folder: site.Folder{Path: "lib"}, Listed: true}})
	}))
	if _, err := x.LaunchPrepared(t.Context(), x.domain, c.ID, nil, 1); !errors.Is(err, site.NodeSetting) || !strings.Contains(err.Error(), "NODE_PATH") {
		t.Error(err)
	}
	if now := x.now(); now.Revision != 1 || now.Candidate.Open() {
		t.Fatalf("%+v", now)
	}
}

// A name can be fine when it is saved, and lead through a link of the build into
// a folder of the site.
func TestNodeVariablesThroughLinks(t *testing.T) {
	x := newNodeDeployLab(t)
	files := build("two", map[string]string{"lib/hook.js": "-> ../.data/hook.js", "lib/good.js": "", "more": "-> .data"})
	for name, c := range map[string]struct {
		value string
		want  error
	}{
		"NODE_OPTIONS": {"--require ./lib/hook", site.NodeSetting},
		"NODE_PATH":    {"/app/more/modules", site.NodeSetting},
		"NODE_DEBUG":   {"./lib/hook", nil},
	} {
		_, err := x.ChangeSettings(x.domain, map[string]site.Setting{name: {Value: c.value}})
		must(t, err)
		v, err := x.LaunchPrepared(t.Context(), x.domain, x.nodeZip(t, files, management.CheckInput{}).ID, nil, 1)
		if !errors.Is(err, c.want) || err != nil && !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
		if err == nil {
			must(t, x.Discard(x.domain, v.ID))
		}
		_, err = x.ChangeSettings(x.domain, map[string]site.Setting{name: {Unset: true}})
		must(t, err)
	}
}

// Another folder is another program for the same command. Nothing in it is
// public, because only the program answers.
func TestNodeFolder(t *testing.T) {
	x := newNodeDeployLab(t)
	c := x.nodeZip(t, build("two", map[string]string{"api/server.js": "", "api/data/a.txt": "", "lib/a.js": ""}), management.CheckInput{})
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	if _, err := x.ChangeFolder(t.Context(), x.domain, "lib", 2); !errors.Is(err, agent.Refusal(site.StartMissing)) {
		t.Fatal(err)
	}
	v, err := x.ChangeFolder(t.Context(), x.domain, "api", 2)
	must(t, err)
	must(t, x.Activate(t.Context(), x.domain, v.ID, "local", 2))
	s := x.now()
	list, err := x.activeFiles(s)
	must(t, err)
	if rows := folderRows(s, list, []inventory.SiteFolder{{Folder: site.Folder{Path: "api/data"}, Listed: true}}); s.Active.Folder != "api" || rows[0].Public {
		t.Fatalf("%+v %+v", s.Active, rows)
	}
}

// Whoever goes on with a setup can write another command, also for files that
// were checked with one.
func TestContinueNodeSetup(t *testing.T) {
	x := newNodeCheckLab(t)
	form := nodeForm(x.nodeCheck(t, build("one", nil), management.CheckInput{Writable: nextCache}))
	x.docker.starting = func() error { return errors.New("the page fails") }
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Failed || out.Info != "start_failed" {
		t.Fatal(out)
	}
	x.docker.starting = nil
	c := x.checked(t, id, management.CheckInput{Source: "files", Start: "node worker.js", Upload: x.upload(t, zipFiles(t, build("two", map[string]string{"dist/main.js": ""})))})
	for given, want := range map[string]string{"": "node worker.js", "node dist/main.js": "node dist/main.js"} {
		p, _, _ := x.review(t, id, "setup-continue", &management.Setup{Prepared: c.ID, Start: given})
		if p.TargetCode == nil || p.TargetCode.Start != want {
			t.Fatalf("%s: %+v", given, p.TargetCode)
		}
	}
	_, out := x.run(t, id, "setup-continue", &management.Setup{Prepared: c.ID, Start: "node dist/main.js"})
	if s := x.made(t, id); out.State != agent.Success || s.Active.Tree.StartLine() != "node dist/main.js" {
		t.Fatalf("%+v %+v", out, s.Active.Tree)
	}
}

func nodeForm(c management.FileCheck) *management.Setup {
	root := "."
	return &management.Setup{Type: "node", Access: "public", Domain: "shop.test", Port: 3000, Health: "/", Folder: &root, Memory: 512,
		Prepared: c.ID, Writable: nextCache, Start: c.Command, Database: true, Daily: "02:00",
		Variables: []management.SetupVariable{{Name: "SESSION_SECRET", Value: setupPassword, Secret: true}}}
}

func TestSetupNodeFromFiles(t *testing.T) {
	for _, engine := range []string{site.PostgreSQL, site.MySQL} {
		t.Run(engine, func(t *testing.T) {
			x := newNodeCheckLab(t)
			c := x.nodeCheck(t, build("one", map[string]string{".env.example": "DATABASE_URL=\nSESSION_SECRET=\nMAIL_HOST=\n"}), management.CheckInput{Writable: nextCache})
			if c.State != "ready" {
				t.Fatalf("%+v", c.Refusal)
			}
			form := nodeForm(c)
			form.DatabaseEngine = engine
			id := uuid.NewString()
			p, j, r := x.review(t, id, "setup", form)
			if v := p.Project; v == nil || v.ID != c.ID || v.Node != "26" || !slices.Equal(noticeOf(*v, "variables_missing"), []string{"MAIL_HOST"}) ||
				p.TargetCode == nil || p.TargetCode.Start != "node server.js" || p.TargetCode.Node != "26" || !slices.Contains(p.Supplied, "DATABASE_URL") {
				t.Fatalf("%+v %+v", p, p.TargetCode)
			}
			out := x.Execute(t.Context(), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Success, Info: "complete"}) || x.Recover(j) != out {
				t.Fatal(out, x.Recover(j))
			}
			s := x.made(t, id)
			if s.Revision != 1 || !s.NodeClients || s.Active.Folder != "" || s.Active.Tree.StartLine() != "node server.js" || s.MemoryLimit() != 512 {
				t.Fatalf("%+v", s)
			}
			address := envValue(t, x.docker.env, "DATABASE_URL")
			if engine == site.PostgreSQL && !strings.HasPrefix(address, "postgresql://") || engine == site.MySQL && !strings.HasPrefix(address, "mysql://") {
				t.Fatal("another address")
			}
		})
	}
}

// Below schema 36 a new site gets no database names that Node.js clients read.
func TestSetupNodeImageNeedsSchema36(t *testing.T) {
	for schema, want := range map[int]error{35: site.NodeUpgrade, 36: nil} {
		x, id := setupHostLab(t, schema), uuid.NewString()
		form := &management.Setup{Environment: id, Type: "node", Access: "public", Domain: "shop.test", Port: 3000, Health: "/", Memory: 256,
			Image: stageRepo + "@" + updateDigest, Database: true, DatabaseEngine: site.PostgreSQL, Daily: "02:00"}
		_, _, err := x.ManagementDeployment(t.Context(), id, "setup", management.Selection{Draft: uuid.NewString(), Setup: form})
		if !errors.Is(err, want) || want == nil && err != nil {
			t.Errorf("%d: %v", schema, err)
		}
	}
}

func TestSetupNodeRefusals(t *testing.T) {
	x := newNodeCheckLab(t)
	refused := func(name, code string, change func(*management.Setup)) {
		t.Helper()
		form := nodeForm(x.nodeCheck(t, build("one", map[string]string{"dist/main.js": ""}), management.CheckInput{Writable: nextCache}))
		form.Environment = uuid.NewString()
		change(form)
		if _, _, err := x.ManagementDeployment(t.Context(), form.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: form}); code == "" && err != nil || code != "" && (err == nil || planCode(err) != code) {
			t.Error(name, err)
		}
	}
	refused("another command", "", func(f *management.Setup) { f.Start = "node dist/main.js" })
	refused("a file that is not there", "start_missing", func(f *management.Setup) { f.Start = "node main.js" })
	refused("a program that the site can change", string(site.FoldersStart), func(f *management.Setup) {
		f.Start = "node dist/main.js"
		f.Writable = []management.WritableFolder{{Path: "dist", Kind: management.KeptFolder}}
	})
	refused("a folder that is not there", string(site.FoldersMissing), func(f *management.Setup) {
		f.Writable = append(slices.Clone(nextCache), management.WritableFolder{Path: "var", Kind: management.KeptFolder})
	})
	refused("a variable that loads code from the uploads", string(site.NodeSetting), func(f *management.Setup) {
		f.Variables = append(f.Variables, management.SetupVariable{Name: "NODE_OPTIONS", Value: "--require=/uploads/a.js"})
	})
	refused("another folder", string(site.FolderMissing), func(f *management.Setup) { f.Folder = new(string); *f.Folder = "api" })
}

// A copy starts as production does, until somebody writes another command.
func TestNodeStagingCopy(t *testing.T) {
	x := newNodeDeployLab(t)
	prod, st := x.now(), x.staged(t)
	// A copy takes the checked files of its production site.
	same := x.nodeZip(t, build("two", nil), management.CheckInput{})
	other := x.nodeZip(t, build("three", map[string]string{"dist/main.js": ""}), management.CheckInput{Start: "node dist/main.js"})
	p, _, err := x.ManagementDeployment(t.Context(), st.ID, "stage-launch", management.Selection{Prepared: same.ID})
	must(t, err)
	if p.StartChange != nil || p.TargetCode.Start != "node server.js" {
		t.Fatalf("%+v", p)
	}
	p, _, err = x.ManagementDeployment(t.Context(), st.ID, "stage-launch", management.Selection{Prepared: other.ID})
	must(t, err)
	if p.StartChange == nil || p.StartChange.Current != "node server.js" || p.StartChange.Next != "node dist/main.js" || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	j, r := reviewDeployment(t, x.SiteManager, st, "stage-launch", management.Selection{Prepared: other.ID})
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success {
		t.Fatal(out)
	}
	st = x.stage(t)
	if got := st.Candidate; got.Tree.StartLine() != "node dist/main.js" || x.now().Active.Tree.StartLine() != "node server.js" || prod.ID == st.ID {
		t.Fatalf("%+v", got)
	}
	if limit := st.MemoryLimit(); limit != 512 {
		t.Fatal(limit)
	}

	// Production gets what the copy proved, with its command. The first question
	// before saved commands is for the image of this type of site.
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	x.save(t, x.domain, site.CommandSet{Commands: []site.Command{{Text: "node warm.js", Limit: 1}}})
	x.docker.checked = nil
	p, _, err = x.ManagementDeployment(t.Context(), prod.ID, "stage-promote", management.Selection{})
	must(t, err)
	if p.StartChange == nil || p.StartChange.Current != "node server.js" || p.StartChange.Next != "node dist/main.js" || slices.Contains(management.Requires(p), "password") {
		t.Fatalf("%+v", p)
	}
	now := applyDeployment(t, x.SiteManager, x.now(), "stage-promote", management.Selection{})
	if now.Active.Tree.StartLine() != "node dist/main.js" || now.Active.Tree.Files != st.Active.Tree.Files || now.Revision != 2 {
		t.Fatalf("%+v", now.Active)
	}
	if len(x.docker.checked) == 0 {
		t.Fatal("no check of the image")
	}
	a, err := x.artifact(now, now.Active)
	if must(t, err); a.PHP != nil || !strings.HasPrefix(a.Runtime, "Node.js v26.") {
		t.Fatalf("%+v", a)
	}
	// Mounts of the copy and of production are never the same.
	if x.mount(now.Active, "/app/.data") != x.mount(prod.Active, "/app/.data") || x.mount(now.Active, "/app/.data") == x.mount(st.Active, "/app/.data") {
		t.Fatal("folders of the copy went to production")
	}
}

// Settings change the command or Node.js for the files that are online. Nobody
// sends them again.
func TestNodeSettingsKeepTheFiles(t *testing.T) {
	x := newNodeDeployLab(t)
	files := x.first.Active.Tree.Files
	online := func(in management.CheckInput) management.FileCheck {
		t.Helper()
		in.Source = "online"
		return x.checked(t, x.now().ID, in)
	}
	c := online(management.CheckInput{Start: "node worker.js"})
	if c.State != "ready" || c.Files == 0 || c.File == "" {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	p := x.review(t, management.Selection{Prepared: c.ID})
	if p.StartChange == nil || p.StartChange.Next != "node worker.js" || p.CurrentCode.Files != files || p.TargetCode.Files != files {
		t.Fatalf("%+v", p)
	}
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	if v := x.now().Active; v.Tree.Files != files || v.Tree.StartLine() != "node worker.js" {
		t.Fatalf("%+v", v)
	}
	page, err := x.ManagementFiles(t.Context(), x.now().ID)
	if must(t, err); page.Start != "node worker.js" || page.NodeVersion != "26" || !slices.Equal(page.Node, []string{"26", "24"}) || page.Newer != nil {
		t.Fatalf("%+v", page)
	}
	c = online(management.CheckInput{Node: "24"})
	p = x.review(t, management.Selection{Prepared: c.ID})
	if p.StartChange != nil || p.CurrentNode != "26" || p.TargetCode.Node != "24" {
		t.Fatalf("%+v", p)
	}
	x.docker.runtime = node24
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	v := x.now().Active
	if v.Image != labNodeImages()[1].Image || v.Tree.Files != files || v.Tree.StartLine() != "node worker.js" {
		t.Fatalf("%+v", v)
	}
	if c = online(management.CheckInput{Start: "node gone.js"}); c.State != "failed" || c.Refusal.Code != string(site.StartMissing) {
		t.Fatalf("%+v", c)
	}
}

// The command is the same, but it starts another file.
func TestNodeStagingFolderNeedsThePassword(t *testing.T) {
	x := newNodeDeployLab(t)
	c := x.nodeZip(t, build("two", map[string]string{"api/server.js": ""}), management.CheckInput{})
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	st := x.staged(t)
	_, digest, _ := strings.Cut(x.now().Active.Image, "@")
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", management.Selection{Digest: digest})
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	p, _, err := x.ManagementDeployment(t.Context(), st.ID, "stage-root", management.Selection{Folder: choose("api")})
	must(t, err)
	if want := (management.StartChange{Current: "node server.js in /app", Next: "node server.js in /app/api"}); p.StartChange == nil || *p.StartChange != want || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v %+v", p.StartChange, p)
	}
	st = applyDeployment(t, x.SiteManager, st, "stage-root", management.Selection{Folder: choose("api")})
	applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	p, _, err = x.ManagementDeployment(t.Context(), x.now().ID, "stage-promote", management.Selection{})
	must(t, err)
	if p.StartChange == nil || p.StartChange.Next != "node server.js in /app/api" {
		t.Fatalf("%+v", p.StartChange)
	}
}

// The data of a hidden folder can go like that of any other.
func TestNodeHiddenFolderDeleted(t *testing.T) {
	x := newNodeDeployLab(t)
	applyDeployment(t, x.SiteManager, x.now(), management.SaveFolders, management.Selection{Folders: []management.WritableFolder{}})
	for _, text := range []string{"two", "three"} {
		c := x.nodeZip(t, build(text, nil), management.CheckInput{Writable: []management.WritableFolder{}})
		if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
			t.Fatal(out)
		}
	}
	data := filepath.Join(x.host.sites, x.now().ID, x.now().ID, keptFolders, site.Folder{Path: ".data"}.Name())
	if _, err := os.Stat(data); err != nil {
		t.Fatal(err)
	}
	applyDeployment(t, x.SiteManager, x.now(), management.DeleteFolder, management.Selection{Path: ".data"})
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("still there", err)
	}
}
