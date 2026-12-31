// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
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
	"github.com/keelstead/keelstead/internal/testutil"
	"github.com/keelstead/keelstead/internal/wordpress"
)

const administratorPassword = "correct horse battery"

const wordpressDone = "register=done repository=done database=done variables=done wordpress=done check=done online=done schedule=done"

func (x *sourceLab) wordpressForm(t *testing.T, preset string, change func(*management.Setup)) *management.Setup {
	t.Helper()
	root := "."
	f := &management.Setup{Type: "php", Preset: preset, Access: "public", Domain: "shop.test", Port: 8080, Health: "/wp-login.php", Folder: &root, Memory: 512,
		Database: true, DatabaseEngine: site.MySQL, Daily: "02:00",
		WordPress: &management.SetupWordPress{Title: "Acme's shop", Administrator: "ama", Email: "ama@example.test", Password: administratorPassword, Mode: wordpress.Standard}}
	if change != nil {
		change(f)
	}
	c := x.checked(t, "", newWordPress(preset, f.WordPress.Language))
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	f.Prepared = c.ID
	return f
}

func wordpressSetupLab(t *testing.T) (*sourceLab, *testutil.WordPress) {
	t.Helper()
	x, w := wordpressLab(t)
	x.docker.runtime = mysqlRuntime
	x.tools.program = func() ([]byte, error) { return []byte("#!/usr/bin/env php\nwp"), nil }
	return x, w
}

func TestSetupWordPress(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	form := x.wordpressForm(t, management.WooCommerce, func(f *management.Setup) {
		f.WordPress.Language, f.WordPress.Network, f.Domain = "de_DE", true, "shop.example.com"
	})
	id := uuid.NewString()
	p, j, r := x.review(t, id, "setup", form)
	if shown, _ := json.Marshal(p); bytes.Contains(shown, []byte(administratorPassword)) {
		t.Fatal("the review shows the password")
	}
	if !slices.Contains(p.Supplied, wordpress.KeyVariable) || !slices.Contains(p.Supplied, "DB_SOCKET") || len(p.Writable) != 7 || p.Project.File != "WordPress 7.2" {
		t.Fatalf("%+v", p)
	}
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Success, Info: "complete"}) {
		t.Fatal(out)
	}
	if got, next := x.stages(t, j, out); got != wordpressDone || next != "" {
		t.Fatal(got, next)
	}
	s, err := x.recorded("shop.example.com")
	must(t, err)
	if s.WordPress != (site.WordPress{Mode: wordpress.Standard, Network: true, Updates: true, Administrator: "ama"}) || !s.Database.Tables || !s.Database.MySQL() {
		t.Fatalf("%+v %+v", s.WordPress, s.Database)
	}
	if got := s.Active.Tree; got.WordPress != `{"version":"7.2","mode":"standard","parts":[]}` || got.PHP != site.WordPressPHP().Encode() {
		t.Fatalf("%+v", got)
	}
	// The program got the password on its input and in no word of the command.
	if d := x.docker; string(d.command.Input) != administratorPassword+"\n" || slices.ContainsFunc(d.args, func(v string) bool { return strings.Contains(v, administratorPassword) }) ||
		slices.ContainsFunc(d.command.Values, func(v string) bool { return strings.Contains(v, administratorPassword) }) ||
		!slices.Equal(d.args[4:], []string{"https://shop.example.com", "Acme's shop", "ama", "ama@example.test", "de_DE", "1", "1"}) {
		t.Fatalf("%q", d.args)
	}
	if got := envValue(t, x.docker.env, "DB_USERNAME"); got != s.Database.Role(false) {
		t.Error("the site has another login", got)
	}
	contents, err := s.Active.SavedContents()
	must(t, err)
	for _, want := range []string{"KEELSTEAD_WORDPRESS=standard", "KEELSTEAD_WORDPRESS_NETWORK=1", "CADDY_SERVER_EXTRA_DIRECTIVES=import /keelstead/server/wordpress"} {
		if !slices.Contains(contents.Values, want) {
			t.Error("missing", want, contents.Values)
		}
	}
	for target, writable := range map[string]bool{"/keelstead/bin": false, "/keelstead/wp-cli": false, "/keelstead/cli": false, "/keelstead/tasks": false, "/keelstead/server": false, "/keelstead/php": false, "/keelstead/tmp": true, "/app": false,
		"/app/wp-content/plugins": true, "/app/wp-content/themes": true, "/app/wp-content/uploads": true, "/app/wp-content/languages": true, "/app/wp-content/upgrade": true} {
		if !slices.ContainsFunc(contents.Mounts, func(m site.Mount) bool { return m.Target == target && m.Writable == writable }) {
			t.Error("missing", target)
		}
	}
	// What came with WordPress is in the kept folder of the site.
	for _, m := range contents.Mounts {
		if m.Target == "/app/wp-content/plugins" {
			if _, err := os.Stat(filepath.Join(m.Source, "woocommerce/woocommerce.php")); err != nil {
				t.Error(err)
			}
		}
	}
	must(t, x.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		jobs, err := db.CronJobs(id)
		if len(jobs) != 1 || jobs[0].Text != "wp-tasks" || !jobs[0].Enabled || !jobs[0].Approved || jobs[0].Schedule != "*/5 * * * *" {
			t.Errorf("%+v", jobs)
		}
		return err
	}))
	x.nowhere(t, administratorPassword)
}

// nowhere looks for a secret in every file of the server.
func (x *sourceLab) nowhere(t *testing.T, secret string) {
	t.Helper()
	for _, root := range []string{filepath.Dir(x.host.data), x.host.sites} {
		err := filepath.WalkDir(root, func(name string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			if raw, err := os.ReadFile(name); err != nil {
				return err
			} else if bytes.Contains(raw, []byte(secret)) {
				t.Error("found in", name)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func TestSetupManagedWordPress(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	form := x.wordpressForm(t, management.WordPress, func(f *management.Setup) {
		f.WordPress.Mode, f.Access, f.Domain = wordpress.Managed, "private", "site-0a1b2c3d.localhost"
	})
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s, err := x.recorded("site-0a1b2c3d.localhost")
	must(t, err)
	info, err := wordpress.ReadContents(s.Active.Tree.WordPress)
	if err != nil || info.Mode != wordpress.Managed || len(info.Parts) != 2 || s.WordPress.Network {
		t.Fatal(info, err)
	}
	folders, err := s.Active.WritableFolders()
	if err != nil || len(folders) != 2 {
		t.Fatal(folders, err)
	}
	if got := x.docker.args[4]; got != site.PreviewURL(s.Domain) {
		t.Error(got)
	}
}

// An installation that fails is repeated with the same files and database. Only the
// password is asked for again.
func TestContinueWordPress(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	id := uuid.NewString()
	x.docker.migrated = func() error { return errors.New("no") }
	j, out := x.run(t, id, "setup", x.wordpressForm(t, management.WordPress, nil))
	if out != (agent.Result{State: agent.Failed, Info: "wordpress_install_failed"}) {
		t.Fatal(out)
	}
	if got, next := x.stages(t, j, out); next != "continue" || !strings.Contains(got, "wordpress=failed:wordpress_install_failed check=skipped") {
		t.Fatal(got, next)
	}
	key := x.made(t, id)
	x.docker.migrated = nil
	p, _, _ := x.review(t, id, "setup-continue", nil)
	if !p.MissingAdmin || len(p.Missing) != 0 || p.Migrate {
		t.Fatalf("%+v", p)
	}
	if _, out := x.run(t, id, "setup-continue", nil); out.State != agent.Failed {
		t.Fatal("installed without a password", out)
	}
	again := &management.Setup{WordPress: &management.SetupWordPress{Password: "another long password"}}
	if _, out = x.run(t, id, "setup-continue", again); out.State != agent.Success {
		t.Fatal(out)
	}
	s := x.made(t, id)
	if s.Revision != 1 || s.Database.ID != key.Database.ID || string(x.docker.command.Input) != "another long password\n" || x.docker.args[6] != "ama" {
		t.Fatalf("%+v", s)
	}
	x.nowhere(t, "another long password")
	x.nowhere(t, administratorPassword)
}

func TestWordPressForm(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	good := x.wordpressForm(t, management.WordPress, nil)
	good.Environment = uuid.NewString()
	if bad := good.Valid(); bad.Code != "" {
		t.Fatal(bad)
	}
	for name, v := range map[string]struct {
		change func(*management.Setup)
		field  string
	}{
		"short password":  {func(f *management.Setup) { f.WordPress.Password = "elevenchars" }, management.FieldPassword},
		"two lines":       {func(f *management.Setup) { f.WordPress.Password = "a long password\nand more" }, management.FieldPassword},
		"no title":        {func(f *management.Setup) { f.WordPress.Title = "" }, management.FieldTitle},
		"option as name":  {func(f *management.Setup) { f.WordPress.Administrator = "--user" }, management.FieldAdministrator},
		"number as name":  {func(f *management.Setup) { f.WordPress.Administrator = "1" }, management.FieldAdministrator},
		"no email":        {func(f *management.Setup) { f.WordPress.Email = "ama" }, management.FieldEmail},
		"option as email": {func(f *management.Setup) { f.WordPress.Email = "-ama@example.test" }, management.FieldEmail},
		"private network": {func(f *management.Setup) {
			f.WordPress.Network, f.Access, f.Domain = true, "private", "site-0a1b2c3d.localhost"
		}, ""},
		"network with a port": {func(f *management.Setup) { f.WordPress.Network = true }, "domain"},
		"mode of a project":   {func(f *management.Setup) { f.WordPress.Mode = wordpress.Project }, ""},
		"own folders":         {func(f *management.Setup) { f.Writable = []management.WritableFolder{} }, ""},
		"no database":         {func(f *management.Setup) { f.Database, f.DatabaseEngine = false, "" }, ""},
		"PostgreSQL":          {func(f *management.Setup) { f.DatabaseEngine = site.PostgreSQL }, "databaseEngine"},
		"another root":        {func(f *management.Setup) { public := "public"; f.Folder = &public }, ""},
		"form without preset": {func(f *management.Setup) { f.Preset = management.GenericPHP }, ""},
		"own key": {func(f *management.Setup) {
			f.Variables = []management.SetupVariable{{Name: "WORDPRESS_KEY", Value: "x"}}
		}, ""},
		"own database login": {func(f *management.Setup) { f.Variables = []management.SetupVariable{{Name: "DB_PASSWORD", Value: "x"}} }, ""},
		"another image":      {func(f *management.Setup) { f.Prepared, f.Image, f.Digest = "", stageRepo+":1", updateDigest }, "databaseEngine"},
	} {
		f, w := *good, *good.WordPress
		f.WordPress = &w
		v.change(&f)
		if bad := f.Valid(); bad.Code == "" || bad.Field != v.field {
			t.Error(name, bad)
		}
	}
	// The files must be those that the form shows.
	for name, change := range map[string]func(*management.Setup){
		"another preset":   func(f *management.Setup) { f.Preset = management.WooCommerce },
		"another language": func(f *management.Setup) { f.WordPress.Language = "de_DE" },
		"a project":        func(f *management.Setup) { f.WordPress = nil },
	} {
		f, w := *good, *good.WordPress
		f.WordPress = &w
		change(&f)
		if _, _, err := x.ManagementDeployment(t.Context(), f.Environment, "setup", management.Selection{Draft: uuid.NewString(), Setup: &f}); err == nil {
			t.Error(name)
		}
	}
}

func TestWordPressProject(t *testing.T) {
	x, _ := wordpressSetupLab(t)
	files := wordpressCore("7.1")
	files["wp-config.php"] = "<?php define('DB_NAME', getenv('DB_DATABASE'));\ndefine( \"DB_PASSWORD\", 'hunter2hunter2' ); $x = $_ENV['WP_KEY'];"
	files["wp-content/plugins/woocommerce/woocommerce.php"] = "<?php /* Plugin Name: WooCommerce */"
	c := x.checked(t, "", management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, files))})
	if d := c.Detected; d == nil || d.Preset != management.WooCommerce || d.Root != "." || d.Health != "/wp-login.php" || len(d.Writable) != 1 || d.Writable[0].Path != "wp-content/uploads" {
		t.Fatalf("%+v %+v", c.Refusal, c.Detected)
	}
	if c.Config == nil || !c.Config.HasPassword || !slices.Equal(c.Config.Reads, []string{"DB_DATABASE", "WP_KEY"}) {
		t.Fatalf("%+v", c.Config)
	}
	if shown, _ := json.Marshal(c); bytes.Contains(shown, []byte("hunter2")) {
		t.Fatal("a value left the server")
	}
	root := "."
	form := &management.Setup{Type: "php", Preset: management.WooCommerce, Access: "public", Domain: "shop.test", Port: 8080, Health: "/", Folder: &root, Memory: 512,
		Database: true, DatabaseEngine: site.MySQL, Prepared: c.ID, Writable: c.Detected.Writable}
	id := uuid.NewString()
	if _, out := x.run(t, id, "setup", form); out.State != agent.Success {
		t.Fatal(out)
	}
	s := x.made(t, id)
	if s.WordPress != (site.WordPress{Mode: wordpress.Project}) || !s.Database.Tables || !strings.HasPrefix(s.Active.Tree.WordPress, `{"version":"7.1","mode":"project","parts":[{`) {
		t.Fatalf("%+v %+v", s.WordPress, s.Active.Tree)
	}
	// Its own wp-config.php decides, so the site gets the program and no more.
	contents, err := s.Active.SavedContents()
	must(t, err)
	if slices.ContainsFunc(contents.Values, func(v string) bool {
		return strings.HasPrefix(v, "KEELSTEAD_WORDPRESS=") || strings.HasPrefix(v, "CADDY_")
	}) {
		t.Error(contents.Values)
	}
	// Later files must still have a WordPress.
	next := x.checked(t, id, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": "x", "wp-content/uploads/x": ""}))})
	if _, _, err = x.ManagementDeployment(t.Context(), id, "update", management.Selection{Draft: uuid.NewString(), Prepared: next.ID, Backup: true}); !errors.Is(err, agent.Refusal("wordpress_missing")) {
		t.Error(err)
	}
}
