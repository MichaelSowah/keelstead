// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

func ciTestKey(t *testing.T) sshkeys.Key {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	k, err := sshkeys.Parse(ssh.MarshalAuthorizedKey(key))
	must(t, err)
	return k
}

const ciRepo = "ghcr.io/team/shop"

func ciImage(digit string) string { return ciRepo + "@sha256:" + strings.Repeat(digit, 64) }

type ciTest struct {
	SiteManager
	engine *testDocker
	// file is root's file with keys, and hostKey the server's own key. Both are
	// throwaway files of this test.
	file, hostKey string
	config        string
	asked         func() error
}

func ciLab(t *testing.T, schema int) *ciTest {
	t.Helper()
	m, d := deploymentLabAt(t, schema)
	return withSSH(t, m, d)
}

// withSSH gives a server an SSH service with files of this test only.
func withSSH(t *testing.T, m SiteManager, d *testDocker) *ciTest {
	t.Helper()
	home := t.TempDir()
	must(t, os.Mkdir(home+"/.ssh", 0700))
	key := ciTestKey(t)
	must(t, os.WriteFile(home+"/host.pub", []byte(key.Line+" root@server\n"), 0644))
	c := &ciTest{engine: d, file: home + "/.ssh/authorized_keys", hostKey: key.Line}
	c.config = "port 2222\npermitrootlogin prohibit-password\npubkeyauthentication yes\nauthorizedkeyscommand none\nauthorizedkeysfile .ssh/authorized_keys\nhostkey " + home + "/host\n"
	c.asked = func() error { return nil }
	m.tools.ssh = func() sshkeys.Service {
		return sshkeys.Service{Home: home, UID: os.Geteuid(), Ask: func(context.Context, ...string) ([]byte, error) { return []byte(c.config), c.asked() }}
	}
	m.tools.address = func() string { return "203.0.113.5" }
	c.SiteManager = m
	return c
}

// online makes a site whose first version is online.
func (c *ciTest) online(t *testing.T, domain, mode string) site.Site {
	t.Helper()
	_, err := c.Create(site.Spec{Domain: domain, Type: "go", Health: "/", Port: 8080})
	must(t, err)
	must(t, c.Authorize(domain, ciRepo))
	v, err := c.Launch(t.Context(), domain, ciImage("a"), 0)
	must(t, err)
	must(t, c.Activate(t.Context(), domain, v.ID, mode, 0))
	return c.site(t, domain)
}

func (c *ciTest) site(t *testing.T, domain string) site.Site {
	t.Helper()
	s, err := c.recorded(domain)
	must(t, err)
	return s
}

func (c *ciTest) page(t *testing.T, s site.Site) management.CIAccess {
	t.Helper()
	p, err := c.ManagementCIAccess(t.Context(), s.ID)
	must(t, err)
	return p
}

func (c *ciTest) change(t *testing.T, s site.Site, action string, in management.CIInput) management.CIAccess {
	t.Helper()
	must(t, c.ManagementCIChange(t.Context(), s.ID, action, in))
	return c.page(t, s)
}

func (c *ciTest) refused(t *testing.T, s site.Site, action string, in management.CIInput, code, field string) {
	t.Helper()
	err := c.ManagementCIChange(t.Context(), s.ID, action, in)
	var got agent.Refusal
	if !errors.As(err, &got) || string(got) != code || site.RefusedField(err) != field {
		t.Helper()
		t.Fatalf("%s: %v, field %q", action, err, site.RefusedField(err))
	}
}

// install adds a key in the dashboard and runs root's command.
func (c *ciTest) install(t *testing.T, s site.Site, name string) sshkeys.Key {
	t.Helper()
	k := ciTestKey(t)
	c.change(t, s, management.CIAddKey, management.CIInput{Name: name, PublicKey: k.Line})
	_, err := c.InstallCI(t.Context(), s.Domain, k)
	must(t, err)
	return k
}

func (c *ciTest) deploy(t *testing.T, s site.Site, k sshkeys.Key, image string, revision int64) error {
	t.Helper()
	g, err := c.ListedCI(s.ID, k.Fingerprint)
	if err == nil {
		_, err = c.DeployCI(t.Context(), g, image, revision)
	}
	return err
}

func oldGrant(s site.Site, mode string, k sshkeys.Key) Grant {
	return Grant{Domain: s.Domain, SiteID: s.ID, Mode: mode, Actor: k.Fingerprint}
}

func oldLineOf(g Grant, k sshkeys.Key) string {
	return `restrict,command="/usr/local/bin/keelstead ci receive ` + g.Domain + " " + g.SiteID + " " + g.Mode + " " + g.Actor + `" ` + k.Line + "\n"
}

func (c *ciTest) appendLine(t *testing.T, line string) {
	t.Helper()
	data, err := os.ReadFile(c.file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	must(t, os.WriteFile(c.file, append(data, line...), 0600))
}

func keyState(p management.CIAccess, k sshkeys.Key) string {
	i := slices.IndexFunc(p.Keys, func(v management.CIKey) bool { return v.ID == k.Fingerprint })
	if i < 0 {
		return "none"
	}
	return strings.TrimSuffix(p.Keys[i].State+" "+p.Keys[i].Reason, " ")
}

func TestCIKeyLife(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := ciTestKey(t)
	if _, err := c.InstallCI(t.Context(), s.Domain, k); !errors.Is(err, inventory.CIKeyNotReady) {
		t.Fatal("installed a key that nobody made in the dashboard", err)
	}
	if _, err := os.Lstat(c.file); !os.IsNotExist(err) {
		t.Fatal("a refused key left a file", err)
	}
	add := management.CIInput{Name: "github", PublicKey: k.Line + " me@laptop"}
	p := c.change(t, s, management.CIAddKey, add)
	if len(p.Keys) != 1 || p.Keys[0].State != "waiting" || p.Keys[0].Name != "github" || p.Keys[0].Fingerprint != sshkeys.Display(k.Fingerprint) || p.Keys[0].EndsAt == "" ||
		p.Keys[0].Install != "keelstead ci install shop.test --key='"+k.Line+"'" || p.Keys[0].Remove != "" {
		t.Fatalf("%+v", p.Keys)
	}
	if p = c.change(t, s, management.CIAddKey, add); len(p.Keys) != 1 {
		t.Fatal("a repeated request made a second key")
	}
	if err := c.deploy(t, s, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal("a waiting key deployed", err)
	}
	_, err := c.InstallCI(t.Context(), s.Domain, k)
	must(t, err)
	line := sshkeys.Restricted(s.ID, k) + "\n"
	if string(read(t, c.file)) != line {
		t.Fatal(string(read(t, c.file)))
	}
	if _, err = c.InstallCI(t.Context(), s.Domain, k); err != nil || string(read(t, c.file)) != line {
		t.Fatal("not repeatable", err)
	}
	if p = c.page(t, s); keyState(p, k) != "active" || p.Keys[0].EndsAt != "" || p.Keys[0].Remove != "keelstead ci remove shop.test --key='"+sshkeys.Display(k.Fingerprint)+"'" || p.LastUse != "" {
		t.Fatalf("%+v", p.Keys)
	}
	must(t, c.deploy(t, s, k, ciImage("b"), 1))
	if s = c.site(t, s.Domain); s.Revision != 2 || s.Active.Image != ciImage("b") || s.Mode != "local" {
		t.Fatal(s)
	}
	if p = c.page(t, s); p.LastUse == "" || p.Keys[0].LastUse != p.LastUse {
		t.Fatalf("%+v", p)
	}

	// Stop works at once. The line stays in the file and opens nothing.
	if p = c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint}); keyState(p, k) != "stopped" {
		t.Fatal(p.Keys)
	}
	pulls := c.engine.pulls
	if err = c.deploy(t, s, k, ciImage("c"), 2); !errors.Is(err, inventory.CIStoppedKey) || c.engine.pulls != pulls || string(read(t, c.file)) != line {
		t.Fatal(err)
	}
	if _, err = c.InstallCI(t.Context(), s.Domain, k); err == nil || !strings.Contains(err.Error(), "allow it again in the dashboard") {
		t.Fatal(err)
	}
	s = applyDeployment(t, c.SiteManager, s, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
	must(t, c.deploy(t, s, k, ciImage("c"), 2))

	// Remove is for good, also when the line comes back by hand.
	if _, left, e := c.RemoveCI(t.Context(), s.Domain, k.Fingerprint); e != nil || left || len(read(t, c.file)) != 0 {
		t.Fatal(left, e)
	}
	c.appendLine(t, line)
	if err = c.deploy(t, s, k, ciImage("d"), 3); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	if p = c.page(t, s); len(p.Keys) != 0 || p.LastUse == "" {
		t.Fatalf("%+v", p)
	}
	if _, err = c.InstallCI(t.Context(), s.Domain, k); !errors.Is(err, inventory.CIKeyKnown) {
		t.Fatal(err)
	}
	c.refused(t, s, management.CIAddKey, add, "key_known", "")
	if _, _, err = c.ManagementDeployment(t.Context(), s.ID, management.AllowCI, management.Selection{CIKey: k.Fingerprint}); err == nil {
		t.Fatal("a removed key can come back")
	}
	history, err := c.CIHistory(s.Domain)
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
}

func TestCIPageValues(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	p := c.page(t, s)
	value := func(p management.CIAccess, name, kind string) string {
		t.Helper()
		for _, v := range p.Values {
			if v.Name == name && v.Kind == kind {
				return v.Value
			}
		}
		t.Fatal("no", kind, name)
		return ""
	}
	if p.Kind != "image" || p.Host != "203.0.113.5" || p.Port != 2222 || p.Reason != "" || p.SSH != "" || p.RunCommands || len(p.Keys) != 0 || len(p.Files) != 5 {
		t.Fatalf("%+v", p)
	}
	if value(p, "DEPLOY_HOST", "variable") != "203.0.113.5" || value(p, "DEPLOY_PORT", "variable") != "2222" || value(p, "IMAGE_REPOSITORY_SHOP_TEST", "variable") != ciRepo ||
		value(p, "DEPLOY_KEY", "secret") != "" || value(p, "DEPLOY_KNOWN_HOSTS", "secret") != "[203.0.113.5]:2222 "+c.hostKey {
		t.Fatalf("%+v", p.Values)
	}
	if p.WorkflowPath != ".github/workflows/keelstead-shop.test.yml" || !strings.Contains(p.Workflow, "|| 'go' }}") || !strings.Contains(p.Workflow, "shop.test") {
		t.Fatal(p.Workflow)
	}
	inRepository(t, p)
	if p.Environment != "shop.test" {
		t.Fatal(p.Environment)
	}
	p = c.change(t, s, management.CISetAddress, management.CIInput{Host: "Server.Example.", Port: 22})
	if p.Host != "server.example" || p.Port != 22 || value(p, "DEPLOY_KNOWN_HOSTS", "secret") != "server.example "+c.hostKey || value(p, "DEPLOY_PORT", "variable") != "22" {
		t.Fatalf("%+v", p.Values)
	}
	for _, bad := range []management.CIInput{{Host: "a b", Port: 22}, {Host: "x\n@cert-authority *", Port: 22}, {Host: "$(id)", Port: 22}, {Host: "-oProxyCommand=id", Port: 22}, {Host: "", Port: 22}, {Host: "server.example", Port: 0}, {Host: "server.example", Port: 65536}} {
		c.refused(t, s, management.CISetAddress, bad, "invalid", "host")
	}
	for _, name := range []string{"", "GitHub", "a b", "a'b", strings.Repeat("a", 33)} {
		c.refused(t, s, management.CIAddKey, management.CIInput{Name: name, PublicKey: ciTestKey(t).Line}, "invalid", "name")
	}
	for _, key := range []string{"", "x", "ssh-rsa AAAA", `command="id" ` + ciTestKey(t).Line, ciTestKey(t).Line + "\n" + ciTestKey(t).Line} {
		c.refused(t, s, management.CIAddKey, management.CIInput{Name: "x", PublicKey: key}, "invalid", "publicKey")
	}

	// What the SSH service cannot do is said, and the page still answers.
	good := c.config
	for from, want := range map[string]string{
		"permitrootlogin prohibit-password": "root_login", "authorizedkeyscommand none": "keys_program", "port 2222": "ssh_unavailable",
	} {
		word, _, _ := strings.Cut(from, " ")
		c.config = strings.Replace(good, from, word+map[string]string{"root_login": " no", "keys_program": " /usr/bin/other", "ssh_unavailable": " x"}[want], 1)
		if p = c.page(t, s); p.SSH != want || p.Host != "server.example" || p.Port != 22 {
			t.Fatal(from, p.SSH, p.Host)
		}
		k := ciTestKey(t)
		c.change(t, s, management.CIAddKey, management.CIInput{Name: "x", PublicKey: k.Line})
		if _, err := c.InstallCI(t.Context(), s.Domain, k); err == nil {
			t.Fatal("installed", from)
		}
		if _, err := os.Lstat(c.file); !os.IsNotExist(err) {
			t.Fatal("changed the file", from)
		}
		c.change(t, s, management.CIDiscardKey, management.CIInput{ID: k.Fingerprint})
		c.refused(t, s, management.CIDiscardKey, management.CIInput{ID: k.Fingerprint}, "key_missing", "")
	}
}

// inRepository checks the second form: the same values under names of this site,
// and a workflow that reads exactly these.
func inRepository(t *testing.T, p management.CIAccess) {
	t.Helper()
	r := p.Repository
	if r == nil || len(r.Values) != len(p.Values) || r.Workflow == "" || strings.Contains(r.Workflow, "\n    environment:") || !strings.Contains(p.Workflow, "\n    environment: ") || r.WorkflowPath != p.WorkflowPath {
		t.Fatalf("%+v", r)
	}
	for i, v := range r.Values {
		w := p.Values[i]
		kind := map[string]string{"variable": "vars.", "secret": "secrets."}[v.Kind]
		// The build has no environment, so its value is one of the repository.
		name := w.Name + "_" + strings.ToUpper(strings.ReplaceAll(p.Environment, ".", "_"))
		if strings.HasPrefix(w.Name, "IMAGE_REPOSITORY_") {
			name = w.Name
		}
		if v.Name != name || v.Kind != w.Kind || v.Value != w.Value || !strings.Contains(r.Workflow, kind+v.Name+" ") || !strings.Contains(p.Workflow, kind+w.Name+" ") {
			t.Error(v, w)
		}
	}
}

func TestCIPageReasons(t *testing.T) {
	c := ciLab(t, 34)
	add := management.CIInput{Name: "x", PublicKey: ciTestKey(t).Line}
	_, err := c.Create(site.Spec{Domain: "files.test", Type: "static", Health: "/"})
	must(t, err)
	if p := c.page(t, c.site(t, "files.test")); p.Reason != "upgrade_needed" || !strings.HasSuffix(p.UpgradeCommand, "--to=35") || p.Repository != nil || p.Workflow != "" || p.Keys == nil || p.Values == nil {
		t.Fatalf("%+v", p)
	}
	c.refused(t, c.site(t, "files.test"), management.CIAddKey, add, "upgrade_needed", "")
	_, err = c.Create(site.Spec{Domain: "proxy.test", Type: "proxy", Health: "/"})
	must(t, err)
	if p := c.page(t, c.site(t, "proxy.test")); p.Reason != "proxy" || p.UpgradeCommand != "" || p.Workflow != "" {
		t.Fatalf("%+v", p)
	}
	c.refused(t, c.site(t, "proxy.test"), management.CIAddKey, add, "invalid", "")
	_, err = c.Create(site.Spec{Domain: "new.test", Type: "go", Health: "/", Port: 8080})
	must(t, err)
	if p := c.page(t, c.site(t, "new.test")); p.Reason != "not_online" {
		t.Fatalf("%+v", p)
	}
	c.refused(t, c.site(t, "new.test"), management.CIAddKey, add, "not_online", "")
	s := c.online(t, "shop.test", "local")
	k := c.install(t, s, "github")
	must(t, c.Lifecycle(t.Context(), s.Domain, "stop", 1))
	if p := c.page(t, s); p.Reason != "site_stopped" || keyState(p, k) != "active" {
		t.Fatalf("%+v", p)
	}
	c.refused(t, s, management.CIAddKey, add, "site_stopped", "")
	c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
}

// A server that was not upgraded says so for the new parts only.
func TestCIBeforeUpgrade(t *testing.T) {
	c := ciLab(t, 32)
	s := c.online(t, "shop.test", "local")
	k := ciTestKey(t)
	c.appendLine(t, oldLineOf(oldGrant(s, "local", k), k))
	file := read(t, c.file)
	p := c.page(t, s)
	if p.Reason != "upgrade_needed" || !strings.HasPrefix(p.UpgradeCommand, "keelstead inventory upgrade --to=") || p.Workflow != "" || len(p.Keys) != 0 {
		t.Fatalf("%+v", p)
	}
	list, err := c.ManagementCIKeys(t.Context())
	if err != nil || list.UpgradeCommand != p.UpgradeCommand || list.Items == nil {
		t.Fatal(list, err)
	}
	for action, in := range map[string]management.CIInput{management.CIAddKey: {Name: "x", PublicKey: k.Line}, management.CIStopKey: {ID: k.Fingerprint}, management.CISetAddress: {Host: "a.example", Port: 22}, management.CICommandsOff: {}} {
		c.refused(t, s, action, in, "upgrade_needed", "")
	}
	for _, op := range []string{management.AllowCI, management.CICommandsOn} {
		_, _, err := c.ManagementDeployment(t.Context(), s.ID, op, management.Selection{CIKey: k.Fingerprint})
		var code agent.Refusal
		if !errors.As(err, &code) || code != "upgrade_needed" {
			t.Fatal(op, err)
		}
	}
	if _, err = c.InstallCI(t.Context(), s.Domain, k); err == nil || !strings.Contains(err.Error(), "inventory upgrade --to=") {
		t.Fatal(err)
	}
	if _, _, err = c.RemoveCI(t.Context(), s.Domain, k.Fingerprint); err == nil {
		t.Fatal("removed without a list")
	}
	if _, err = c.ListedCI(s.ID, k.Fingerprint); err == nil {
		t.Fatal("a new line works without a list")
	}
	if string(read(t, c.file)) != string(file) {
		t.Fatal("changed root's file")
	}
	if g, err := c.BindCI(s.Domain, "local", k.Fingerprint); err != nil || g != oldGrant(s, "local", k) {
		t.Fatal(g, err)
	}
	_, err = c.DeployCI(t.Context(), oldGrant(s, "local", k), ciImage("b"), 1)
	must(t, err)
}

// Today's lines give the same answers on an upgraded server, byte for byte.
func TestOldCILinesAnswerTheSame(t *testing.T) {
	ids := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`)
	talk := func(schema int) string {
		c := ciLab(t, schema)
		var out strings.Builder
		say := func(r CIResult, err error) {
			data, e := json.Marshal(r)
			must(t, e)
			out.WriteString(ids.ReplaceAllString(string(data), "ID"))
			if err != nil {
				out.WriteString(" " + ids.ReplaceAllString(err.Error(), "ID"))
			}
			out.WriteString("\n")
		}
		_, err := c.Create(site.Spec{Domain: "shop.test", Type: "go", Health: "/", Port: 8080})
		must(t, err)
		must(t, c.Authorize("shop.test", ciRepo))
		actor := strings.Repeat("e", 64)
		g, err := c.BindCI("shop.test", "local", actor)
		must(t, err)
		other := g
		other.Mode = "public"
		say(c.CIStatus(g))
		say(c.DeployCI(t.Context(), g, ciImage("a"), 1))
		say(c.DeployCI(t.Context(), g, "ghcr.io/other/shop@sha256:"+strings.Repeat("a", 64), 0))
		say(c.DeployCI(t.Context(), g, ciImage("a"), 0))
		say(c.DeployCI(t.Context(), g, ciImage("a"), 0))
		say(c.CIStatus(g))
		say(c.CIStatus(other))
		say(c.DeployCI(t.Context(), other, ciImage("b"), 1))
		c.engine.startErr = errors.New("no start")
		say(c.DeployCI(t.Context(), g, ciImage("b"), 1))
		c.engine.startErr = nil
		say(c.CIStatus(g))
		say(c.DeployCI(t.Context(), g, ciImage("b"), 1))
		// An actor that is no fingerprint was accepted too.
		odd := g
		odd.Actor = "actor"
		say(c.DeployCI(t.Context(), odd, ciImage("c"), 2))
		must(t, c.Lifecycle(t.Context(), "shop.test", "stop", 3))
		say(c.CIStatus(g))
		say(c.DeployCI(t.Context(), g, ciImage("d"), 3))
		history, err := c.CIHistory("shop.test")
		must(t, err)
		for i := range history {
			history[i].Started = ""
		}
		data, err := json.Marshal(history)
		must(t, err)
		out.WriteString(ids.ReplaceAllString(string(data), "ID"))
		return out.String()
	}
	before, after := talk(32), talk(34)
	if before != after || strings.Count(before, "local-active") < 3 {
		t.Fatalf("schema 32:\n%s\nschema 34:\n%s", before, after)
	}
}

// Old lines appear by themselves, and the list can stop them.
func TestOldCILinesInTheList(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	other := c.online(t, "other.test", "local")
	used, unused, removed, elsewhere := ciTestKey(t), ciTestKey(t), ciTestKey(t), ciTestKey(t)
	c.appendLine(t, "# my own key\nssh-rsa AAAA me@laptop\n")
	for _, k := range []sshkeys.Key{used, unused, removed} {
		c.appendLine(t, oldLineOf(oldGrant(s, "local", k), k))
	}
	c.appendLine(t, oldLineOf(oldGrant(other, "local", elsewhere), elsewhere))
	_, err := c.DeployCI(t.Context(), oldGrant(s, "local", used), ciImage("b"), 1)
	must(t, err)
	file := read(t, c.file)
	p := c.page(t, s)
	if len(p.Keys) != 3 || keyState(p, used) != "old" || keyState(p, unused) != "old" || p.LastUse == "" {
		t.Fatalf("%+v", p.Keys)
	}
	// The line of an old key is no line of a new one, even while the key works.
	if _, err = c.ListedCI(s.ID, used.Fingerprint); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	for _, k := range []sshkeys.Key{used, unused} {
		if p = c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint}); keyState(p, k) != "stopped" {
			t.Fatal(p.Keys)
		}
		g := oldGrant(s, "local", k)
		if _, err = c.DeployCI(t.Context(), g, ciImage("c"), 2); !errors.Is(err, inventory.CIStoppedKey) {
			t.Fatal(err)
		}
		if _, err = c.CIStatus(g); !errors.Is(err, inventory.CIStoppedKey) {
			t.Fatal(err)
		}
		if _, err = c.BindCI(s.Domain, "local", k.Fingerprint); !errors.Is(err, inventory.CIStoppedKey) {
			t.Fatal("a stopped key gets a new line", err)
		}
	}
	if string(read(t, c.file)) != string(file) {
		t.Fatal("the dashboard changed root's file")
	}
	if _, err = c.ListedCI(s.ID, removed.Fingerprint); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	s = applyDeployment(t, c.SiteManager, s, management.AllowCI, management.Selection{CIKey: used.Fingerprint})
	if p = c.page(t, s); keyState(p, used) != "old" {
		t.Fatal(p.Keys)
	}
	_, left, err := c.RemoveCI(t.Context(), s.Domain, removed.Fingerprint)
	if err != nil || left || strings.Contains(string(read(t, c.file)), removed.Line) || !strings.Contains(string(read(t, c.file)), "ssh-rsa AAAA me@laptop\n") {
		t.Fatal(left, err)
	}
	c.appendLine(t, oldLineOf(oldGrant(s, "local", removed), removed))
	if _, err = c.DeployCI(t.Context(), oldGrant(s, "local", removed), ciImage("c"), 2); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	if p = c.page(t, s); keyState(p, removed) != "none" {
		t.Fatal(p.Keys)
	}
	c.refused(t, s, management.CIStopKey, management.CIInput{ID: elsewhere.Fingerprint}, "key_missing", "")
	c.refused(t, s, management.CIStopKey, management.CIInput{ID: ciTestKey(t).Fingerprint}, "key_missing", "")
	list, err := c.ManagementCIKeys(t.Context())
	must(t, err)
	if len(list.Items) != 3 || list.Items[0].Domain != "other.test" || list.Items[0].EnvironmentID != other.ID || list.Items[0].State != "old" || list.Items[2].EnvironmentID != s.ID {
		t.Fatalf("%+v", list.Items)
	}
}

func TestCIKeyBelongsToOneSite(t *testing.T) {
	c := ciLab(t, 34)
	s, other := c.online(t, "shop.test", "local"), c.online(t, "other.test", "local")
	k := c.install(t, s, "github")
	c.refused(t, other, management.CIAddKey, management.CIInput{Name: "x", PublicKey: k.Line}, "key_known", "")
	if _, err := c.InstallCI(t.Context(), other.Domain, k); !errors.Is(err, inventory.CIKeyNotReady) {
		t.Fatal(err)
	}
	if err := c.deploy(t, other, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal("reached another site", err)
	}
	if _, err := c.BindCI(s.Domain, "local", k.Fingerprint); !errors.Is(err, inventory.CIKeyKnown) {
		t.Fatal("made an old line for a new key", err)
	}
	if _, err := c.BindCI(other.Domain, "local", k.Fingerprint); !errors.Is(err, inventory.CIKeyKnown) {
		t.Fatal("made an old line for the key of another site", err)
	}
	// An old line of one site says nothing about another.
	byHand := ciTestKey(t)
	c.appendLine(t, oldLineOf(oldGrant(other, "local", byHand), byHand))
	if _, _, err := c.RemoveCI(t.Context(), s.Domain, byHand.Fingerprint); !errors.Is(err, inventory.CIKeyMissing) {
		t.Fatal(err)
	}
	// A line for another repository or a wrong revision changes nothing either.
	for _, x := range []struct {
		image    string
		revision int64
	}{{"ghcr.io/other/shop@sha256:" + strings.Repeat("b", 64), 1}, {ciImage("b"), 0}, {ciRepo + ":latest", 1}} {
		if err := c.deploy(t, s, k, x.image, x.revision); err == nil {
			t.Fatal(x)
		}
	}
	// The key is already in the file for something else.
	taken := ciTestKey(t)
	c.appendLine(t, `from="10.0.0.0/8" `+taken.Line+" admin\n")
	c.change(t, s, management.CIAddKey, management.CIInput{Name: "taken", PublicKey: taken.Line})
	if _, err := c.InstallCI(t.Context(), s.Domain, taken); !errors.Is(err, sshkeys.KeyPresent) {
		t.Fatal(err)
	}
	if p := c.page(t, s); keyState(p, taken) != "waiting" {
		t.Fatal(p.Keys)
	}
	// Remove takes only Keelstead's own line and tells about the other one.
	c.appendLine(t, k.Line+" by hand\n")
	if _, left, err := c.RemoveCI(t.Context(), s.Domain, k.Fingerprint); err != nil || !left || !strings.Contains(string(read(t, c.file)), k.Line+" by hand") {
		t.Fatal(left, err)
	}
}

// A stop needs no turn in the queue of writers, and a deployment that already
// runs does not go online after it.
func TestCIStopsDuringADeployment(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := c.install(t, s, "github")
	var stopped time.Duration
	c.engine.cancel = func() {
		c.engine.cancel = nil
		start := time.Now()
		c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
		stopped = time.Since(start)
	}
	removes := c.engine.removes
	if err := c.deploy(t, s, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	if stopped == 0 || stopped > 3*time.Second || c.engine.removes == removes {
		t.Fatal(stopped, c.engine.removes)
	}
	s = c.site(t, s.Domain)
	if s.Revision != 1 || s.Active.Image != ciImage("a") || s.Candidate.Open() {
		t.Fatal(s)
	}
	// Nothing is left that blocks the next change.
	s = applyDeployment(t, c.SiteManager, s, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
	must(t, c.deploy(t, s, k, ciImage("b"), 1))

	// A held writer keeps out deployments, not a stop.
	gate, err := waitLock(t.Context(), c.host.data)
	must(t, err)
	defer gate.Close()
	if p := c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint}); keyState(p, k) != "stopped" {
		t.Fatal(p.Keys)
	}
	start := time.Now()
	if err = c.deploy(t, s, k, ciImage("c"), 2); !errors.Is(err, inventory.CIStoppedKey) || time.Since(start) > 2*time.Second {
		t.Fatal("a stopped key waits for its turn", err)
	}
}

// Every key of a private site stops in the same step in which visitors get it,
// also when the program is killed around that step.
func TestCIKeysWhenASiteGoesOnline(t *testing.T) {
	die := func() error { panic("killed") }
	for name, kill := range map[string]func(*hookRoutes){
		"done":      func(*hookRoutes) {},
		"installed": func(r *hookRoutes) { r.installed = die },
		"closing":   func(r *hookRoutes) { r.closing = die },
	} {
		t.Run(name, func(t *testing.T) {
			h, routes, s := privateSiteAt(t, 34, laravelForm())
			c := withSSH(t, h.SiteManager, h.docker.testDocker)
			h.tools = c.tools
			k, old, waiting := c.install(t, s, "github"), ciTestKey(t), ciTestKey(t)
			c.change(t, s, management.CIAddKey, management.CIInput{Name: "late", PublicKey: waiting.Line})
			c.appendLine(t, oldLineOf(oldGrant(s, "local", old), old))
			if p := c.page(t, s); keyState(p, k) != "active" || keyState(p, old) != "old" || p.Reason != "" {
				t.Fatalf("%+v", p)
			}
			kill(routes)
			j, r := reviewDeployment(t, h.SiteManager, s, "publish", management.Selection{Address: publicName})
			func() {
				defer func() {
					if e := recover(); e != nil && e != "killed" || (e == nil) != (name == "done") {
						t.Fatal(e)
					}
				}()
				h.Execute(t.Context(), j, r, func() bool { return true })
			}()
			*routes = hookRoutes{router: routes.router}
			// Whatever the inventory says at this moment decides about the key.
			var now site.Site
			must(t, h.deploymentRead(t.Context(), s.ID, func(_ *inventory.Store, found site.Site) error { now = found; return nil }))
			if state := keyState(c.page(t, now), k); now.Mode == "public" != (state == "stopped went_online") {
				t.Fatal("between both steps", now.Mode, state)
			}
			if name != "done" {
				must(t, h.Reconcile(t.Context()))
			}
			now = byID(t, h.SiteManager, s.ID)
			p := c.page(t, now)
			if now.Mode != "public" {
				if name != "installed" || keyState(p, k) != "active" {
					t.Fatal("not online", now.Mode, p.Keys)
				}
				return
			}
			if keyState(p, k) != "stopped went_online" || keyState(p, waiting) != "stopped went_online" || keyState(p, old) != "stopped address_changed" {
				t.Fatalf("%+v", p.Keys)
			}
			image := now.Repository + "@sha256:" + strings.Repeat("c", 64)
			if err := c.deploy(t, now, k, image, now.Revision); !errors.Is(err, inventory.CIStoppedKey) {
				t.Fatal(err)
			}
			for _, g := range []Grant{oldGrant(s, "local", old), oldGrant(now, "local", old)} {
				if _, err := c.DeployCI(t.Context(), g, image, now.Revision); err == nil {
					t.Fatal("an old private line reached visitors")
				}
			}
			var code agent.Refusal
			if _, _, err := c.ManagementDeployment(t.Context(), s.ID, management.AllowCI, management.Selection{CIKey: old.Fingerprint}); !errors.As(err, &code) || code != "address_changed" {
				t.Fatal(err)
			}
			plan, _, err := c.ManagementDeployment(t.Context(), s.ID, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
			if err != nil || plan.CIKey == nil || plan.CIKey.Reason != "went_online" || plan.CIKey.Name != "github" || plan.CIKey.Waits || plan.Visibility != "public" || !slices.Equal(management.Requires(plan), []string{"password"}) {
				t.Fatalf("%+v %v", plan.CIKey, err)
			}
			now = applyDeployment(t, c.SiteManager, now, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
			if g, err := c.ListedCI(s.ID, k.Fingerprint); err != nil || g.Domain != publicName || g.Mode != "public" {
				t.Fatal(g, err)
			}
			if p = c.page(t, now); keyState(p, k) != "active" || keyState(p, waiting) != "stopped went_online" {
				t.Fatal(p.Keys)
			}
		})
	}
}

// A new key names no address, so it survives a new main domain. An old one does.
func TestCIKeysAfterANewMainName(t *testing.T) {
	h, lab, s := moveLabAt(t, 34)
	c := withSSH(t, h.SiteManager, h.docker.testDocker)
	k, old := c.install(t, s, "github"), ciTestKey(t)
	c.appendLine(t, oldLineOf(oldGrant(s, s.Mode, old), old))
	if _, err := c.CIStatus(oldGrant(s, s.Mode, old)); err != nil {
		t.Fatal(err)
	}
	s = lab.done(t, h.SiteManager, s, management.ChangeMainName, named("", newMain))
	if p := c.page(t, s); keyState(p, k) != "active" || keyState(p, old) != "stopped address_changed" || !strings.Contains(p.Workflow, newMain) {
		t.Fatalf("%+v", p.Keys)
	}
	g, err := c.ListedCI(s.ID, k.Fingerprint)
	if err != nil || g.Domain != newMain {
		t.Fatal(g, err)
	}
	if r, err := c.CIStatus(g); err != nil || r.Revision != s.Revision {
		t.Fatal(r, err)
	}
}

func TestCICommandsSwitch(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	plan, _, err := c.ManagementDeployment(t.Context(), s.ID, management.CICommandsOn, management.Selection{})
	if err != nil || !slices.Equal(management.Requires(plan), []string{"password"}) {
		t.Fatal(plan, err)
	}
	applyDeployment(t, c.SiteManager, s, management.CICommandsOn, management.Selection{})
	if !c.page(t, s).RunCommands {
		t.Fatal("still off")
	}
	if c.change(t, s, management.CICommandsOff, management.CIInput{}).RunCommands {
		t.Fatal("still on")
	}
}

// Two changes of the same moment both arrive.
func TestCIChangesAtOnce(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	done := make(chan error, inventory.MaxWaitingKeys)
	for i := range inventory.MaxWaitingKeys {
		in := management.CIInput{Name: "key-" + string(rune('a'+i)), PublicKey: ciTestKey(t).Line}
		go func() {
			done <- c.ManagementCIChange(t.Context(), s.ID, management.CIAddKey, in)
		}()
	}
	for range inventory.MaxWaitingKeys {
		must(t, <-done)
	}
	if p := c.page(t, s); len(p.Keys) != inventory.MaxWaitingKeys {
		t.Fatal(p.Keys)
	}
	c.refused(t, s, management.CIAddKey, management.CIInput{Name: "more", PublicKey: ciTestKey(t).Line}, "too_many_waiting", "")
	if _, err := os.Lstat(filepath.Join(c.host.data, "inventory.db-journal")); err == nil {
		t.Fatal("left a journal")
	}
}

// A long deployment holds the server. Stop does not wait for it, and a stopped
// key does not wait for its turn either.
func TestStopDoesNotWait(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := c.install(t, s, "github")
	g, err := c.ListedCI(s.ID, k.Fingerprint)
	must(t, err)
	held, err := lock(c.host.data)
	must(t, err)
	defer held.Close()
	start := time.Now()
	if p := c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint}); keyState(p, k) != "stopped" {
		t.Fatal(p.Keys)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err = c.DeployCI(ctx, g, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) || time.Since(start) > 3*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

// An old line names the visibility. One that no longer fits is dead, unless
// the key has a second line that does.
func TestOldCILineForAnotherVisibility(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := ciTestKey(t)
	c.appendLine(t, oldLineOf(oldGrant(s, "public", k), k))
	if p := c.page(t, s); keyState(p, k) != "stopped address_changed" {
		t.Fatal(p.Keys)
	}
	c.appendLine(t, oldLineOf(oldGrant(s, "local", k), k))
	if p := c.page(t, s); keyState(p, k) != "old" {
		t.Fatal(p.Keys)
	}
}

// A password counts for the one stopped key that the review showed.
func TestAllowCIReview(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	a, b := c.install(t, s, "one"), c.install(t, s, "two")
	refused := func(id string, in management.Selection, want string) {
		t.Helper()
		_, _, err := c.ManagementDeployment(t.Context(), id, management.AllowCI, in)
		var code agent.Refusal
		if !errors.As(err, &code) || string(code) != want {
			t.Fatal(err, want)
		}
	}
	refused(s.ID, management.Selection{CIKey: a.Fingerprint}, "key_missing")
	refused(s.ID, management.Selection{CIKey: ciTestKey(t).Fingerprint}, "key_missing")
	plan := func(k sshkeys.Key) management.DeploymentPlan {
		t.Helper()
		c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
		p, _, err := c.ManagementDeployment(t.Context(), s.ID, management.AllowCI, management.Selection{CIKey: k.Fingerprint})
		must(t, err)
		return p
	}
	if one, two := plan(a), plan(b); one.Plan == two.Plan || one.CIKey.Name != "one" || two.CIKey.Name != "two" {
		t.Fatalf("%+v %+v", one, two)
	}
	files, err := c.Create(site.Spec{Domain: "files.test", Type: "static", Health: "/"})
	must(t, err)
	for _, op := range []string{management.AllowCI, management.CICommandsOn} {
		if _, _, err = c.ManagementDeployment(t.Context(), files.ID, op, management.Selection{CIKey: a.Fingerprint}); err == nil {
			t.Fatal(op, "on a static site")
		}
	}
}

// A site with ten active keys gets no other one, and no line that opens nothing.
func TestInstallCIWithoutRoom(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	for i := range inventory.MaxActiveKeys {
		c.install(t, s, "key-"+string(rune('a'+i)))
	}
	k, file := ciTestKey(t), read(t, c.file)
	c.change(t, s, management.CIAddKey, management.CIInput{Name: "more", PublicKey: k.Line})
	if _, err := c.InstallCI(t.Context(), s.Domain, k); !errors.Is(err, inventory.CITooActive) || string(read(t, c.file)) != string(file) {
		t.Fatal(err)
	}
}

// What root does in the terminal is in the log of the dashboard, too.
func TestTerminalKeysInTheLog(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	_, stop := labAgent(t, c.SiteManager)
	stop()
	k := c.install(t, s, "github")
	_, _, err := c.RemoveCI(t.Context(), s.Domain, k.Fingerprint)
	must(t, err)
	a, err := agent.OpenAdmin(filepath.Join(c.host.data, "queue.db"))
	must(t, err)
	defer a.Close()
	var log strings.Builder
	must(t, a.Export(t.Context(), &log))
	for _, event := range []string{"ci.install", "ci.remove"} {
		if strings.Count(log.String(), event) != 1 || strings.Contains(log.String(), k.Line) {
			t.Fatal(event, log.String())
		}
	}
	if strings.Count(log.String(), sshkeys.Display(k.Fingerprint)) != 2 {
		t.Fatal(log.String())
	}
}

// A key that cannot be logged is not installed. It is removed all the same.
func TestTerminalKeysWithoutALog(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	_, stop := labAgent(t, c.SiteManager)
	stop()
	there := c.install(t, s, "github")
	path := filepath.Join(c.host.data, "queue.db")
	db, err := sql.Open("sqlite", "file:"+path)
	must(t, err)
	_, err = db.Exec("CREATE TRIGGER full BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'disk full'); END")
	must(t, errors.Join(err, db.Close()))
	k := ciTestKey(t)
	c.change(t, s, management.CIAddKey, management.CIInput{Name: "new", PublicKey: k.Line})
	if _, err = c.InstallCI(t.Context(), s.Domain, k); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatal(err)
	}
	if keyState(c.page(t, s), k) != "waiting" || strings.Contains(string(read(t, c.file)), k.Line) {
		t.Fatal("installed without a log")
	}
	if _, _, err = c.RemoveCI(t.Context(), s.Domain, there.Fingerprint); err != nil || strings.Contains(string(read(t, c.file)), there.Line) {
		t.Fatal(err)
	}
	// A server whose agent never ran has no log yet.
	must(t, os.Remove(path))
	_, err = c.InstallCI(t.Context(), s.Domain, k)
	must(t, err)
}

func TestPublicIPv4(t *testing.T) {
	for address, want := range map[string]bool{"8.8.8.8": true, "10.1.2.3": false, "192.168.1.1": false, "172.17.0.1": false, "100.64.0.9": false, "127.0.0.1": false, "169.254.1.1": false, "2001:db8::1": false, "2606:4700::1": false} {
		if publicIPv4(netip.MustParseAddr(address)) != want {
			t.Error(address)
		}
	}
}

// Settings that refuse a new key hide no old line, and none is out of reach.
func TestOldCILineWhenSSHRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		change [2]string
		ask    error
		want   string
	}{
		"program":   {change: [2]string{"authorizedkeyscommand none", "authorizedkeyscommand /usr/bin/x"}, want: "keys_program"},
		"login":     {change: [2]string{"prohibit-password", "no"}, want: "root_login"},
		"file":      {change: [2]string{"authorizedkeysfile ", "authorizedkeysfile %x/keys "}, want: "keys_file"},
		"variables": {change: [2]string{"port 2222", "port 2222\nacceptenv *"}, want: "accept_env"},
		"no answer": {ask: errors.New("sshd is gone"), want: "ssh_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			l := ciLab(t, 34)
			s := l.online(t, "shop.test", "local")
			mine, stop, remove := l.install(t, s, "github"), ciTestKey(t), ciTestKey(t)
			l.appendLine(t, oldLineOf(oldGrant(s, "local", stop), stop))
			l.appendLine(t, oldLineOf(oldGrant(s, "local", remove), remove))
			l.config = strings.Replace(l.config, c.change[0], c.change[1], 1)
			l.asked = func() error { return c.ask }
			p := l.page(t, s)
			if p.SSH != c.want || keyState(p, mine) != "active" || keyState(p, stop) != "old" || keyState(p, remove) != "old" {
				t.Fatalf("%q %+v", p.SSH, p.Keys)
			}
			if list, err := l.ManagementCIKeys(t.Context()); err != nil || len(list.Items) != 3 || list.SSH != c.want {
				t.Fatalf("%v %+v", err, list)
			}
			if p = l.change(t, s, management.CIStopKey, management.CIInput{ID: stop.Fingerprint}); keyState(p, stop) != "stopped" {
				t.Fatal(p.Keys)
			}
			if _, err := l.DeployCI(t.Context(), oldGrant(s, "local", stop), ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
				t.Fatal(err)
			}
			_, _, _ = l.RemoveCI(t.Context(), s.Domain, remove.Fingerprint)
			if _, err := l.DeployCI(t.Context(), oldGrant(s, "local", remove), ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) || strings.Contains(string(read(t, l.file)), remove.Line) {
				t.Fatal(err)
			}
			// The keys that are there keep working.
			must(t, l.deploy(t, s, mine, ciImage("b"), 1))
		})
	}
}

// A file that cannot be read may have the line, so Stop blocks the key anyway.
func TestStopWithAnUnreadableFile(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := ciTestKey(t)
	c.appendLine(t, oldLineOf(oldGrant(s, "local", k), k))
	c.appendLine(t, "#"+strings.Repeat("x", 1<<20)+"\n")
	c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
	if _, err := c.DeployCI(t.Context(), oldGrant(s, "local", k), ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
}

// Stop first closes the way in, and asks the SSH service only about a key that
// the list does not know.
func TestStopComesBeforeSSH(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := c.install(t, s, "github")
	c.asked = func() error {
		if err := c.deploy(t, s, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
			t.Error("asked before the stop", err)
		}
		return nil
	}
	c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
}

// ci remove takes out a line whatever the list says, and says what it could not
// do.
func TestRemoveAlwaysTakesTheLine(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	gone := func(k sshkeys.Key) bool { return !strings.Contains(string(read(t, c.file)), k.Line) }
	// An installation was cut off after the line, and the key ended.
	half := ciTestKey(t)
	c.appendLine(t, sshkeys.Restricted(s.ID, half)+"\n")
	if _, _, err := c.RemoveCI(t.Context(), s.Domain, half.Fingerprint); err != nil || !gone(half) {
		t.Fatal(err)
	}
	c.refused(t, s, management.CIAddKey, management.CIInput{Name: "again", PublicKey: half.Line}, "key_known", "")

	// The list cannot be written.
	k := c.install(t, s, "github")
	db, err := sql.Open("sqlite", "file:"+c.host.database()+"?_txlock=immediate")
	must(t, err)
	defer db.Close()
	tx, err := db.Begin()
	must(t, err)
	_, left, err := c.RemoveCI(t.Context(), s.Domain, k.Fingerprint)
	if err == nil || left || !gone(k) || !strings.Contains(err.Error(), "its line is out of root's file") {
		t.Fatal(left, err)
	}
	must(t, tx.Rollback())
	if _, _, err = c.RemoveCI(t.Context(), s.Domain, k.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err = c.deploy(t, s, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) {
		t.Fatal(err)
	}
	if _, _, err = c.RemoveCI(t.Context(), s.Domain, ciTestKey(t).Fingerprint); !errors.Is(err, inventory.CIKeyMissing) {
		t.Fatal(err)
	}
}

// The entry of an old key without a line is not shown as an installed one. If a
// file cannot be read, nobody knows.
func TestOldCIKeyWithoutALine(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := ciTestKey(t)
	_, err := c.DeployCI(t.Context(), oldGrant(s, "local", k), ciImage("b"), 1)
	must(t, err)
	if p := c.page(t, s); keyState(p, k) != "old no_line" {
		t.Fatal(p.Keys)
	}
	c.asked = func() error { return errors.New("no answer") }
	if p := c.page(t, s); keyState(p, k) != "old" {
		t.Fatal(p.Keys)
	}
	c.asked = func() error { return nil }
	c.appendLine(t, oldLineOf(oldGrant(s, "local", k), k))
	if p := c.page(t, s); keyState(p, k) != "old" {
		t.Fatal(p.Keys)
	}
}

// A stop that is confirmed while visitors are being switched takes the version
// back. Whoever is told "stopped" can rely on it.
func TestCIStopsDuringTheSwitch(t *testing.T) {
	for _, how := range []string{management.CIStopKey, "remove"} {
		t.Run(how, func(t *testing.T) {
			c := ciLab(t, 34)
			s := c.online(t, "shop.test", "local")
			k := c.install(t, s, "github")
			routes := &hookRoutes{router: c.router}
			c.router = routes
			before := c.engine.removes
			var stopped bool
			routes.installed = func() error {
				if how == "remove" {
					_, _, err := c.RemoveCI(t.Context(), s.Domain, k.Fingerprint)
					must(t, err)
				} else if p := c.change(t, s, how, management.CIInput{ID: k.Fingerprint}); keyState(p, k) != "stopped" {
					t.Error(p.Keys)
				}
				stopped = true
				return nil
			}
			inner := routes.router.(*testRoutes)
			was := inner.file
			if err := c.deploy(t, s, k, ciImage("b"), 1); !stopped || !errors.Is(err, inventory.CIStoppedKey) || strings.Contains(err.Error(), "uncertain") {
				t.Fatal(stopped, err)
			}
			now := c.site(t, s.Domain)
			if now.Revision != 1 || now.Active.Image != ciImage("a") || now.Candidate.Open() || !equal(inner.file, was) || c.engine.removes == before {
				t.Fatalf("%+v", now)
			}
			// Nothing waits for a repair: the site can be changed again at once.
			other := c.install(t, s, "other")
			must(t, c.deploy(t, s, other, ciImage("c"), 1))
			if now = c.site(t, s.Domain); now.Revision != 2 || now.Active.Image != ciImage("c") {
				t.Fatal(now)
			}
		})
	}
}

// The way back can fail too. Then the version stays for the repair.
func TestCIStopWithAFailedWayBack(t *testing.T) {
	c := ciLab(t, 34)
	s := c.online(t, "shop.test", "local")
	k := c.install(t, s, "github")
	inner := c.router.(*testRoutes)
	routes := &hookRoutes{router: inner}
	c.router = routes
	was := inner.file
	routes.installed = func() error {
		c.change(t, s, management.CIStopKey, management.CIInput{ID: k.Fingerprint})
		inner.failRestore = true
		return nil
	}
	before := c.engine.removes
	if err := c.deploy(t, s, k, ciImage("b"), 1); !errors.Is(err, inventory.CIStoppedKey) || !strings.Contains(err.Error(), "site reconcile") {
		t.Fatal(err)
	}
	// Visitors may still reach the new version, so it goes on running.
	if now := c.site(t, s.Domain); !now.Candidate.Open() || c.engine.removes != before {
		t.Fatalf("%+v", now.Candidate)
	}
	inner.failRestore = false
	must(t, c.Reconcile(t.Context()))
	if now := c.site(t, s.Domain); now.Revision != 1 || now.Active.Image != ciImage("a") || !equal(inner.file, was) {
		t.Fatalf("%+v", now)
	}
}
