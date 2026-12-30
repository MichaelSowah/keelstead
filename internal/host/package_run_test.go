// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// fakeComposer does what a container would do, through its mounted folders.
type fakeComposer struct {
	candidateEngine
	t      *testing.T
	runs   []engine.PackageRun
	sweeps int
	down   int // So many sweeps fail.
	answer string
	run    func(run engine.PackageRun, app string) engine.PackageResult
	list   func(run engine.PackageRun, kept string) engine.PackageResult
	pull   func(context.Context) error
	wait   func(context.Context, engine.PackageRun)
}

func (f *fakeComposer) Close() error { return nil }
func (f *fakeComposer) UsedFolders(context.Context) ([]engine.UsedFolder, error) {
	return nil, nil
}
func (f *fakeComposer) Pull(ctx context.Context, _ string) (string, error) {
	if f.pull != nil {
		return "id", f.pull(ctx)
	}
	return "id", nil
}
func (f *fakeComposer) SweepPackages(context.Context, string) error {
	if f.sweeps++; f.sweeps <= f.down {
		return errors.New("Docker is still starting")
	}
	return nil
}
func (f *fakeComposer) RunPackages(ctx context.Context, run engine.PackageRun) (engine.PackageResult, error) {
	f.runs = append(f.runs, run)
	if f.wait != nil {
		if f.wait(ctx, run); ctx.Err() != nil {
			return engine.PackageResult{Code: 137}, ctx.Err()
		}
	}
	if slices.Contains(run.Args, "audit") {
		if f.list == nil {
			f.t.Error("asked for the list")
			return engine.PackageResult{}, nil
		}
		return f.list(run, folderOf(run, inCache)+"/repo/https---repo.packagist.org"), nil
	}
	if slices.Contains(run.Args, "check-platform-reqs") {
		if f.answer != "" {
			return engine.PackageResult{Answer: []byte(f.answer), Code: 2}, nil
		}
		return engine.PackageResult{Answer: []byte("[]")}, nil
	}
	if f.run != nil {
		r := f.run(run, folderOf(run, "/app"))
		if errors.Is(ctx.Err(), context.Canceled) {
			return r, ctx.Err()
		}
		r.TimedOut = r.TimedOut || ctx.Err() != nil
		return r, nil
	}
	return engine.PackageResult{}, nil
}

func folderOf(run engine.PackageRun, target string) string {
	for _, m := range run.Folders {
		if m.Target == target {
			return m.Source
		}
	}
	return ""
}

type composerTest struct {
	*testing.T
	m       SiteManager
	fake    *fakeComposer
	mu      sync.Mutex
	rules   []string
	names   map[string]string
	allowed map[string]packageAccess
	asked   []string
	site    site.Site
	step    []string
}

func newComposerTest(t *testing.T) *composerTest {
	dir := t.TempDir()
	c := &composerTest{T: t, fake: &fakeComposer{t: t}, names: map[string]string{}, allowed: map[string]packageAccess{},
		site: site.Site{ID: uuid.NewString(), ApplicationID: uuid.NewString(), ServerID: uuid.NewString()}}
	l := layout{dir + "/config", dir + "/data", dir + "/logs", dir + "/run", dir + "/srv/sites"}
	must(t, l.directories(true))
	user, group := siteUser, siteGroup
	siteUser, siteGroup = os.Getuid(), os.Getgid()
	program := composer.Program.SHA256
	composer.Program.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("program")))
	t.Cleanup(func() { siteUser, siteGroup, composer.Program.SHA256 = user, group, program })
	real, err := filepath.EvalSymlinks(dir)
	must(t, err)
	must(t, os.WriteFile(dir+"/composer.phar", []byte("program"), 0644))
	l = layout{real + "/config", real + "/data", real + "/logs", real + "/run", real + "/srv/sites"}
	c.m = SiteManager{host: l, connect: func() (candidateEngine, error) { return c.fake, nil }, tools: siteTools{packages: packageTools{
		program: real + "/composer.phar",
		lookup: func(_ context.Context, host string) (out []netip.Addr, err error) {
			for _, a := range strings.Fields(c.names[host]) {
				out = append(out, netip.MustParseAddr(a))
			}
			return
		},
		nft: func(_ context.Context, input string, _ ...string) (string, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if input == "" {
				return c.rules[len(c.rules)-1], nil
			}
			c.rules = append(c.rules, input)
			return "", nil
		},
		own:   func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("93.184.215.1")}, nil },
		ready: func(context.Context, nftCommand) error { return nil },
		mount: func(context.Context, string, string) error { return nil },
	}}}
	return c
}

func (c *composerTest) project(files map[string]string) string {
	dir, err := filepath.EvalSymlinks(c.TempDir())
	must(c.T, err)
	for name, text := range files {
		must(c.T, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700))
		must(c.T, os.WriteFile(filepath.Join(dir, name), []byte(text), 0600))
	}
	return dir
}

func (c *composerTest) install(files map[string]string) (packageReport, tree.List, error) {
	c.Helper()
	return c.installFrom(c.Context(), c.project(files))
}

func (c *composerTest) installFrom(ctx context.Context, project string) (packageReport, tree.List, error) {
	c.Helper()
	d, err := tree.Begin(c.m.host.treeRoot())
	must(c.T, err)
	defer d.Discard()
	c.step = nil
	report, err := c.m.installPackages(ctx, d, packageRequest{Site: c.site, Project: project, Image: engine.OwnImage{PHP: "8.5", Image: "php"}, Job: uuid.NewString(), Hosts: func(_ context.Context, host string) (packageAccess, bool, error) {
		c.asked = append(c.asked, host)
		a, ok := c.allowed[host]
		a.Secret = slices.Clone(a.Secret)
		return a, ok, nil
	}}, func(s string) { c.step = append(c.step, s) })
	for _, left := range []string{c.m.host.packageWork(), c.m.host.packageImage(), c.m.host.packageMemory()} {
		if _, e := os.Lstat(left); !errors.Is(e, os.ErrNotExist) {
			c.Error("left behind:", left, e)
		}
	}
	if err != nil {
		return report, tree.List{}, err
	}
	name, err := d.Publish(c.Context())
	must(c.T, err)
	l, err := tree.Read(c.m.host.treeRoot(), name)
	must(c.T, err)
	return report, l, nil
}

func (c *composerTest) refusal(err error, code string) *composer.Refusal {
	c.Helper()
	var r *composer.Refusal
	var a agent.Refusal
	if !errors.As(err, &r) || r.Code != code || !errors.As(err, &a) || string(a) != code {
		c.Fatalf("want %s: %v", code, err)
	}
	return r
}

func lockOf(url, sum string) string {
	return `{"packages":[{"name":"acme/x","dist":{"type":"zip","url":"` + url + `","shasum":"` + sum + `"}}]}`
}

func TestPackagesInstalled(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10 2606:4700::50"
	c.allowed["files.example.com"] = packageAccess{User: "me", Secret: []byte("a-long-secret")}
	c.fake.run = func(run engine.PackageRun, app string) engine.PackageResult {
		has := func(name string) bool { _, err := os.Lstat(filepath.Join(app, name)); return err == nil }
		if len(run.Hosts) > 0 {
			if auth := string(read(t, folderOf(run, inSecrets)+"/auth.json")); auth != `{"http-basic":{"files.example.com":{"password":"a-long-secret","username":"me"}}}` {
				t.Error(auth)
			}
			if !slices.Contains(run.Mask, "a-long-secret") || !slices.Contains(run.Mask, "bWU6YS1sb25nLXNlY3JldA==") {
				t.Error("the output is not masked:", run.Mask)
			}
			if has("app/Kernel.php") || has("auth.json") || !has("composer.lock") || !slices.Contains(run.Args, "--no-autoloader") {
				t.Error("the download sees more than it needs")
			}
			must(t, os.MkdirAll(app+"/vendor/acme/x", 0755))
			must(t, os.WriteFile(app+"/vendor/acme/x/a.php", []byte("a"), 0644))
			return engine.PackageResult{}
		}
		if !has("app/Kernel.php") || has("auth.json") || has(".git") || has("node_modules") || has("vendor/mine.php") || folderOf(run, inSecrets) != "" || folderOf(run, inCache) != "" || !slices.Contains(run.Env, "COMPOSER_DISABLE_NETWORK=1") {
			t.Error("wrong folders in the last run", run.Folders)
		}
		if _, err := os.Lstat(c.m.host.packageMemory() + "/secrets"); !errors.Is(err, os.ErrNotExist) {
			t.Error("the secret outlives the download")
		}
		if strings.Contains(c.rules[len(c.rules)-1], "add") {
			t.Error("still open after the download")
		}
		must(t, os.WriteFile(app+"/vendor/autoload.php", []byte("b"), 0755))
		must(t, os.Symlink("../../packages/local/", app+"/vendor/acme/local"))
		return engine.PackageResult{}
	}
	report, l, err := c.install(map[string]string{"composer.json": `{"scripts":{"post-install-cmd":"x"}}`, "composer.lock": lockOf("https://files.example.com/x.zip", ""),
		"app/Kernel.php": "k", "auth.json": "secret", ".git/config": "x", "node_modules/a.js": "x", "vendor/mine.php": "x"})
	must(t, err)
	if report.Count != 1 || !slices.Equal(report.Scripts, []string{"post-install-cmd"}) || !slices.Equal(c.step, []string{"check", "download", "finish"}) {
		t.Fatal(report, c.step)
	}
	var names []string
	for _, e := range l.Entries {
		names = append(names, e.Path+e.Target)
	}
	if !slices.Equal(names, []string{"vendor", "vendor/acme", "vendor/acme/local../../packages/local", "vendor/acme/x", "vendor/acme/x/a.php", "vendor/autoload.php"}) {
		t.Fatal(names)
	}
	want := []string{"--no-scripts", "--no-plugins", "install", "--no-dev", "--optimize-autoloader", "--prefer-dist"}
	if last := c.fake.runs[2]; !slices.Equal(last.Args[len(last.Args)-len(want):], want) || len(last.Hosts) != 0 {
		t.Fatal(last)
	}
	for _, r := range c.fake.runs {
		if strings.Contains(fmt.Sprint(r.Args, r.Env), "a-long-secret") || r.Server != c.site.ServerID {
			t.Error("a secret outside its file, or another server", r)
		}
		if (len(r.Hosts) > 0) != slices.Contains(r.Args, "--no-autoloader") {
			t.Error("a network for", r.Args)
		}
		if !slices.Contains(r.Args, "--no-scripts") || !slices.Contains(r.Args, "--no-plugins") {
			t.Error("code of the project can run in", r.Args)
		}
		if writable := slices.ContainsFunc(r.Folders, func(m site.Mount) bool { return m.Target == inApp && m.Writable }); writable == slices.Contains(r.Args, "check-platform-reqs") {
			t.Error("the project is writable:", writable, r.Args)
		}
	}
	// It is opened once, for the address of IPv4 alone, and closed after.
	open := 0
	for i, r := range c.rules {
		if strings.Contains(r, "add element") {
			open++
			if !strings.HasPrefix(r, "flush set") || !strings.Contains(r, "{ 93.184.215.10 timeout 6") || strings.Count(r, "timeout") != 1 || i+1 == len(c.rules) || strings.Contains(c.rules[i+1], "add") {
				t.Error(r)
			}
		}
	}
	if open != 1 {
		t.Fatal(c.rules)
	}
}

func TestPackagesNeedNoNetwork(t *testing.T) {
	c := newComposerTest(t)
	c.m.tools.packages.ready = func(context.Context, nftCommand) error { return errors.New("no rules") }
	_, _, err := c.install(map[string]string{"composer.json": `{}`, "composer.lock": `{"packages":[]}`})
	must(t, err)
	_, _, err = c.install(map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x", "")})
	if r := c.refusal(err, composer.NetworkPolicy); r.Command != protectCommand {
		t.Fatal(r)
	}
}

func TestPackagesRefused(t *testing.T) {
	files := map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")}
	for name, tc := range map[string]struct {
		code string
		prep func(*composerTest, map[string]string)
		look func(*composer.Refusal) bool
	}{
		"no lock":         {composer.LockMissing, func(c *composerTest, f map[string]string) { delete(f, "composer.lock") }, nil},
		"private address": {composer.HostBlocked, func(c *composerTest, f map[string]string) { c.names["files.example.com"] = "93.184.215.10 10.0.0.1" }, func(r *composer.Refusal) bool { return r.Host == "files.example.com" }},
		"program": {composer.Failed, func(c *composerTest, f map[string]string) {
			must(t, os.WriteFile(c.m.tools.packages.program, []byte("other"), 0644))
		}, func(r *composer.Refusal) bool { return strings.Contains(r.Reason, "composer.phar") }},
		"program for all": {composer.Failed, func(c *composerTest, f map[string]string) { must(t, os.Chmod(c.m.tools.packages.program, 0666)) }, nil},
		"PHP": {composer.PHPUnsupported, func(c *composerTest, f map[string]string) {
			c.fake.answer = `[{"name":"php","status":"failed","failed_requirement":{"source":"acme/x","constraint":"8.3"}}]`
		}, func(r *composer.Refusal) bool { return r.PHP == "8.5" && r.Needs == "8.3" }},
		"output": {composer.Failed, func(c *composerTest, f map[string]string) {
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
				return engine.PackageResult{Code: 1, Raw: "why with-secret", Output: "why [redacted]\n", Cut: true}
			}
		}, func(r *composer.Refusal) bool {
			return r.Last == "why [redacted]" && r.Output == "why [redacted]\n" && r.Cut
		}},
		"memory": {composer.TooLarge, func(c *composerTest, f map[string]string) {
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
				return engine.PackageResult{Code: 137, OutOfMemory: true}
			}
		}, func(r *composer.Refusal) bool { return r.What == "memory" && r.Limit == 512<<20 }},
		"access": {composer.PackageAccess, func(c *composerTest, f map[string]string) {
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
				return engine.PackageResult{Code: 1, Raw: "The 'https://files.example.com/x.zip' URL required authentication (HTTP 401)."}
			}
		}, func(r *composer.Refusal) bool { return r.Host == "files.example.com" }},
		"short secret": {composer.Failed, func(c *composerTest, f map[string]string) {
			c.allowed["files.example.com"] = packageAccess{Secret: []byte("1234567")}
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult { t.Error("it ran"); return engine.PackageResult{} }
		}, func(r *composer.Refusal) bool {
			return strings.Contains(r.Reason, "files.example.com") && strings.Contains(r.Reason, "8 characters") && !strings.Contains(r.Reason, "1234567")
		}},
		// A package host can write a secret it got into its answer.
		"secret as a host": {composer.Failed, func(c *composerTest, f map[string]string) {
			c.allowed["files.example.com"] = packageAccess{Secret: []byte("A-long-secret")}
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
				return engine.PackageResult{Code: 1, Raw: "Could not resolve host: A-long-secret.example.net", Output: "[redacted]"}
			}
		}, func(r *composer.Refusal) bool {
			return r.Host == "" && !strings.Contains(fmt.Sprint(*r), "long-secret")
		}},
		"redirect": {composer.HostBlocked, func(c *composerTest, f map[string]string) {
			c.names["cdn.example.net"] = "93.184.215.13"
			c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
				return engine.PackageResult{Code: 1, Raw: "Could not resolve host: cdn.example.net"}
			}
		}, func(r *composer.Refusal) bool { return r.Host == "cdn.example.net" && r.Reason == "" }},
		"hard link": {composer.ArchiveRefused, func(c *composerTest, f map[string]string) {
			c.fake.run = func(_ engine.PackageRun, app string) engine.PackageResult {
				_ = os.WriteFile(app+"/vendor/a", nil, 0644)
				_ = os.Link(app+"/vendor/a", app+"/vendor/b")
				return engine.PackageResult{}
			}
		}, func(r *composer.Refusal) bool { return strings.Contains(r.Reason, "vendor/a") }},
		"link out": {composer.ArchiveRefused, func(c *composerTest, f map[string]string) {
			c.fake.run = func(_ engine.PackageRun, app string) engine.PackageResult {
				_ = os.Symlink("/etc/passwd", app+"/vendor/a")
				return engine.PackageResult{}
			}
		}, nil},
		"secret in the result": {composer.Failed, func(c *composerTest, f map[string]string) {
			c.allowed["files.example.com"] = packageAccess{Secret: []byte("a-long-secret")}
			c.fake.run = func(_ engine.PackageRun, app string) engine.PackageResult {
				_ = os.WriteFile(app+"/vendor/a", []byte(strings.Repeat("x", 32<<10-5)+"a-long-secret"), 0644)
				return engine.PackageResult{}
			}
		}, func(r *composer.Refusal) bool { return strings.Contains(r.Reason, "secret") }},
		"large": {composer.TooLarge, func(c *composerTest, f map[string]string) {
			c.fake.run = func(_ engine.PackageRun, app string) engine.PackageResult {
				_ = os.WriteFile(app+"/vendor/a", nil, 0644)
				_ = os.Truncate(app+"/vendor/a", tree.MaxBytes+1)
				return engine.PackageResult{}
			}
		}, func(r *composer.Refusal) bool { return r.What == "bytes" && r.Measured == tree.MaxBytes+1 }},
	} {
		t.Run(name, func(t *testing.T) {
			c := newComposerTest(t)
			c.names["files.example.com"] = "93.184.215.10"
			f := maps.Clone(files)
			tc.prep(c, f)
			_, _, err := c.install(f)
			if strings.Contains(fmt.Sprint(c.rules), "93.184.215.13") {
				t.Error("opened a host that nobody allowed")
			}
			if r := c.refusal(err, tc.code); tc.look != nil && !tc.look(r) {
				t.Fatalf("%+v", r)
			}
			if n := len(c.rules); n > 0 && strings.Contains(c.rules[n-1], "add") {
				t.Error("left open:", c.rules)
			}
		})
	}
}

func TestPackagesDisk(t *testing.T) {
	c := newComposerTest(t)
	ctx := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Device: 1, Total: 10 << 30, Available: 1 << 30}, nil
	})
	_, _, err := c.installFrom(ctx, c.project(map[string]string{"composer.json": `{}`, "composer.lock": `{"packages":[]}`}))
	if r := c.refusal(err, composer.DiskFull); r.What != "disk" || r.Limit == 0 {
		t.Fatal(r)
	}
}

func TestPackagesTime(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10"
	c.m.tools.packages.limit = 1500 * time.Millisecond
	c.fake.run = func(engine.PackageRun, string) engine.PackageResult {
		time.Sleep(700 * time.Millisecond)
		return engine.PackageResult{}
	}
	_, _, err := c.install(map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")})
	if r := c.refusal(err, composer.TimeLimit); r.What != "seconds" || r.Limit != 1 {
		t.Fatal(r)
	}
}

const publicLock = `{"packages":[{"name":"acme/x","version":"1.0.0","dist":{"type":"zip","url":"https://files.example.com/x.zip"},"notification-url":"https://packagist.org/downloads/"},
	{"name":"secret/y","version":"1.0.0","dist":{"type":"zip","url":"https://files.example.com/y.zip"}}]}`

func TestPackagesHarmful(t *testing.T) {
	const clean = `{"filter":[]}`
	const named = `{"repositories":[{"type":"package","package":{"name":"secret/y"}}]}`
	keep := func(kept string) {
		must(t, os.MkdirAll(kept, 0700))
		must(t, os.WriteFile(kept+"/packages.json", []byte(`{"filter":{"metadata":true,"lists":{"malware":{"enabled":true}},"summary-url":"/s"}}`), 0600))
		must(t, os.WriteFile(kept+"/filter-summary.json", []byte(`{"filter":{"malware":{}}}`), 0600))
	}
	for name, tc := range map[string]struct {
		address, root string
		list          func(run engine.PackageRun, kept string) engine.PackageResult
		notices       []string
		harmful       bool
		runs          int
	}{
		"clean": {"93.184.215.17", `{"config":{"policy":false},"repositories":[{"type":"package","package":{"name":"secret/y"}}]}`, func(run engine.PackageRun, kept string) engine.PackageResult {
			keep(kept)
			return engine.PackageResult{Answer: []byte(clean)}
		}, nil, false, 4},
		"harmful": {"93.184.215.17", named, func(run engine.PackageRun, kept string) engine.PackageResult {
			return engine.PackageResult{Code: 1, Answer: []byte(`{"filter":{"acme/x":[{"listName":"malware","reason":"it steals"}]}}`)}
		}, nil, true, 2},
		"wrong answer": {"93.184.215.17", named, func(run engine.PackageRun, kept string) engine.PackageResult {
			return engine.PackageResult{Code: 100, Answer: []byte("oops"), Raw: "Could not resolve host: repo.packagist.org"}
		}, []string{composer.MalwareUnchecked}, false, 4},
		"a link instead": {"93.184.215.17", named, func(run engine.PackageRun, kept string) engine.PackageResult {
			keep(kept + "x")
			must(t, os.Symlink(kept+"x", kept))
			return engine.PackageResult{Answer: []byte(clean)}
		}, []string{composer.MalwareUnchecked}, false, 4},
		"too slow": {"93.184.215.17", named, func(run engine.PackageRun, kept string) engine.PackageResult {
			if run.Limit > time.Minute {
				t.Error("it can take", run.Limit)
			}
			return engine.PackageResult{Code: 137, TimedOut: true}
		}, []string{composer.MalwareUnchecked}, false, 4},
		"no address":      {"", named, nil, []string{composer.MalwareUnchecked}, false, 3},
		"private address": {"10.0.0.1", named, nil, []string{composer.MalwareUnchecked}, false, 3},
		"unknown origin": {"93.184.215.17", `{}`, func(run engine.PackageRun, kept string) engine.PackageResult {
			keep(kept)
			return engine.PackageResult{Answer: []byte(clean)}
		}, []string{composer.MalwareUnchecked}, false, 4},
		"unknown, harmful": {"93.184.215.17", `{}`, func(run engine.PackageRun, kept string) engine.PackageResult {
			return engine.PackageResult{Code: 1, Answer: []byte(`{"filter":{"acme/x":[{"listName":"malware","reason":"it steals"}]}}`)}
		}, nil, true, 2},
		"unknown, no address": {"", `{}`, nil, []string{composer.MalwareUnchecked}, false, 3},
		"not used":            {"93.184.215.17", `{"repositories":[{"packagist.org":false}]}`, nil, nil, false, 3},
	} {
		t.Run(name, func(t *testing.T) {
			c := newComposerTest(t)
			c.names["files.example.com"], c.names[composer.ListHost] = "93.184.215.10", tc.address
			c.allowed["files.example.com"] = packageAccess{Secret: []byte("a-long-secret")}
			if tc.list != nil {
				c.fake.list = func(run engine.PackageRun, kept string) engine.PackageResult {
					app := folderOf(run, inApp)
					lock := string(read(t, app+"/composer.lock"))
					if !strings.Contains(lock, `{"name":"acme/x","version":"1.0.0"}`) || strings.Contains(lock, "secret/y") || strings.Contains(string(read(t, app+"/composer.json")), `"policy":false`) {
						t.Error("the wrong project:", lock)
					}
					if len(run.Hosts) != 1 || run.Hosts[composer.ListHost] == nil || folderOf(run, inSecrets) != "" || len(run.Mask) != 0 || len(c.asked) != 0 {
						t.Error("a secret, or another host:", run)
					}
					if rule := c.rules[len(c.rules)-1]; !strings.Contains(rule, "{ 93.184.215.17 timeout") || strings.Count(rule, "timeout") != 1 {
						t.Error(rule)
					}
					for _, m := range run.Folders {
						if m.Writable != (m.Target == inCache) {
							t.Error("writable:", m)
						}
					}
					if slices.Contains(run.Env, "COMPOSER_POLICY=0") {
						t.Error("the check is switched off")
					}
					return tc.list(run, kept)
				}
			}
			report, _, err := c.install(map[string]string{"composer.json": tc.root, "composer.lock": publicLock})
			if tc.harmful {
				if r := c.refusal(err, composer.PackageHarmful); r.Package != "acme/x" || r.Version != "1.0.0" || r.Reason != "it steals" {
					t.Fatalf("%+v", r)
				}
			} else if err != nil || !slices.Equal(report.Notices, tc.notices) {
				t.Fatal(report, err)
			}
			if len(c.fake.runs) != tc.runs {
				t.Error(len(c.fake.runs), "runs")
			}
			for _, r := range c.fake.runs {
				if !slices.Contains(r.Args, "audit") && (!slices.Contains(r.Env, "COMPOSER_POLICY=0") || r.Hosts[composer.ListHost] != nil) {
					t.Error("the policy of the project counts, or the host of the list is open:", r)
				}
			}
			if n := len(c.rules); n > 0 && strings.Contains(c.rules[n-1], "add") {
				t.Error("left open:", c.rules)
			}
		})
	}
}

// The rules count for this check too, and no notice hides that.
func TestPackagesHarmfulWithoutRules(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"], c.names[composer.ListHost] = "93.184.215.10", "93.184.215.17"
	c.fake.list = func(engine.PackageRun, string) engine.PackageResult {
		_, _ = c.m.tools.packages.nft(t.Context(), "destroy table")
		return engine.PackageResult{Code: 1}
	}
	_, _, err := c.install(map[string]string{"composer.json": `{}`, "composer.lock": publicLock})
	c.refusal(err, composer.NetworkPolicy)
}

func TestPackagesOnlyUnknown(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10"
	report, _, err := c.install(map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")})
	if err != nil || !slices.Equal(report.Notices, []string{composer.MalwareUnchecked}) || len(c.fake.runs) != 3 {
		t.Fatal(report, len(c.fake.runs), err)
	}
}

// Drupal starts without its plugin if the project has what that one writes.
func TestPackagesScaffold(t *testing.T) {
	files := map[string]string{"composer.json": `{"extra":{"drupal-scaffold":{"locations":{"web-root":"web/"}}}}`,
		"composer.lock": `{"packages":[{"name":"drupal/core-composer-scaffold","type":"composer-plugin","dist":{"type":"zip","url":"https://files.example.com/x.zip"}}]}`}
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10"
	for _, other := range []string{"index.php", "web/index.php/x", "web/index.php", "web/autoload.php"} {
		files[other] = "<?php"
		_, _, err := c.install(files)
		if r := c.refusal(err, composer.Failed); r.Package != "drupal/core-composer-scaffold" || !strings.Contains(r.Reason, "vendor folder") || len(c.fake.runs) != 0 {
			t.Fatalf("%+v", r)
		}
		delete(files, other)
	}
	files["web/index.php"], files["web/autoload.php"] = "<?php", "<?php"
	report, _, err := c.install(files)
	if err != nil || !slices.Equal(report.Plugins, []string{"drupal/core-composer-scaffold"}) {
		t.Fatal(report, err)
	}
}

// The image has a limit of its own, and counts for the whole.
func TestPackagesPull(t *testing.T) {
	c := newComposerTest(t)
	c.m.tools.packages.pull = 1100 * time.Millisecond
	files := map[string]string{"composer.json": `{}`, "composer.lock": `{"packages":[]}`}
	c.fake.pull = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return errors.New("the registry does not answer")
		case <-time.After(10 * time.Second):
			return nil
		}
	}
	_, _, err := c.install(files)
	if r := c.refusal(err, composer.TimeLimit); r.What != "image" || r.Limit != 1 || r.Measured != 1 || !strings.Contains(err.Error(), "PHP image") {
		t.Fatalf("%+v", r)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, _, err = c.installFrom(ctx, c.project(files)); !errors.Is(err, context.DeadlineExceeded) || errors.As(err, new(*composer.Refusal)) {
		t.Fatal("the limit of the caller:", err)
	}
	c.fake.pull = func(context.Context) error { return errors.New("no such image") }
	if _, _, err = c.install(files); err == nil || errors.As(err, new(*composer.Refusal)) {
		t.Fatal(err)
	}
	c.m.tools.packages.limit = 1500 * time.Millisecond
	c.fake.pull = func(context.Context) error { time.Sleep(700 * time.Millisecond); return nil }
	_, _, err = c.install(files)
	if r := c.refusal(err, composer.TimeLimit); r.Limit != 1 {
		t.Fatalf("%+v", r)
	}
}

// Whoever loads other rules during the download ends it.
func TestPackagesWatched(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10"
	c.m.tools.packages.watch = 10 * time.Millisecond
	files := map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")}
	var broken atomic.Bool
	var checks atomic.Int32
	c.m.tools.packages.ready = func(context.Context, nftCommand) error {
		checks.Add(1)
		if broken.Load() {
			return errors.New("no table")
		}
		return nil
	}
	breaks := func() { broken.Store(true) }
	c.fake.wait = func(ctx context.Context, run engine.PackageRun) {
		if len(run.Hosts) == 0 {
			return
		}
		before, looks := checks.Load(), 0
		for ; checks.Load() < before+3 && looks < 1000; looks++ {
			time.Sleep(time.Millisecond)
		}
		if ctx.Err() != nil || looks == 1000 {
			t.Error("not watched, or ended although the rules are there")
		}
		breaks()
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("the container goes on without rules")
		}
	}
	_, _, err := c.install(files)
	if r := c.refusal(err, composer.NetworkPolicy); r.Command != protectCommand || r.Reason != "" {
		t.Fatal(r)
	}
	// The rules are loaded again, so that they are right and nothing is open.
	broken.Store(false)
	breaks = func() { _, _ = c.m.tools.packages.nft(t.Context(), "destroy table") }
	_, _, err = c.install(files)
	if r := c.refusal(err, composer.NetworkPolicy); !strings.Contains(r.Error(), "loaded again") || r.Command != "" {
		t.Fatal(r)
	}
	// Composer can notice it first.
	c.m.tools.packages.watch = time.Hour
	c.fake.wait = func(context.Context, engine.PackageRun) { breaks() }
	c.fake.run = func(engine.PackageRun, string) engine.PackageResult { return engine.PackageResult{Code: 1} }
	_, _, err = c.install(files)
	c.refusal(err, composer.NetworkPolicy)
	c.m.tools.packages.watch = 10 * time.Millisecond
	// Nobody looks any more when the run is over. The last run shows it.
	c.fake.run = nil
	first, checked := checks.Load()+1, false
	c.fake.wait = func(_ context.Context, run engine.PackageRun) {
		if after := checks.Load(); len(run.Hosts) == 0 && after > first {
			time.Sleep(50 * time.Millisecond)
			if checked = true; checks.Load() != after {
				t.Error("still watching after the download")
			}
		}
	}
	_, _, err = c.install(files)
	must(t, err)
	if !checked {
		t.Error("no run after the download")
	}
}

// Another host is opened only if the operator has it on the list, and then the
// download starts again.
func TestPackagesRedirect(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"], c.names["cdn.example.net"] = "93.184.215.10", "93.184.215.13"
	c.allowed["cdn.example.net"] = packageAccess{}
	c.fake.run = func(run engine.PackageRun, app string) engine.PackageResult {
		if len(run.Hosts) == 1 {
			_ = os.WriteFile(app+"/vendor/half", nil, 0644)
			return engine.PackageResult{Code: 1, Raw: "Could not resolve host: cdn.example.net"}
		}
		return engine.PackageResult{}
	}
	files := map[string]string{"composer.json": `{}`, "composer.lock": lockOf("https://files.example.com/x.zip", "")}
	_, l, err := c.install(files)
	must(t, err)
	if len(l.Entries) != 0 || len(c.fake.runs) != 4 {
		t.Fatal(l, len(c.fake.runs))
	}
	c.names["cdn.example.net"] = "169.254.169.254"
	_, _, err = c.install(files)
	if r := c.refusal(err, composer.HostBlocked); r.Host != "cdn.example.net" || r.Reason == "" {
		t.Fatal(r)
	}
}

func TestPackagesKept(t *testing.T) {
	c := newComposerTest(t)
	c.names["files.example.com"] = "93.184.215.10"
	const at = "acme/x/da39a3ee5e6b4b0d3255bfef95601890afd80709.zip"
	const content = "download"
	sum := fmt.Sprintf("%x", sha1.Sum([]byte(content)))
	var found string
	c.fake.run = func(run engine.PackageRun, app string) engine.PackageResult {
		if cache := folderOf(run, inCache); cache != "" {
			file := filepath.Join(cache, "files", at)
			data, _ := os.ReadFile(file)
			found = string(data)
			if found == "" {
				must(t, os.MkdirAll(filepath.Dir(file), 0755))
				must(t, os.WriteFile(file, []byte(content), 0644))
			}
			must(t, os.WriteFile(filepath.Join(cache, "files", "acme/x/other"), []byte("x"), 0644))
		}
		return engine.PackageResult{}
	}
	run := func(json, lock string) string {
		t.Helper()
		found = "nothing"
		_, _, err := c.install(map[string]string{"composer.json": json, "composer.lock": lock, "app/a.php": uuid.NewString()})
		must(t, err)
		return found
	}
	without, with := lockOf("https://files.example.com/x.zip", ""), lockOf("https://files.example.com/x.zip", sum)
	if got := run(`{}`, without); got != "" {
		t.Fatal(got)
	}
	if got := run(`{}`, without); got != content {
		t.Fatal("not used again:", got)
	}
	// Another project file is another run, unless composer.lock has the sum.
	if got := run(`{"x":1}`, without); got != "" {
		t.Fatal("used without a check:", got)
	}
	if got := run(`{"x":2}`, with); got != content {
		t.Fatal("not used although it is known:", got)
	}
	if got := run(`{"x":3}`, lockOf("https://files.example.com/x.zip", strings.Repeat("0", 40))); got != "" {
		t.Fatal("used with another sum")
	}
	// A changed file is not used at all, and one of another site is not seen.
	run(`{}`, without)
	store, err := c.m.host.siteStore(c.site, keptDownloads)
	must(t, err)
	entries, err := os.ReadDir(store)
	must(t, err)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	for _, e := range entries {
		if e.Name() != "list.json" {
			must(t, os.WriteFile(filepath.Join(store, e.Name()), []byte("poison"), 0600))
		}
	}
	if got := run(`{}`, without); got != "" {
		t.Fatal(got)
	}
	c.site.ID = uuid.NewString()
	if got := run(`{}`, without); got != "" {
		t.Fatal("from another site:", got)
	}
}

func TestPackagesSweep(t *testing.T) {
	c := newComposerTest(t)
	l, h := c.m.host, inventory.Server{ID: c.site.ServerID}
	must(t, c.m.sweepPackages(t.Context(), h))
	if c.fake.sweeps != 0 {
		t.Fatal("asked Docker although nothing is left")
	}
	must(t, l.makeWork(t.Context(), c.m.tools.packages))
	must(t, l.verifiedProgram(c.m.tools.packages.program))
	held, err := lockFile(t.Context(), l.packageLock(), false)
	must(t, err)
	must(t, c.m.sweepPackages(t.Context(), h))
	if _, err := os.Lstat(l.packageImage()); err != nil || c.fake.sweeps != 0 {
		t.Fatal("cleared a run that is alive")
	}
	held.Close()
	must(t, c.m.sweepPackages(t.Context(), h))
	for _, left := range []string{l.packageWork(), l.packageImage(), l.packageMemory()} {
		if _, e := os.Lstat(left); !errors.Is(e, os.ErrNotExist) {
			t.Error("left behind:", left)
		}
	}
	if c.fake.sweeps != 1 || !strings.HasPrefix(c.rules[len(c.rules)-1], "flush set") {
		t.Error("sweeps", c.fake.sweeps, c.rules)
	}
}

// An agent that starts again removes what the stopped one left, although Docker
// may not answer yet.
func TestPackagesSweepAtStart(t *testing.T) {
	c := newComposerTest(t)
	m, _ := newServer(t)
	m.tools, m.connect, c.fake.down = c.m.tools, c.m.connect, 1
	m.tools.packages.again = 10 * time.Millisecond
	must(t, m.host.makeWork(t.Context(), m.tools.packages))
	_, stop := labAgent(t, m)
	defer stop()
	for range 500 {
		if _, err := os.Lstat(m.host.packageImage()); errors.Is(err, os.ErrNotExist) {
			stop()
			if c.fake.sweeps != 2 {
				t.Fatal(c.fake.sweeps)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("left behind:", m.host.packageImage())
}

func TestSpecialAddresses(t *testing.T) {
	for _, a := range []string{"0.0.0.0", "10.1.2.3", "100.64.0.1", "127.0.0.1", "169.254.169.254", "172.16.0.1", "172.31.255.255", "192.168.1.1", "192.0.0.1", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:10.0.0.1", "::ffff:127.0.0.1", "::10.0.0.1", "64:ff9b::a00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:db8::1", "2002:a00:1::1", "fc00::1", "fd00:ec2::254", "fe80::1", "fec0::1", "ff02::1"} {
		if !specialAddress(netip.MustParseAddr(a)) {
			t.Error("accepted", a)
		}
	}
	for _, a := range []string{"93.184.215.14", "140.82.121.3", "172.32.0.1", "100.128.0.1", "2606:4700::1", "2a00:1450::1", "::ffff:93.184.215.14"} {
		if specialAddress(netip.MustParseAddr(a)) {
			t.Error("refused", a)
		}
	}
	if !specialAddress(netip.Addr{}) || !specialAddress(netip.MustParseAddr("fe80::1%eth0")) {
		t.Error("accepted no address")
	}
}

func TestPackageAddresses(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("93.184.215.1"), netip.MustParseAddr("2606:4700::1")}
	for text, want := range map[string]string{
		"93.184.215.10 93.184.215.10 2606:4700::50": "93.184.215.10", "::ffff:93.184.215.10": "93.184.215.10",
		"93.184.215.10 10.0.0.1": "", "93.184.215.10 fd00::1": "", "::ffff:10.0.0.1": "", "93.184.215.1": "", "93.184.215.10 2606:4700::1": "", "2606:4700::50": "", "": "",
	} {
		got, err := packageAddresses(t.Context(), func(context.Context, string) (out []netip.Addr, err error) {
			for _, a := range strings.Fields(text) {
				out = append(out, netip.MustParseAddr(a))
			}
			return
		}, own, "a.example.com")
		if text := strings.Trim(fmt.Sprint(got), "[]"); text != want || (err == nil) != (want != "") {
			t.Errorf("%q: %v %v", text, got, err)
		}
	}
	if _, err := packageAddresses(t.Context(), nil, own, "10.0.0.1"); err == nil {
		t.Error("looked up an address")
	}
	if err := openPackages(t.Context(), nil, []netip.Addr{netip.MustParseAddr("10.0.0.1")}, time.Minute); err == nil {
		t.Error("opened a private address")
	}
}

func TestPackagePolicy(t *testing.T) {
	f := labNetwork(t)
	_, live, _ := strings.Cut(packageRules, "\n")
	listed := strings.Replace(live, "flags timeout\n", "flags timeout\n elements = { 1.2.3.4 timeout 1m expires 5s,\n 1.2.3.5 timeout 1m expires 5s }\n", 1)
	answer := func(text string, err error) nftCommand {
		return func(context.Context, string, ...string) (string, error) { return text, err }
	}
	if err := f.packagesReady(t.Context(), answer(live, nil)); !errors.Is(err, ErrPackageWarning) || !strings.Contains(err.Error(), protectCommand) {
		t.Fatal("accepted a server where the command was not repeated:", err)
	}
	var calls []string
	run := func(_ io.Writer, path string, args ...string) error {
		calls = append(calls, path+" "+strings.Join(args, " "))
		return nil
	}
	must(t, f.protectPackages(io.Discard, run))
	must(t, f.protectPackages(io.Discard, run))
	for _, line := range []string{"After=nftables.service", "PartOf=nftables.service", "ReloadPropagatedFrom=nftables.service",
		"ExecStart=/usr/sbin/nft -f " + policyPath, "ExecReload=/usr/sbin/nft -f " + policyPath, "ExecStart=/usr/sbin/nft -f " + packagePolicyPath, "ExecReload=/usr/sbin/nft -f " + packagePolicyPath, "WantedBy=docker.service nftables.service"} {
		if !strings.Contains(packageUnit, "\n"+line+"\n") {
			t.Error("the unit does not follow nftables.service:", line)
		}
	}
	if len(calls) != 10 || !strings.Contains(calls[0], "--check") {
		t.Fatal(calls)
	}
	must(t, f.packagesReady(t.Context(), answer(live, nil)))
	must(t, f.packagesReady(t.Context(), answer(listed, nil)))
	for _, c := range []struct {
		text string
		err  error
	}{{"", nil}, {live, errors.New("no table")}, {strings.Replace(live, "tcp dport 443 ", "", 1), nil}, {strings.Replace(live, "  iifname", "  accept\n  iifname", 1), nil}} {
		if f.packagesReady(t.Context(), answer(c.text, c.err)) == nil {
			t.Error("accepted", c.text)
		}
	}
	// Docker needs the unit of the sites, so a restart of it stops every site.
	if strings.Contains(bridgeUnit, "PartOf") || !strings.Contains(bridgeUnit, "RequiredBy=docker.service") {
		t.Error("the unit of the sites follows another one")
	}
	// nft can fail once while Docker changes its rules.
	for fails, ok := range map[int]bool{1: true, 2: false} {
		left := fails
		once := func(text string) nftCommand {
			left = fails
			return func(context.Context, string, ...string) (string, error) {
				if left--; left >= 0 {
					return "", errors.New("busy")
				}
				return text, nil
			}
		}
		if err := f.packagesReady(t.Context(), once(live)); (err == nil) != ok {
			t.Error("the rules,", fails, "failures:", err)
		}
		if err := packagesOpen(t.Context(), once("1.2.3.4"), []netip.Addr{netip.MustParseAddr("1.2.3.4")}); (err == nil) != ok {
			t.Error("the addresses,", fails, "failures:", err)
		}
	}
	reads := 0
	changed := func(context.Context, string, ...string) (string, error) { reads++; return "other", nil }
	if f.packagesReady(t.Context(), changed) == nil || reads != 1 {
		t.Error("waited although the rules are others")
	}
	if strings.Contains(bridgeRules, engine.PackageBridge) || strings.HasPrefix(engine.PackageBridge, "ks-app-") {
		t.Error("Composer and the sites share rules")
	}
}
