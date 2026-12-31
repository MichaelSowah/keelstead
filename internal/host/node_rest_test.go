// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// data is the folder that newNodeDeployLab keeps for the site.
func (x *deployLab) data(m SiteManager, s site.Site) string {
	return m.keptPath(s, site.Folder{Path: ".data"})
}

// A backup brings back the build, the start command and what the site saved,
// for the whole server and for one site under another name.
func TestNodeBackup(t *testing.T) {
	x := newNodeDeployLab(t)
	mine := map[string]string{"orders.db": "of the site"}
	put(t, x.data(x.SiteManager, x.now()), mine)
	same := func(m SiteManager, domain string) {
		t.Helper()
		s, err := m.recorded(domain)
		must(t, err)
		if s.Stopped || s.Active.Tree.Files != x.first.Active.Tree.Files || s.Active.Tree.Start != x.first.Active.Tree.Start || s.Active.Folder != "" {
			t.Fatalf("%+v", s)
		}
		if got := contents(t, x.data(m, s)); !reflect.DeepEqual(got, mine) {
			t.Fatal(got)
		}
	}
	r, _, data := openBackup(t, x.SiteManager, x.key, "")
	target, run := restoreFixture(t, x.SiteManager, r.ID, data)
	target.tools.nodeImages = labNodeImages
	plan, err := run("")
	must(t, err)
	plan, err = run(plan.Confirmation)
	must(t, err)
	if len(plan.NotStarted) != 0 {
		t.Fatal(plan.NotStarted)
	}
	same(target, x.domain)

	r, _, data = openBackup(t, x.SiteManager, x.key, x.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	for _, m := range []SiteManager{x.SiteManager, newNodeCheckLab(t).SiteManager} {
		restore := func(token string) ImportPlan {
			t.Helper()
			plan, err := m.RestoreSite(t.Context(), r.ID, path, "copy.test", token, bytes.NewReader(read(t, x.host.key())))
			must(t, err)
			return plan
		}
		restore(restore("").Confirmation)
		same(m, "copy.test")
	}
	// Schema 35 does not know the start command.
	older := setupHostLab(t, 35)
	if _, err := older.RestoreSite(t.Context(), r.ID, path, "copy.test", "", bytes.NewReader(read(t, x.host.key()))); err == nil {
		t.Fatal("restored into an older inventory")
	}
}

// The page Files and SFTP show the kept folder, and the version only to read.
func TestNodeDiskAndSFTP(t *testing.T) {
	n := newNodeDeployLab(t)
	useFiles(n.setupHost)
	s := n.now()
	x := &sftpLab{&diskLab{filesLab: n.filesLab, id: s.ID, kept: n.data(n.SiteManager, s)}, &fakeSFTP{taken: []string{"root"}}}
	x.tools.sftp = x.f
	x.disks().base = context.Background()
	t.Cleanup(func() { x.disks().pending.Wait() })
	put(t, x.kept, map[string]string{"orders.txt": "one"})
	var state management.DiskState
	must(t, x.ask(management.DiskPlaces, management.DiskInput{}, &state))
	var names []string
	for _, p := range state.Places {
		names = append(names, p.Kind+" "+p.Path)
		items := x.list(p.ID)
		if _, ok := items["server.js"]; ok != (p.Kind == "release") {
			t.Error(p, items)
		}
		if _, ok := items["orders.txt"]; ok != (p.Kind == "kept") {
			t.Error(p, items)
		}
	}
	if !slices.ContainsFunc(names, func(v string) bool { return strings.HasPrefix(v, "kept") }) || !slices.ContainsFunc(names, func(v string) bool { return strings.HasPrefix(v, "release") }) {
		t.Fatal(names)
	}
	x.do(management.AddSFTP, account("dev", "Laptop", "/.data", 0))
	if got := x.row("dev"); got.Username != "dev" {
		t.Fatalf("%+v", got)
	}
}

// Saved commands and cron jobs start node as the site does. A command that
// makes files does so in the folders of the new version.
func TestNodeCommands(t *testing.T) {
	x := newNodeDeployLab(t)
	const warm, clear = "node scripts/warm.js", "node scripts/clear.js"
	x.docker.deploy.inside = func(r *labRun) engine.CommandResult {
		if r.line() == warm {
			list, err := r.site.Candidate.SavedContents()
			must(t, err)
			for _, m := range list.Mounts {
				if m.Target == "/app/.next/cache" {
					must(t, os.WriteFile(filepath.Join(m.Source, "warm"), []byte(r.line()), 0600))
				}
			}
		}
		return ended(0)
	}
	set := site.CommandSet{Files: []site.Command{{Text: warm, Limit: 5}}, Commands: []site.Command{{Text: clear, Limit: 5}}}
	applyDeployment(t, x.SiteManager, x.now(), management.SaveCommands, management.Selection{CommandSet: &set})
	c := x.nodeZip(t, build("two", map[string]string{"scripts/warm.js": "", "scripts/clear.js": ""}), management.CheckInput{})
	if out := x.update(t, management.Selection{Prepared: c.ID}); out.State != agent.Success {
		t.Fatal(out)
	}
	s := x.now()
	if got := string(read(t, filepath.Join(x.mount(s.Active, "/app/.next/cache"), "warm"))); got != warm {
		t.Fatal(got)
	}
	if s.Revision != 2 || !slices.Contains(x.docker.deploy.started, clear) {
		t.Fatal(s.Revision, x.docker.deploy.started)
	}

	h := cronLabOn(t, x.setupHost, s)
	applyDeployment(t, h.SiteManager, s, management.SaveCron, cronForm("", "Reports", "* * * * *", clear))
	job := h.jobs(t).Jobs[0]
	r, err := h.start(t, job.ID, minute0, true)
	if err != nil || r.State != "running" {
		t.Fatal(r, err)
	}
	time.AfterFunc(20*time.Millisecond, func() { h.engine.end(r.ID, 0) })
	must(t, h.followCron(t.Context(), r))
	if got := h.history(t, job.ID); got != "ok" {
		t.Fatal(got)
	}
}

// Caddy treats a site from a Node.js build like every other one with a
// container. It never serves its files itself.
func TestNodeBehindCaddy(t *testing.T) {
	x := newNodeDeployLab(t)
	lab := &draftLab{routeLab: &routeLab{testRoutes: x.router.(*testRoutes)}}
	x.router = lab
	s := x.now()
	m := x.SiteManager

	d := lab.state(t, m, s.ID).Document
	d.Forward, d.Headers = true, []management.RoutingHeader{{Type: "Response", Name: "X-Robots-Tag", Value: "noindex"}}
	draft, err := save(t, m, s.ID, 0, d)
	must(t, err)
	s = applyDeployment(t, m, s, management.RoutingApply, management.Selection{RoutingDraft: draft.Number})
	m.tools.points = func(context.Context, string) (string, error) { return "here", nil }
	s = lab.done(t, m, s, management.AddNames, named("local", "www."+x.domain))
	s = applyDeployment(t, m, s, management.SaveCache, caching(cached(t, m, s.ID), "1 week", "", "/downloads/"))
	s = applyDeployment(t, m, s, management.SaveProtection, traffic(protection(t, m, s.ID), func(v *management.Traffic) { v.Filter = true }))
	text := string(lab.file.File)
	for _, want := range []string{"www." + x.domain, "X-Robots-Tag", "max-age=604800", "reverse_proxy"} {
		if !strings.Contains(text, want) {
			t.Error("no", want)
		}
	}
	if strings.Contains(text, "file_server") || strings.Contains(text, x.host.treeRoot()) {
		t.Error("Caddy serves the files")
	}
	if t.Failed() {
		t.Log(text)
	}
}

// Retiring a site and removing its data leaves nothing of the build behind.
func TestNodeRetired(t *testing.T) {
	x := newNodeDeployLab(t)
	s := x.now()
	dir := filepath.Join(x.host.sites, s.ApplicationID, s.ID)
	put(t, x.data(x.SiteManager, s), map[string]string{"orders.db": "of the site"})
	must(t, x.Delete(t.Context(), x.domain, Confirmation(s)))
	r, _, _ := openBackup(t, x.SiteManager, x.key, "")
	purge := crashPurger(x.SiteManager)
	purge.readers.uploadUID = siteUser
	p, err := purge.check(t.Context(), s.ID, r.ID)
	must(t, err)
	state, err := purge.confirm(t.Context(), s.ID, p.Token, approvePurge)
	must(t, err)
	if state.Finished == "" || !slices.Equal(state.Kept, []string{".data"}) {
		t.Fatalf("%+v", state)
	}
	for _, name := range []string{dir, filepath.Join(x.host.treeRoot(), s.Active.Tree.Files)} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Error("left", name, err)
		}
	}
}
