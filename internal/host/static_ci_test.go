// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/templates"
)

// staticPushLab is a static site whose first version came as a ZIP.
type staticPushLab struct {
	*staticCheckLab
	push *pushLab
	hook *hookRoutes
	s    site.Site
}

func newStaticPushLab(t *testing.T, domain string) *staticPushLab {
	t.Helper()
	defer func(was time.Duration) { t.Cleanup(func() { ciLook = was }) }(ciLook)
	ciLook = 20 * time.Millisecond
	x := newStaticCheckLab(t)
	x.tools.points = pointsHere
	x.domain = domain
	hook := &hookRoutes{router: x.routes}
	x.router = hook
	c := withSSH(t, x.SiteManager, nil)
	x.SiteManager = c.SiteManager
	withAgent(t, &x.SiteManager)
	c.SiteManager = x.SiteManager
	l := &staticPushLab{x, nil, hook, x.setUp(t, domain, viteProject)}
	l.push = &pushLab{x.sourceLab, c, c.grant(t, l.s)}
	return l
}

func (l *staticPushLab) send(t *testing.T, files map[string]string) (CIResult, error) {
	t.Helper()
	data := zipFiles(t, files)
	r, err := l.ReceiveCI(t.Context(), l.push.g, l.push.request(data), bytes.NewReader(data))
	if err != nil {
		return CIResult{}, err
	}
	return r.Deploy(t.Context())
}

func finished(text string, more map[string]string) map[string]string {
	m := map[string]string{"index.html": `<script src="/assets/a.js"></script>` + text, "assets/a.js": text}
	maps.Copy(m, more)
	return m
}

// What the workflow sends is the finished site itself. It answers as the version
// before it.
func TestStaticCI(t *testing.T) {
	l := newStaticPushLab(t, "one.test")
	page := func() management.CIAccess {
		t.Helper()
		p := l.push.ci.page(t, l.now())
		want, ok := templates.Static{Domain: "one.test", Output: "dist"}.Workflow()
		if !ok || p.Kind != "files" || p.Reason != "" || p.WorkflowReason != "" || p.OutputFolder != "dist" || p.Workflow != want || p.WorkflowPath != templates.Path("one.test") ||
			len(p.Values) != 4 || len(p.Files) != 0 || len(p.Pack) != 0 || p.RunCommands || p.NoBackup != "" || p.Repository.Workflow == "" || p.Repository.Workflow == p.Workflow {
			t.Fatalf("%+v", p)
		}
		return p
	}
	page()
	out, err := l.send(t, finished("two", map[string]string{"about.html": "about", ".well-known/a": "a", ".env": "SECRET=1"}))
	must(t, err)
	s := l.now()
	if from := s.Active.Static; s.Revision != 2 || out.Revision != 2 || out.Job != s.Active.ID || out.Commit != strings.Repeat("c", 40) || out.SHA256 == "" || out.State != "local-active" ||
		from.Origin != "ci" || from.Revision != out.Commit || !from.SPA || from.Folder != "" || l.published(t, s, "assets/a.js") != "two" || l.published(t, s, ".well-known/a") != "a" {
		t.Fatalf("%+v %+v", out, s.Active)
	}
	// The version from CI has no public folder, so the page still names the one
	// from before it.
	if p := page(); p.Last == nil || p.Last.State != "done" || p.Last.KeyName != "github" {
		t.Fatalf("%+v", p.Last)
	}
	if now, err := l.CIStatus(l.push.g); err != nil || now.SHA256 != out.SHA256 || now.Commit != out.Commit {
		t.Fatalf("%+v %v", now, err)
	}
	// The choice in the settings stays, and only the two newest versions keep their
	// files.
	s = applyDeployment(t, l.SiteManager, s, "runtime", showing("about.html", false, ""))
	_, err = l.send(t, finished("three", map[string]string{"about.html": "three", "404.html": "gone"}))
	must(t, err)
	if s = l.now(); s.Revision != 4 || s.Active.Static.Index != "about.html" || s.Active.Static.SPA || l.published(t, s, "assets/a.js") != "three" {
		t.Fatalf("%+v", s.Active)
	}
	if got := l.versions(t, s); !slices.Equal(got, []string{"deploy ci .", "runtime ci .", "deploy ci .", "deploy zip dist gone"}) {
		t.Fatal(got)
	}
	// The dashboard and CI take turns.
	s = l.deploy(t, s, viteProject)
	if s.Revision != 5 || s.Active.Static.Origin != "zip" {
		t.Fatalf("%+v", s.Active)
	}
	page()
}

func TestStaticCIRefusals(t *testing.T) {
	l := newStaticPushLab(t, "one.test")
	for name, files := range map[string]map[string]string{
		"nothing":                 {},
		"no start page":           {"about.html": "about"},
		"an empty start page":     {"index.html": ""},
		"a folder too much":       {"dist/index.html": "two", "README.md": "x"},
		"a project":               viteProject,
		"a program":               finished("two", map[string]string{"api/send.php": "x"}),
		"a program under a dot":   finished("two", map[string]string{".well-known/x.cgi": "x"}),
		"a name that Caddy reads": finished("two", map[string]string{"x\n.html": "x"}),
	} {
		_, err := l.send(t, files)
		var got CIReason
		if !errors.As(err, &got) || got != CIArchiveRefused {
			t.Errorf("%s: %v", name, err)
		}
		if s := l.now(); s.Active != l.s.Active || s.Revision != 1 || s.Candidate.Open() {
			t.Fatalf("%s: %+v", name, s)
		}
	}
	files, err := l.ManagementFiles(t.Context(), l.s.ID)
	must(t, err)
	if len(files.Checks) == 0 || files.Checks[0].Refusal == nil || files.Checks[0].Reported != strings.Repeat("c", 40) {
		t.Fatalf("%+v", files.Checks)
	}
	// A program in another folder than the finished one is not sent at all, so CI
	// looks at everything.
	_, err = l.DeployCI(t.Context(), l.push.g, stageRepo+"@sha256:"+strings.Repeat("a", 64), 1)
	wantReason(t, err, CIWrongKind)

	labSQL(t, l.SiteManager, "UPDATE site_policies SET stopped=1 WHERE site_id='"+l.s.ID+"'")
	_, err = l.send(t, finished("two", nil))
	wantReason(t, err, CINeedsOperator)
	if p := l.push.ci.page(t, l.now()); p.Reason != management.CISiteStopped {
		t.Fatalf("%+v", p)
	}
	labSQL(t, l.SiteManager, "UPDATE site_policies SET stopped=0 WHERE site_id='"+l.s.ID+"'")

	// There are no commands whose switch somebody could turn on.
	if _, _, err = l.ManagementDeployment(t.Context(), l.s.ID, management.CICommandsOn, management.Selection{}); refusedAs(err) != "invalid" {
		t.Fatal(err)
	}
	if err = l.ManagementCIChange(t.Context(), l.s.ID, management.CICommandsOff, management.CIInput{}); refusedAs(err) != "invalid" {
		t.Fatal(err)
	}
	if _, err = l.send(t, finished("two", nil)); err != nil || l.now().Revision != 2 {
		t.Fatal(err, l.now())
	}
}

func TestStaticCIKeys(t *testing.T) {
	l := newStaticPushLab(t, "one.test")
	c := l.push.ci
	other := l.setUp(t, "two.test", finished("other", nil))
	g := c.grant(t, other)
	if _, err := l.ListedCI(l.s.ID, g.Actor); err == nil {
		t.Fatal("a key of another site")
	}
	mixed := l.push.g
	mixed.Actor = g.Actor
	data := zipFiles(t, finished("two", nil))
	if _, err := l.ReceiveCI(t.Context(), mixed, l.push.request(data), bytes.NewReader(data)); err == nil {
		t.Fatal("a key of another site")
	}
	list, err := l.ManagementCIKeys(t.Context())
	must(t, err)
	if len(list.Items) != 2 {
		t.Fatalf("%+v", list)
	}

	l.push.stopKey(t, l.push.g)
	if _, err = l.send(t, finished("two", nil)); !errors.Is(err, inventory.CIStoppedKey) || l.now().Revision != 1 {
		t.Fatal(err)
	}
	allow := management.Selection{CIKey: l.push.g.Actor}
	p, _, err := l.ManagementDeployment(t.Context(), l.s.ID, management.AllowCI, allow)
	must(t, err)
	if !slices.Equal(management.Requires(p), []string{"password"}) || p.CIKey == nil || p.CIKey.Name != "github" {
		t.Fatalf("%+v", p.CIKey)
	}
	applyDeployment(t, l.SiteManager, l.now(), management.AllowCI, allow)
	if _, err = l.send(t, finished("two", nil)); err != nil {
		t.Fatal(err)
	}

	// A proxy has nothing that CI could send.
	_, err = l.Create(site.Spec{Domain: "proxy.test", Type: "proxy", Health: "/"})
	must(t, err)
	proxy := c.site(t, "proxy.test")
	if p := c.page(t, proxy); p.Reason != "proxy" || p.Workflow != "" {
		t.Fatalf("%+v", p)
	}
	k := ciTestKey(t)
	c.refused(t, proxy, management.CIAddKey, management.CIInput{Name: "x", PublicKey: k.Line}, "invalid", "")
	if _, err = l.InstallCI(t.Context(), "proxy.test", k); !errors.Is(err, errContainerOnly) {
		t.Fatal(err)
	}
	// The first version is the owner's.
	_, err = l.Create(site.Spec{Domain: "new.test", Type: "static", Health: "/"})
	must(t, err)
	fresh := c.site(t, "new.test")
	if p := c.page(t, fresh); p.Reason != management.CINotOnline || p.Kind != "files" {
		t.Fatalf("%+v", p)
	}
	c.refused(t, fresh, management.CIAddKey, management.CIInput{Name: "x", PublicKey: k.Line}, management.CINotOnline, "")
}

// A key works while a site is private and stops when it goes online, until its
// owner allows it again.
func TestStaticCIPrivate(t *testing.T) {
	l := newStaticPushLab(t, previewName)
	if _, err := l.send(t, finished("two", nil)); err != nil {
		t.Fatal(err)
	}
	s := l.now()
	if s.Revision != 2 || !s.Private || l.published(t, s, "assets/a.js") != "two" {
		t.Fatalf("%+v", s)
	}
	if _, out := l.publish(t, s, publicName); out.State != agent.Success {
		t.Fatal(out)
	}
	l.domain = publicName
	s = l.now()
	if p := l.push.ci.page(t, s); len(p.Keys) != 1 || p.Keys[0].State != "stopped" || p.Keys[0].Reason != inventory.KeyWentOnline {
		t.Fatalf("%+v", p.Keys)
	}
	if _, err := l.send(t, finished("three", nil)); err == nil || l.now().Revision != s.Revision {
		t.Fatal(err)
	}
	applyDeployment(t, l.SiteManager, s, management.AllowCI, management.Selection{CIKey: l.push.g.Actor})
	g, err := l.ListedCI(s.ID, l.push.g.Actor)
	must(t, err)
	l.push.g = g
	if _, err = l.send(t, finished("three", nil)); err != nil || l.published(t, l.now(), "assets/a.js") != "three" {
		t.Fatal(err)
	}
}

// If the switch fails, the earlier version answers and the next push can come.
func TestStaticCIFailedSwitch(t *testing.T) {
	l := newStaticPushLab(t, "one.test")
	before := l.now()
	l.hook.installed = func() error { return errors.New("no reload") }
	_, err := l.send(t, finished("two", nil))
	wantReason(t, err, CIStartFailed)
	same := func() {
		t.Helper()
		if s := l.now(); s.Active != before.Active || s.Revision != 1 || s.Candidate.Open() || l.published(t, s, "assets/a.js") != "x" {
			t.Fatalf("%+v", s)
		}
	}
	same()
	// So it is for a key that somebody stops at the last moment.
	l.hook.installed = func() error { l.push.stopKey(t, l.push.g); return nil }
	if _, err = l.send(t, finished("two", nil)); err == nil {
		t.Fatal("a stopped key")
	}
	wantReason(t, ciCode(err), CIStopped)
	same()
	applyDeployment(t, l.SiteManager, l.now(), management.AllowCI, management.Selection{CIKey: l.push.g.Actor})
	if _, err = l.send(t, finished("two", nil)); err != nil || l.now().Revision != 2 {
		t.Fatal(err)
	}
}

// CI needs inventory 37, also for a version from the terminal, which it can
// follow afterwards.
func TestStaticCIAfterTheTerminal(t *testing.T) {
	old := newStaticLab(t, 36)
	old.register("old.test", false)
	s := old.online("old.test", DirectRelease{Input: old.folder(map[string]string{"index.html": "one"})})
	c := withSSH(t, old.SiteManager, nil)
	if p := c.page(t, s); p.Reason != management.CIUpgradeNeeded || !strings.Contains(p.UpgradeCommand, "--to=37") || p.Workflow != "" {
		t.Fatalf("%+v", p)
	}
	c.refused(t, s, management.CIAddKey, management.CIInput{Name: "x", PublicKey: ciTestKey(t).Line}, management.CIUpgradeNeeded, "")

	l := newStaticPushLab(t, "one.test")
	_, err := l.Create(site.Spec{Domain: "term.test", Type: "static", Health: "/"})
	must(t, err)
	made := &staticLab{T: t, SiteManager: l.SiteManager, routes: l.routes}
	s = made.online("term.test", DirectRelease{Input: made.folder(map[string]string{"web/index.html": "one"}), Folder: ptr("web")})
	l.domain, l.push.g = "term.test", l.push.ci.grant(t, s)
	if p := l.push.ci.page(t, s); p.OutputFolder != "web" || p.Workflow == "" {
		t.Fatalf("%+v", p)
	}
	if _, err = l.send(t, finished("two", nil)); err != nil || l.published(t, l.now(), "assets/a.js") != "two" {
		t.Fatal(err)
	}
}

// A push whose agent dies in the middle of the switch is either online or gone,
// and CI hears which.
func TestStaticCIKilled(t *testing.T) {
	l := newStaticPushLab(t, "one.test")
	files := l.zipped(t, l.s.ID, finished("two", nil))
	job := func() (agent.Job, agent.Request) {
		t.Helper()
		return pushedJob(t, l.SiteManager, l.push.g, inventory.CIFiles{Expected: 1, Revision: strings.Repeat("c", 40), SHA256: strings.Repeat("d", 64)}, files.ID)
	}
	j, r := job()
	l.hook.installed = func() error { panic("killed") }
	l.killed(t, j, r)
	l.push.stopKey(t, l.push.g)
	if out := l.Recover(j); out.State != agent.Failed {
		t.Fatal(out)
	}
	if s := l.now(); s.Active != l.s.Active || s.Candidate.Open() || l.published(t, s, "assets/a.js") != "x" {
		t.Fatalf("%+v", s)
	}
	if v := sentBy(t, l.SiteManager, j.ID); v.State != inventory.CIFilesFailed || v.Reason == "" {
		t.Fatalf("%+v", v)
	}
	applyDeployment(t, l.SiteManager, l.now(), management.AllowCI, management.Selection{CIKey: l.push.g.Actor})
	j, r = job()
	if out := l.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || l.now().Revision != 2 {
		t.Fatal(out)
	}
}
