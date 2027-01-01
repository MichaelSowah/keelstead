// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/wordpress"
)

const newPassword = `a "new" \ pass'word`

func passwordChange() management.Selection {
	return management.Selection{Secret: []byte(newPassword), WithToken: true}
}

// refusedAction runs one action and wants this answer from its review or its job.
func (x *sourceLab) refusedAction(t *testing.T, s site.Site, op string, in management.Selection, code string) {
	t.Helper()
	p, b, err := x.ManagementDeployment(t.Context(), s.ID, op, in)
	if err == nil {
		r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Selection: &in}
		j := agent.Job{ID: r.ID, Domain: p.Domain, Binding: b, Operation: op, ExpectedRevision: p.Revision}
		j.Action = "signed"
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		if out != (agent.Result{State: agent.Failed, Info: code}) || x.Recover(j) != out {
			t.Error(op, out, "instead of", code)
		}
		return
	}
	var got agent.Refusal
	if !errors.As(err, &got) || string(got) != code {
		t.Error(op, err, "instead of", code)
	}
}

func TestWordPressPassword(t *testing.T) {
	x, _, s, _ := liveWordPress(t, wordpress.Standard)
	applyDeployment(t, x.SiteManager, s, management.WordPressPassword, passwordChange())
	w := &x.docker.wp
	if w.password != newPassword+"\n" || !slices.Equal(w.calls, []string{"password ama"}) {
		t.Fatalf("%q %q", w.password, w.calls)
	}
	if len(w.args) == 0 || len(w.env.Values) == 0 {
		t.Fatal("nothing to look at")
	}
	if slices.ContainsFunc(append(slices.Clone(w.args), w.env.Values...), func(v string) bool { return strings.Contains(v, "pass'word") }) {
		t.Fatal("the password is in the command")
	}
	// The agent was started again and has it no more.
	in := passwordChange()
	in.Secret = nil
	x.refusedAction(t, s, management.WordPressPassword, in, "draft_expired")
	in.WithToken = false
	x.refusedAction(t, s, management.WordPressPassword, in, "draft_expired")
	w.hook = func(string) int { return 13 }
	x.refusedAction(t, s, management.WordPressPassword, passwordChange(), "wordpress_no_administrator")
	w.hook = func(string) int { return 1 }
	x.refusedAction(t, s, management.WordPressPassword, passwordChange(), "wordpress_command_failed")
}

func TestWordPressUpdatesSwitch(t *testing.T) {
	x, _, s, _ := liveWordPress(t, wordpress.Standard)
	off, on := false, true
	if now := applyDeployment(t, x.SiteManager, s, management.WordPressUpdates, management.Selection{Updates: &off}); now.WordPress.Updates {
		t.Fatal("still on")
	}
	if now := applyDeployment(t, x.SiteManager, s, management.WordPressUpdates, management.Selection{Updates: &on}); !now.WordPress.Updates {
		t.Fatal("still off")
	}
	x.refusedAction(t, s, management.WordPressUpdates, management.Selection{}, "invalid")
}

func shopFacts(prefix, administrator string, network bool) (wordpress.Facts, error) {
	if prefix != "wp_" || administrator != "ama" || network {
		return wordpress.Facts{}, errors.New("another question")
	}
	return wordpress.Facts{Title: "Shop", Email: "ama@example.test", Administrators: []string{"ama", "kofi"}, Stylesheet: "dawn", Template: "dawn", Plugins: []string{"woocommerce/woocommerce.php"}}, nil
}

func (x *sourceLab) panel(t *testing.T, s site.Site) management.WordPressState {
	t.Helper()
	x.work().pending.Wait()
	p, err := x.ManagementWordPress(t.Context(), s.ID)
	must(t, err)
	return p
}

func item(list []management.WordPressItem, id string) management.WordPressItem {
	for _, i := range list {
		if i.ID == id {
			return i
		}
	}
	return management.WordPressItem{}
}

func TestWordPressPanel(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		t.Run(mode, func(t *testing.T) {
			x, w, s, _ := liveWordPress(t, mode)
			p := x.panel(t, s)
			if p.Known || p.Mode != mode || p.Version != "7.2" || p.CheckedAt != "" || len(p.Plugins) == 0 || item(p.Plugins, "woocommerce").Active || item(p.Plugins, "woocommerce").Own {
				t.Fatalf("%+v", p)
			}
			x.pg.facts = shopFacts
			w.Plugin("woocommerce", "11.5.0", map[string]string{"woocommerce.php": pluginFile("WooCommerce", "11.5.0")}, nil)
			w.Core("7.2.1", map[string]string{"index.php": "1"})
			w.Core("7.3", map[string]string{"index.php": "3"})
			if p, err := x.ManagementWordPressLook(t.Context(), s.ID); err != nil || !p.Checking && p.CheckedAt == "" {
				t.Fatalf("%+v %v", p, err)
			}
			p = x.panel(t, s)
			if !p.Known || p.Title != "Shop" || p.Email != "ama@example.test" || !slices.Equal(p.Administrators, []string{"ama", "kofi"}) || p.Next != "7.3" || p.Checking || p.CheckError != "" || p.CheckedAt == "" || len(p.Changed) != 0 {
				t.Fatalf("%+v", p)
			}
			if shop := item(p.Plugins, "woocommerce"); !shop.Active || !shop.Directory || shop.Own || shop.Next != "11.5.0" {
				t.Fatalf("%+v", shop)
			}
		})
	}
}

// Files that somebody changed or added are named, and an own plugin gets no
// updates from the directory only because of its name.
func TestWordPressChangedFiles(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	dir := x.keptPath(s, site.Folder{Path: wordpress.PluginFolder, Kept: true})
	write := func(name, text string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0755))
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0644))
	}
	write("woocommerce/added.php", "<?php")
	write("woocommerce/.DS_Store", "x")
	must(t, os.Symlink("/etc/passwd", filepath.Join(dir, "woocommerce/link.php")))
	must(t, os.Symlink("/etc", filepath.Join(dir, "linked")))
	must(t, os.Symlink("/etc/passwd", filepath.Join(dir, "linked.php")))
	theme := filepath.Join(x.keptPath(s, site.Folder{Path: wordpress.ThemeFolder, Kept: true}), "linked")
	must(t, os.Mkdir(theme, 0755))
	must(t, os.Symlink("/etc/passwd", filepath.Join(theme, "style.css")))
	write("ours/ours.php", pluginFile("Our own", "1.0"))
	w.Plugin("ours", "9.0", map[string]string{"ours.php": pluginFile("Somebody else's", "9.0")}, map[string]any{"name": "Somebody else's"})
	if _, err := x.look(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	p := x.panel(t, s)
	if !slices.Equal(p.Changed, []string{"woocommerce/added.php", "woocommerce/link.php"}) {
		t.Errorf("%q", p.Changed)
	}
	if own := item(p.Plugins, "ours"); own.Directory || !own.Own || own.Next != "" || own.Version != "1.0" {
		t.Errorf("%+v", own)
	}
	w.Broken["/core/version-check/1.7/"] = func(*http.Request) (*http.Response, error) { return nil, errors.New("no route") }
	if _, err := x.look(t.Context(), s); err == nil {
		t.Fatal("no error")
	}
	if p = x.panel(t, s); p.CheckError != "wordpress_unreachable" || p.CheckedAt == "" || len(p.Changed) != 2 {
		t.Errorf("%+v", p)
	}
}

func TestWordPressSearch(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	w.Plugin("mail", "2.0", nil, map[string]any{"name": "Mail &amp; more", "requires": "8.0", "requires_php": "9.0", "requires_plugins": []string{"woocommerce", "queue"}})
	w.Plugin("woocommerce", "11.5.0", nil, map[string]any{"tested": "7.1"})
	w.Found("plugin", "mail", "mail", "woocommerce")
	out, err := x.ManagementPackages(t.Context(), s.ID, management.PackageSearch{Kind: "plugin", Query: "mail"})
	if err != nil || len(out.Items) != 2 {
		t.Fatalf("%+v %v", out, err)
	}
	a, b := out.Items[0], out.Items[1]
	if a.Name != "Mail & more" || a.Installed || !a.Tested || a.NeedsPHP != "9.0" || a.NeedsWordPress != "8.0" || !slices.Equal(a.Also, []string{"queue"}) || !b.Installed || b.Tested || b.NeedsPHP != "" {
		t.Fatalf("%+v", out.Items)
	}
	for query, found := range map[string]int{"https://wordpress.org/plugins/mail/": 1, "https://de.wordpress.org/plugins/mail": 1, "https://wordpress.org/themes/mail/": 0, "https://wordpress.org/plugins/none/": 0} {
		if out, err = x.ManagementPackages(t.Context(), s.ID, management.PackageSearch{Kind: "plugin", Query: query}); err != nil || len(out.Items) != found {
			t.Errorf("%s: %+v %v", query, out, err)
		}
	}
}

// ownJobs is a queue that runs a job at once.
type ownJobs struct {
	x      *sourceLab
	t      *testing.T
	paused bool
	before func()
	out    []agent.Result
	jobs   []agent.Job
}

func (q *ownJobs) Accepts() bool { return !q.paused }
func (q *ownJobs) SubmitOwn(r agent.Request, b agent.Binding) (agent.Job, error) {
	if q.before != nil {
		q.before()
	}
	j := agent.Job{ID: r.ID, Actor: agent.OwnActor, Domain: r.Domain, Binding: b, Operation: r.Operation, ExpectedRevision: r.ExpectedRevision}
	j.Action = "signed"
	out := q.x.Execute(q.t.Context(), j, r, func() bool { return true })
	q.jobs, q.out = append(q.jobs, j), append(q.out, out)
	return j, nil
}

func (x *sourceLab) newsOf(t *testing.T, s site.Site) (n inventory.WordPressNews) {
	t.Helper()
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) (err error) {
		n, _, err = db.WordPressNews(s)
		return err
	}))
	return n
}

func securityLab(t *testing.T, mode string) (*sourceLab, *testutil.WordPress, site.Site, *ownJobs) {
	x, w, s, _ := liveWordPress(t, mode)
	w.Core("7.3", wordpressCore("7.3"))
	w.Core("7.2.1", wordpressCore("7.2.1"))
	w.Language("7.2.1", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo again"})
	return x, w, s, &ownJobs{x: x, t: t}
}

func TestWordPressSecurityRelease(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		t.Run(mode, func(t *testing.T) {
			x, _, s, q := securityLab(t, mode)
			q.paused = true
			must(t, x.checkWordPress(t.Context(), q, time.Now()))
			if x.newsOf(t, s).Core != "" {
				t.Fatal("asked while the queue is paused")
			}
			q.paused = false
			must(t, x.checkWordPress(t.Context(), q, time.Now()))
			if len(q.out) != 1 || q.out[0].State != agent.Success {
				t.Fatal(q.out)
			}
			now := x.made(t, s.ID)
			if c, err := wordpress.ReadContents(now.Active.Tree.WordPress); err != nil || c.Version != "7.2.1" || now.Revision != s.Revision+1 {
				t.Fatal(c, now.Revision, err)
			}
			// The news are about the older version, so nothing happens twice.
			must(t, x.checkWordPress(t.Context(), q, time.Now()))
			if len(q.out) != 1 {
				t.Fatal("a second job")
			}
		})
	}
}

func TestWordPressSecurityReleaseStays(t *testing.T) {
	off := management.Selection{Updates: new(bool)}
	t.Run("switched off", func(t *testing.T) {
		x, _, s, q := securityLab(t, wordpress.Standard)
		applyDeployment(t, x.SiteManager, s, management.WordPressUpdates, off)
		must(t, x.checkWordPress(t.Context(), q, time.Now()))
		if len(q.out) != 0 || x.newsOf(t, s).Security != "7.2.1" {
			t.Fatal(q.out)
		}
	})
	t.Run("switched off meanwhile", func(t *testing.T) {
		x, _, s, q := securityLab(t, wordpress.Standard)
		q.before = func() { applyDeployment(t, x.SiteManager, s, management.WordPressUpdates, off) }
		must(t, x.checkWordPress(t.Context(), q, time.Now()))
		if len(q.out) != 1 || q.out[0] != (agent.Result{State: agent.Failed, Info: "wordpress_updates_off"}) || x.made(t, s.ID).Revision != s.Revision {
			t.Fatal(q.out)
		}
	})
	t.Run("does not start", func(t *testing.T) {
		x, _, s, q := securityLab(t, wordpress.Standard)
		q.before = func() { x.docker.wp.hook = func(string) int { return 1 } }
		now := time.Now()
		for _, v := range []struct {
			after time.Duration
			jobs  int
		}{{0, 1}, {time.Hour, 1}, {25 * time.Hour, 2}, {50 * time.Hour, 3}, {200 * time.Hour, 3}} {
			_ = x.checkWordPress(t.Context(), q, now.Add(v.after))
			if len(q.out) != v.jobs || x.newsOf(t, s).Tries != v.jobs {
				t.Fatal(v, q.out, x.newsOf(t, s))
			}
		}
		if q.out[0].State != agent.Failed || x.made(t, s.ID).Revision != s.Revision {
			t.Fatal(q.out[0])
		}
	})
}

// The password of a copy is its own. A project has its accounts to itself.
func TestWordPressPasswordOnCopy(t *testing.T) {
	x, _, prod, _ := liveWordPress(t, wordpress.Managed)
	st := x.copyOfSite(t, prod)
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", liveVersion(prod))
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	x.docker.wp.calls = nil
	applyDeployment(t, x.SiteManager, st, management.WordPressPassword, passwordChange())
	if w := x.docker.wp; w.password != newPassword+"\n" || !slices.Equal(w.calls, []string{"password ama"}) || !slices.Contains(w.env.Values, "DB_DATABASE="+st.Database.Physical()) {
		t.Fatalf("%q %q", w.password, w.calls)
	}
	must(t, x.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		project := prod
		project.WordPress = site.WordPress{Mode: wordpress.Project}
		if _, err := x.wordpressPlan(db, project, agent.Binding{}, management.DeploymentPlan{}, management.WordPressPassword, passwordChange()); planCode(err) != "invalid" {
			t.Error(err)
		}
		return nil
	}))
}

// Nobody knows whether WordPress took a password before the agent was killed. So
// the job fails, and the same form can simply be sent again.
func TestWordPressPasswordKilled(t *testing.T) {
	x, _, s, _ := liveWordPress(t, wordpress.Standard)
	in := passwordChange()
	j, r := reviewDeployment(t, x.SiteManager, s, management.WordPressPassword, in)
	x.docker.wp.hook = func(string) int { panic("killed") }
	func() {
		defer func() {
			if recover() != "killed" {
				t.Fatal("not killed")
			}
		}()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	x.docker.wp.hook = nil
	out := x.Recover(j)
	if out.State != agent.Failed || x.Recover(j) != out {
		t.Fatal(out)
	}
	applyDeployment(t, x.SiteManager, s, management.WordPressPassword, passwordChange())
	if x.docker.wp.password != newPassword+"\n" {
		t.Fatalf("%q", x.docker.wp.password)
	}
}
