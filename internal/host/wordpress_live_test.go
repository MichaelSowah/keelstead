// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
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

// fakeWordPress answers the scripts of wordpress_live.go. It keeps what they read
// and change, and calls hook before each of them.
type fakeWordPress struct {
	plugins []string
	theme   string
	more    []string // Themes of other sites of a network.
	calls   []string
	hook    func(script string) int
	renewed int
	// password is all that the script for a new one got to read.
	password string
	// env and args are those of the last script.
	env  site.Environment
	args []string
	// home is the address that the database calls its own.
	home string
}

func (w *fakeWordPress) run(args []string, env site.Environment, out io.Writer) (int, error) {
	name := map[string]string{readState: "read", writeState: "write", switchParts: "switch", settleVersion: "settle", setPassword: "password", moveAddress: "move"}[args[2]]
	w.env, w.args = env, args
	w.calls = append(w.calls, strings.TrimSpace(name+" "+strings.Join(args[4:], " ")))
	if w.hook != nil {
		if code := w.hook(name); code != 0 {
			return code, nil
		}
	}
	switch name {
	case "read":
		raw, _ := json.Marshal(partsState{Plugins: w.plugins, Stylesheet: w.theme, Template: w.theme, Themes: append([]string{w.theme}, w.more...)})
		fmt.Fprintf(out, "a notice of a plugin\n%s%s\n", stateMark, base64.StdEncoding.EncodeToString(raw))
	case "write":
		var s partsState
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(env.Input)))
		if err != nil || json.Unmarshal(raw, &s) != nil {
			return 1, nil
		}
		w.plugins, w.theme = s.Plugins, s.Stylesheet
	case "switch":
		for list := args[4:]; len(list) > 1; list = list[2:] {
			switch list[0] {
			case "off":
				w.plugins = slices.DeleteFunc(slices.Clone(w.plugins), func(p string) bool { return p == list[1] })
			case "on":
				w.plugins = append(slices.Clone(w.plugins), list[1])
			case "theme":
				w.theme = list[1]
			}
		}
	case "settle":
		w.renewed++
	case "password":
		w.password = string(env.Input)
	case "move":
		if w.home = args[5]; w.home == "" {
			for _, v := range env.Values {
				if own, ok := strings.CutPrefix(v, "APP_URL="); ok {
					w.home = own
				}
			}
		}
	default:
		return 99, nil
	}
	return 0, nil
}

// liveWordPress is a site whose pages answer with what status holds.
func liveWordPress(t *testing.T, mode string) (*sourceLab, *testutil.WordPress, site.Site, *atomic.Int32) {
	t.Helper()
	settle := partsSettle
	partsSettle = time.Millisecond
	t.Cleanup(func() { partsSettle = settle })
	x, w, s := wordpressSite(t, mode)
	status := &atomic.Int32{}
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := 200
		if r.URL.Path == "/" {
			code = int(status.Load())
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	x.docker.port = uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
	x.docker.wp = fakeWordPress{plugins: []string{"woocommerce", "hello.php"}, theme: "dawn"}
	return x, w, s, status
}

// filesOf has the files of the kept folders of plugins and themes, and their text.
func (x *sourceLab) filesOf(t *testing.T, s site.Site) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, folder := range partFolders {
		dir := x.keptPath(s, site.Folder{Path: folder, Kept: true})
		must(t, filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			raw, err := os.ReadFile(name)
			rel, _ := filepath.Rel(dir, name)
			out[folder+"/"+rel] = string(raw)
			return err
		}))
	}
	return out
}

func sameFiles(a, b map[string]string) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// noParts checks that a finished change leaves nothing for a repair.
func (x *sourceLab) noParts(t *testing.T, s site.Site) {
	t.Helper()
	list, err := os.ReadDir(filepath.Join(x.host.sites, s.ApplicationID, s.ID, partsFolder))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range list {
		if !strings.HasPrefix(e.Name(), away) {
			t.Error("left", e.Name())
		}
	}
}

// fourChanges updates, adds, uploads and removes in one go.
func fourChanges(t *testing.T, x *sourceLab, w *testutil.WordPress, s site.Site) management.Selection {
	t.Helper()
	w.Plugin("woocommerce", "11.5.0", map[string]string{"woocommerce.php": pluginFile("WooCommerce", "11.5.0")}, nil)
	w.Theme("dusk", "2.0", map[string]string{"style.css": "/*\nTheme Name: Dusk\nVersion: 2.0\n*/"}, nil)
	own := x.upload(t, testutil.PackageZip("own-plugin", map[string]string{"own.php": pluginFile("Our own", "0.1")}))
	c := x.checked(t, s.ID, wordpressChanges(partChange("plugin", "woocommerce", "update"), management.WordPressChange{Kind: "theme", ID: "dusk", Action: "add", Activate: true},
		management.WordPressChange{Kind: "plugin", Upload: own, Action: "add", Activate: true}, partChange("plugin", "hello.php", "remove")))
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	return management.Selection{Prepared: c.ID, Backup: true}
}

func (x *sourceLab) updateStages(t *testing.T, j agent.Job, in management.Selection, out agent.Result) string {
	t.Helper()
	list, next, _, err := x.ManagementUpdate(t.Context(), j.ID, in, out.State, out.Info)
	must(t, err)
	var text []string
	for _, v := range list {
		text = append(text, v.ID+"="+v.State)
	}
	if next != "" {
		text = append(text, next)
	}
	return strings.Join(text, " ")
}

func (x *sourceLab) rollBack(t *testing.T, s site.Site) site.Site {
	t.Helper()
	p, b, err := x.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !p.Eligible {
		t.Fatalf("%+v", p)
	}
	r := agent.Request{ID: uuid.NewString(), Operation: "rollback", Domain: s.Domain, ExpectedRevision: p.CurrentRevision, PlanDigest: p.Digest}
	j := agent.Job{ID: r.ID, Domain: s.Domain, Binding: b, Operation: "rollback", ExpectedRevision: p.CurrentRevision}
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	return x.made(t, s.ID)
}

func TestLiveParts(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	in := fourChanges(t, x, w, s)
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if p.Project == nil || p.Project.WordPress == nil || !p.Project.WordPress.Direct || len(management.Requires(p)) != 0 || p.Migrate {
		t.Fatalf("%+v", p)
	}
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Success || x.Recover(j) != out {
		t.Fatal(out)
	}
	now := x.made(t, s.ID)
	if now.Revision != s.Revision || now.Active != s.Active {
		t.Error("a new version for a change of plugins")
	}
	files := x.filesOf(t, s)
	if !strings.Contains(files["wp-content/plugins/woocommerce/woocommerce.php"], "11.5.0") || files["wp-content/themes/dusk/style.css"] == "" || files["wp-content/plugins/own-plugin/own.php"] == "" || files["wp-content/plugins/hello.php"] != "" || files["wp-content/plugins/keelstead.json"] != "" {
		t.Error(files)
	}
	if d := x.docker.wp; !slices.Equal(d.plugins, []string{"woocommerce", "own-plugin"}) || d.theme != "dusk" || !slices.Equal(d.calls, []string{"read", "switch off hello.php", "switch theme dusk on own-plugin"}) {
		t.Error(d.calls, d.plugins, d.theme)
	}
	if got := x.updateStages(t, j, in, out); got != "backup=done wordpress=done" {
		t.Error(got)
	}
	x.noParts(t, s)
	// The same files are not used a second time.
	if _, _, err = x.ManagementDeployment(t.Context(), s.ID, "update", in); err == nil {
		c := x.checked(t, s.ID, wordpressChanges(partChange("plugin", "own-plugin", "deactivate")))
		if c.State != "ready" {
			t.Error(c.Refusal)
		}
	}
}

func TestLivePartsTakenBack(t *testing.T) {
	x, w, s, status := liveWordPress(t, wordpress.Standard)
	before := x.filesOf(t, s)
	in := fourChanges(t, x, w, s)
	for name, v := range map[string]struct {
		arm  func(script string) int
		code string
	}{
		"broken page": {func(script string) int {
			if script == "switch" {
				status.Store(500)
			} else if script == "write" {
				status.Store(200)
			}
			return 0
		}, "wordpress_broken"},
		"plugin does not start": {func(script string) int {
			if script == "switch" && slices.Contains(x.docker.wp.calls, "switch theme dusk on own-plugin") {
				return 21
			}
			return 0
		}, "wordpress_command_failed"},
		"no answer about the state": {func(script string) int {
			if script == "read" {
				return 1
			}
			return 0
		}, "wordpress_command_failed"},
	} {
		x.docker.wp.hook, x.docker.wp.calls = v.arm, nil
		j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		if out.State != agent.Failed || out.Info != v.code || x.Recover(j) != out {
			t.Errorf("%s: %+v", name, out)
		}
		if got := x.filesOf(t, s); !sameFiles(got, before) {
			t.Errorf("%s: other files %v", name, got)
		}
		if d := x.docker.wp; !slices.Equal(d.plugins, []string{"woocommerce", "hello.php"}) || d.theme != "dawn" {
			t.Errorf("%s: %v %s", name, d.plugins, d.theme)
		}
		if got := x.updateStages(t, j, in, out); got != "backup=done wordpress=failed" {
			t.Errorf("%s: %s", name, got)
		}
		x.noParts(t, s)
	}
	// A page that had an error before says nothing about the change.
	x.docker.wp.hook = nil
	status.Store(500)
	applyDeployment(t, x.SiteManager, s, "update", in)
}

// The agent is killed right before and after each command.
func TestLivePartsKilled(t *testing.T) {
	for _, at := range []int{1, 2, 3} {
		for _, ran := range []bool{false, true} {
			t.Run(fmt.Sprint(at, ran), func(t *testing.T) {
				x, w, s, _ := liveWordPress(t, wordpress.Standard)
				before := x.filesOf(t, s)
				in := fourChanges(t, x, w, s)
				j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
				seen := 0
				x.docker.wp.hook = func(script string) int {
					if seen++; seen == at {
						if ran && script == "switch" {
							x.docker.wp.plugins, x.docker.wp.theme = []string{"changed"}, "dusk"
						}
						panic("killed")
					}
					return 0
				}
				func() {
					defer func() {
						if recover() != "killed" {
							t.Fatal("not killed")
						}
					}()
					x.Execute(t.Context(), j, r, func() bool { return true })
				}()
				if at == 3 && sameFiles(before, x.filesOf(t, s)) {
					t.Fatal("killed too early")
				}
				x.docker.wp.hook = nil
				out := x.Recover(j)
				if out.State != agent.Failed || x.Recover(j) != out {
					t.Fatal(out)
				}
				if got := x.filesOf(t, s); !sameFiles(got, before) {
					t.Error("other files", got)
				}
				if d := x.docker.wp; !slices.Equal(d.plugins, []string{"woocommerce", "hello.php"}) || d.theme != "dawn" {
					t.Error(d.plugins, d.theme)
				}
				x.noParts(t, s)
				x.docker.wp.calls = nil
				applyDeployment(t, x.SiteManager, s, "update", in)
			})
		}
	}
}

// A stop between two folders is the same as one after all of them.
func TestPartsBack(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	before := x.filesOf(t, s)
	in := fourChanges(t, x, w, s)
	_, r := x.treeOf(t, s, in.Prepared)
	changes, files := r.View.WordPress.Changes, x.preparedFiles(t, in.Prepared)
	for done := range len(changes) + 1 {
		p := &partsWork{m: x.SiteManager, site: s, id: uuid.NewString()}
		must(t, p.prepare(t.Context(), files, changes))
		if len(p.Moves) != 4 {
			t.Fatalf("%+v", p.Moves)
		}
		must(t, p.record())
		for _, v := range p.Moves[:done] {
			must(t, p.move(v))
		}
		if got := x.filesOf(t, s); sameFiles(got, before) != (done == 0) {
			t.Fatal(done, got)
		}
		if done == 4 {
			// The site makes a folder with the name of the removed plugin.
			must(t, os.WriteFile(filepath.Join(x.keptPath(s, site.Folder{Path: wordpress.PluginFolder, Kept: true}), "hello.php"), []byte("again"), 0600))
		}
		again := &partsWork{m: x.SiteManager, site: s, id: p.id, dir: p.dir}
		for range 2 {
			found, err := again.journal()
			must(t, errors.Join(err, again.restore(t.Context())))
			if !found {
				t.Fatal("no journal")
			}
		}
		must(t, again.clean())
		if got := x.filesOf(t, s); !sameFiles(got, before) {
			t.Error(done, got)
		}
	}
	x.noParts(t, s)
}

// Without the way back the queue waits for the operator, and the journal stays.
func TestLivePartsStuck(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	before := x.filesOf(t, s)
	x.docker.wp.hook = func(script string) int {
		if script == "switch" && len(x.docker.wp.calls) > 2 || script == "write" {
			return 1
		}
		return 0
	}
	j, r := reviewDeployment(t, x.SiteManager, s, "update", fourChanges(t, x, w, s))
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Review {
		t.Fatal(out)
	}
	x.docker.wp.hook = nil
	must(t, x.Reconcile(t.Context()))
	if d := x.docker.wp; !slices.Equal(d.plugins, []string{"woocommerce", "hello.php"}) || !sameFiles(before, x.filesOf(t, s)) {
		t.Error(d.plugins)
	}
	x.noParts(t, s)
}

func TestActiveThemeStays(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		x, _, s, _ := liveWordPress(t, mode)
		c := x.checked(t, s.ID, wordpressChanges(partChange("theme", "dawn", "remove")))
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		in := management.Selection{Prepared: c.ID, Backup: true}
		for _, other := range [][]string{nil, {"dawn"}} {
			if other != nil {
				x.docker.wp.theme, x.docker.wp.more = "dusk", other
			}
			j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
			if out := x.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "wordpress_theme_active"}) || x.Recover(j) != out {
				t.Fatal(mode, out)
			}
			attempts, err := x.BackupHistory()
			must(t, err)
			if slices.ContainsFunc(attempts, func(a Attempt) bool { return a.RequestID == j.ID }) {
				t.Error("a backup for nothing")
			}
		}
		x.docker.wp.more = nil
		applyDeployment(t, x.SiteManager, s, "update", in)
	}
}

func TestWordPressCoreUpdate(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		x, w, s, _ := liveWordPress(t, mode)
		w.Core("7.2.1", wordpressCore("7.2.1"))
		w.Language("7.2.1", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo again"})
		c := x.checked(t, s.ID, wordpressChanges(partChange("core", "", "update"), partChange("plugin", "hello.php", "deactivate")))
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		in := management.Selection{Prepared: c.ID, Backup: true}
		// The database refuses: the old version stays online.
		x.docker.wp.hook = func(script string) int { return map[string]int{"settle": 23}[script] }
		j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		if out.State != agent.Failed || out.Info != "wordpress_database_failed" || x.Recover(j) != out {
			t.Fatal(out)
		}
		if got := x.updateStages(t, j, in, out); got != "backup=done download=done test=done wordpress=failed switch=skipped deploy" && got != "backup=done download=done test=done wordpress=failed switch=skipped" {
			t.Error(got)
		}
		if now := x.made(t, s.ID); now.Active != s.Active || now.Candidate.Open() {
			t.Fatalf("%+v", now.Candidate)
		}
		x.docker.wp.hook, x.docker.wp.calls = nil, nil
		now := applyDeployment(t, x.SiteManager, s, "update", in)
		if now.Revision != s.Revision+1 || !strings.Contains(now.Active.Tree.WordPress, `"7.2.1"`) || now.WordPress.Mode != mode {
			t.Fatalf("%+v", now.Active.Tree)
		}
		if !slices.Equal(x.docker.wp.calls, []string{"settle", "read", "switch off hello.php"}) {
			t.Error(x.docker.wp.calls)
		}
		back := x.rollBack(t, now)
		if back.Active.Tree.Choice() != s.Active.Tree.Choice() || x.docker.wp.renewed != 2 {
			t.Error("rollback", back.Active.Tree.Choice(), x.docker.wp.renewed)
		}
	}
}

// A new WordPress together with plugins and themes of the mode standard: the new
// version goes online first, and then its files go into the folders of the site.
func TestWordPressCoreWithParts(t *testing.T) {
	for _, how := range []string{"", "broken page", "killed"} {
		t.Run(how, func(t *testing.T) {
			x, w, s, status := liveWordPress(t, wordpress.Standard)
			before := x.filesOf(t, s)
			w.Core("7.2.1", wordpressCore("7.2.1"))
			w.Language("7.2.1", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo again"})
			w.Plugin("woocommerce", "11.5.0", map[string]string{"woocommerce.php": pluginFile("WooCommerce", "11.5.0")}, nil)
			w.Theme("dusk", "2.0", map[string]string{"style.css": "/*\nTheme Name: Dusk\nVersion: 2.0\n*/"}, nil)
			own := x.upload(t, testutil.PackageZip("own-plugin", map[string]string{"own.php": pluginFile("Our own", "0.1")}))
			c := x.checked(t, s.ID, wordpressChanges(partChange("core", "", "update"), partChange("plugin", "woocommerce", "update"), partChange("theme", "dusk", "add"),
				management.WordPressChange{Kind: "plugin", Upload: own, Action: "add", Activate: true}, partChange("plugin", "hello.php", "remove")))
			if c.State != "ready" {
				t.Fatalf("%+v", c.Refusal)
			}
			j, r := reviewDeployment(t, x.SiteManager, s, "update", management.Selection{Prepared: c.ID, Backup: true})
			x.docker.wp.hook = func(script string) int {
				switch {
				case how == "broken page" && script == "switch":
					status.Store(500)
				case how == "broken page" && script == "write":
					status.Store(200)
				case how == "killed" && slices.Contains(x.docker.wp.calls, "switch on own-plugin"):
					panic("killed")
				}
				return 0
			}
			var out agent.Result
			func() {
				defer func() { _ = recover() }()
				out = x.Execute(t.Context(), j, r, func() bool { return true })
			}()
			x.docker.wp.hook = nil
			if how == "killed" {
				if sameFiles(x.filesOf(t, s), before) {
					t.Fatal("killed too early")
				}
				out = x.Recover(j)
			}
			// WordPress itself is new in every case.
			if now := x.made(t, s.ID); now.Revision != s.Revision+1 || !strings.Contains(now.Active.Tree.WordPress, `"7.2.1"`) {
				t.Fatalf("%+v %+v", out, now.Active.Tree)
			}
			x.noParts(t, s)
			files, d := x.filesOf(t, s), x.docker.wp
			if how != "" {
				if out.State == agent.Success || !sameFiles(files, before) || !slices.Equal(d.plugins, []string{"woocommerce", "hello.php"}) {
					t.Error(out, files, d.plugins)
				}
				return
			}
			if out.State != agent.Success || x.Recover(j) != out {
				t.Fatal(out)
			}
			if !strings.Contains(files["wp-content/plugins/woocommerce/woocommerce.php"], "11.5.0") || files["wp-content/themes/dusk/style.css"] == "" || files["wp-content/plugins/own-plugin/own.php"] == "" || files["wp-content/plugins/hello.php"] != "" {
				t.Error(files)
			}
			if !slices.Equal(d.plugins, []string{"woocommerce", "own-plugin"}) || !slices.Equal(d.calls, []string{"settle", "read", "switch off hello.php", "switch on own-plugin"}) {
				t.Error(d.plugins, d.calls)
			}
		})
	}
}

func TestWordPressCoreKilled(t *testing.T) {
	x, w, s, _ := liveWordPress(t, wordpress.Standard)
	w.Core("7.2.1", wordpressCore("7.2.1"))
	w.Language("7.2.1", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "Hallo again"})
	in := management.Selection{Prepared: x.checked(t, s.ID, wordpressChanges(partChange("core", "", "update"))).ID, Backup: true}
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	x.docker.wp.hook = func(string) int { panic("killed") }
	func() {
		defer func() { _ = recover() }()
		x.Execute(t.Context(), j, r, func() bool { return true })
	}()
	x.docker.wp.hook = nil
	if out := x.Recover(j); out.State != agent.Failed || out.Info != "wordpress_database_failed" || x.Recover(j) != out {
		t.Fatal(out)
	}
	if now := x.made(t, s.ID); now.Active != s.Active || now.Candidate.Open() {
		t.Fatalf("%+v", now.Candidate)
	}
	applyDeployment(t, x.SiteManager, s, "update", in)
}

func TestWordPressModes(t *testing.T) {
	x, _, s, _ := liveWordPress(t, wordpress.Standard)
	plugins := x.keptPath(s, site.Folder{Path: wordpress.PluginFolder, Kept: true})
	hand := filepath.Join(plugins, "by-hand", "by-hand.php")
	must(t, os.MkdirAll(filepath.Dir(hand), 0700))
	must(t, os.WriteFile(hand, []byte(pluginFile("By hand", "9")), 0600))
	to := func(mode string) management.Selection {
		c := x.checked(t, x.made(t, s.ID).ID, management.CheckInput{Source: management.SourceWordPress, Mode: mode})
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		return management.Selection{Prepared: c.ID, Backup: true}
	}
	in := to(wordpress.Managed)
	p, _, err := x.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if p.WordPressMode != wordpress.Managed || !slices.Equal(management.Requires(p), []string{"password"}) {
		t.Fatalf("%+v", p)
	}
	// Somebody updates a plugin in wp-admin after the copy was made.
	must(t, os.WriteFile(hand, []byte(pluginFile("By hand", "10")), 0600))
	j, r := reviewDeployment(t, x.SiteManager, s, "update", in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out.State != agent.Failed || out.Info != "wordpress_changed" || x.Recover(j).State != agent.Failed {
		t.Fatal(out)
	}
	if now := x.made(t, s.ID); now.WordPress.Mode != wordpress.Standard || now.Active != s.Active || now.Candidate.Open() {
		t.Fatalf("%+v", now)
	}
	managed := applyDeployment(t, x.SiteManager, s, "update", to(wordpress.Managed))
	if managed.WordPress.Mode != wordpress.Managed {
		t.Fatalf("%+v", managed.WordPress)
	}
	writable := func(s site.Site) (list []string) {
		contents, err := s.Active.SavedContents()
		must(t, err)
		for _, m := range contents.Mounts {
			if m.Writable && strings.HasPrefix(m.Target, "/app/") {
				list = append(list, strings.TrimPrefix(m.Target, "/app/wp-content/"))
			}
		}
		slices.Sort(list)
		return list
	}
	if got := writable(managed); !slices.Equal(got, []string{"cache", "uploads"}) {
		t.Error(got)
	}
	x.savedMode(t, s.ID, wordpress.Managed, 2)
	if _, err = os.Stat(hand); err != nil {
		t.Error("the old folders are gone", err)
	}
	// Back to the version before: its mode, its folders and its plugins.
	back := x.rollBack(t, managed)
	if raw, _ := os.ReadFile(hand); back.WordPress.Mode != wordpress.Standard || !strings.Contains(string(raw), "10") {
		t.Errorf("%+v %s", back.WordPress, raw)
	}
	x.savedMode(t, s.ID, wordpress.Standard, 7)

	managed = applyDeployment(t, x.SiteManager, back, "update", to(wordpress.Managed))
	must(t, os.WriteFile(hand, []byte("an old one"), 0600))
	standard := applyDeployment(t, x.SiteManager, managed, "update", to(wordpress.Standard))
	if raw, _ := os.ReadFile(hand); standard.WordPress.Mode != wordpress.Standard || !strings.Contains(string(raw), "Version: 10") {
		t.Errorf("%+v %s", standard.WordPress, raw)
	}
	if got := writable(standard); len(got) != 7 {
		t.Error(got)
	}
	x.savedMode(t, s.ID, wordpress.Standard, 7)
}

// savedMode compares the saved site with its version: the mode and the folders.
func (x *sourceLab) savedMode(t *testing.T, id, mode string, folders int) {
	t.Helper()
	s := x.made(t, id)
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		list, err := db.Folders(id)
		must(t, err)
		if got := inventory.ListedFolders(list); s.WordPress.Mode != mode || len(got) != folders {
			t.Errorf("%s: %+v %+v", mode, s.WordPress, got)
		}
		return nil
	}))
}

// Two changes that were prepared side by side cannot undo each other.
func TestSecondPreparedChange(t *testing.T) {
	for _, mode := range []string{wordpress.Standard, wordpress.Managed} {
		x, w, s, _ := liveWordPress(t, mode)
		first := fourChanges(t, x, w, s)
		c := x.checked(t, s.ID, wordpressChanges(partChange("plugin", "woocommerce", "remove")))
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		s = applyDeployment(t, x.SiteManager, s, "update", first)
		before := s.Active.Tree.Files
		var files map[string]string
		if mode == wordpress.Standard {
			files = x.filesOf(t, s)
		}
		code := map[string]string{wordpress.Standard: "wordpress_changed", wordpress.Managed: "prepared_changed"}[mode]
		x.refusedAction(t, s, "update", management.Selection{Prepared: c.ID, Backup: true}, code)
		if now := byID(t, x.SiteManager, s.ID); now.Active.Tree.Files != before || mode == wordpress.Standard && !sameFiles(files, x.filesOf(t, now)) {
			t.Error(mode, "changed after all")
		}
		// A newer ZIP of the same plugin replaces it.
		next := x.checked(t, s.ID, wordpressChanges(management.WordPressChange{Kind: "plugin", Upload: x.upload(t, testutil.PackageZip("own-plugin", map[string]string{"own.php": pluginFile("Our own", "0.2")})), Action: "add"}))
		if next.State != "ready" {
			t.Fatalf("%+v", next.Refusal)
		}
		s = applyDeployment(t, x.SiteManager, byID(t, x.SiteManager, s.ID), "update", management.Selection{Prepared: next.ID, Backup: true})
		if mode == wordpress.Standard && x.filesOf(t, s)["wp-content/plugins/own-plugin/own.php"] != pluginFile("Our own", "0.2") {
			t.Error("the ZIP did not replace it")
		}
	}
}
