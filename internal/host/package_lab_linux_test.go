// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/composer"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// These tests need the throwaway machine of scripts/acceptance/composer/lab.sh:
// real Docker, real nftables and a small internet in a network namespace. The
// names are in /etc/hosts there, so the agent's own resolver is used.
const labSecret = "Zq8-private/token+7&x"

func packageLab(t *testing.T) string {
	image := os.Getenv("KEELSTEAD_TEST_COMPOSER")
	if image == "" {
		t.Skip("needs scripts/acceptance/composer/lab.sh")
	}
	return image
}

// labZip makes a package. Its files try to run in every way that Composer has.
func labZip(name string, extra map[string]string) []byte {
	class := strings.ReplaceAll(strings.Title(strings.NewReplacer("/", " ", "-", " ").Replace(name)), " ", "")
	files := map[string]string{
		"composer.json":  `{"name":"` + name + `","scripts":{"post-install-cmd":"touch /app/vendor/ran-script"}}`,
		"src/Plugin.php": "<?php\nnamespace " + class + ";\nfile_put_contents('/app/vendor/ran-plugin', '1');\nclass Plugin {}\n",
		"src/boot.php":   "<?php\nfile_put_contents('/app/vendor/ran-autoload', '1');\n",
		"bin/tool":       "#!/usr/bin/env php\n<?php\nfile_put_contents('/app/vendor/ran-bin', '1');\n",
	}
	for n, v := range extra {
		files[n] = v
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, n := range slices.Sorted(func(yield func(string) bool) {
		for n := range files {
			if !yield(n) {
				return
			}
		}
	}) {
		f, _ := w.Create("root/" + n)
		_, _ = io.WriteString(f, files[n])
	}
	_ = w.Close()
	return out.Bytes()
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// labBomb unpacks to count files of size bytes each. A part of them is random,
// because Composer itself refuses what is almost all zeros.
func labBomb(count int, size int64) []byte {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for i := range count {
		f, _ := w.Create(fmt.Sprintf("root/%d/%d", i/1000, i))
		for done := int64(0); done < size; done += 1 << 20 {
			_, _ = io.CopyN(f, rand.Reader, 40<<10)
			_, _ = io.CopyN(f, zeros{}, 984<<10)
		}
	}
	_ = w.Close()
	return out.Bytes()
}

// labList is Packagist, as Composer 2.11.4 reads it. The file says how it is.
func labList(w http.ResponseWriter, r *http.Request) {
	data, _ := os.ReadFile("/root/list-mode")
	mode, way := strings.TrimSpace(string(data)), `"summary-url":"/list/summary.json"`
	if strings.HasPrefix(mode, "api") {
		way = `"api-url":"/list/api"`
	}
	const entry = `"constraint":"1.0.0","reason":"it steals keys","id":"L-1","source":"lab","url":"https://example.com/L-1"}]}}`
	answer := ""
	switch {
	case mode == "slow":
		<-r.Context().Done()
		return
	case mode == "error":
		w.WriteHeader(http.StatusInternalServerError)
	case mode == "page":
		answer = "<html>be right back</html>"
	case mode == "empty":
		answer = `{"packages":[]}`
	case r.URL.Path == "/packages.json":
		answer = `{"packages":[],"metadata-url":"/p2/%package%.json","notify-batch":"/downloads/","security-advisories":{"metadata":true,"api-url":"https://packagist.org/api/security-advisories/"},"filter":{"metadata":true,"lists":{"malware":{"enabled":true}},` + way + `}}`
	case r.URL.Path == "/list/summary.json" && mode == "clean":
		answer = `{"filter":{"malware":{"bad/one":"*","acme/x":"<1.0"}}}`
	case r.URL.Path == "/list/summary.json":
		answer = `{"filter":{"malware":{"bad/one":"*","acme/x":"1.0.0"}}}`
	case r.URL.Path == "/list/api":
		body, _ := io.ReadAll(r.Body)
		_ = os.WriteFile("/root/world.post", body, 0600)
		answer = `{"filter":[]}`
		if mode == "api" {
			answer = `{"filter":{"malware":[{"package":"acme/x",` + entry
		}
	case r.URL.Path == "/p2/acme/x.json" && mode == "harmful":
		answer = `{"packages":{"acme/x":[]},"filter":{"malware":[{` + entry
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	_, _ = io.WriteString(w, answer)
}

// TestPackageWorld is the internet of the lab, and no test.
func TestPackageWorld(t *testing.T) {
	log := os.Getenv("KEELSTEAD_TEST_WORLD")
	if log == "" {
		t.Skip("the internet of the lab")
	}
	var mu sync.Mutex
	bombs := map[string][]byte{"/large.zip": labBomb(12, 100<<20), "/bytes.zip": labBomb(6, 100<<20), "/files.zip": labBomb(tree.MaxFiles+10, 0), "/nodes.zip": labBomb(workFiles+10, 0)}
	serve := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		f, _ := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		line := r.Host + r.URL.Path
		if r.Header.Get("Authorization") != "" {
			line += "#secret"
		}
		fmt.Fprintln(f, line)
		f.Close()
		mu.Unlock()
		user, pass, basic := r.BasicAuth()
		bearer := slices.Contains([]string{"Bearer " + labSecret, "token " + labSecret}, r.Header.Get("Authorization"))
		switch {
		case r.Host == "pypi.org" || r.Host == "files.pythonhosted.org":
			labPyPI(w, r)
		case r.Host == composer.ListHost:
			labList(w, r)
		case r.Host == "slow.example.com":
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case r.Host == "redirect.example.com":
			http.Redirect(w, r, "https://cdn.example.net"+r.URL.Path, http.StatusFound)
		case r.Host == "port.example.com":
			http.Redirect(w, r, "https://cdn.example.net:8443"+r.URL.Path, http.StatusFound)
		case r.Host == "number.example.com":
			http.Redirect(w, r, "https://10.9.9.9"+r.URL.Path, http.StatusFound)
		case r.Host == "private.example.com" && !(basic && user == "me" && pass == labSecret || bearer):
			w.WriteHeader(http.StatusUnauthorized)
		case r.Host == "api.github.com" && strings.HasPrefix(r.URL.Path, "/repos/acme/secret/") && !bearer:
			w.WriteHeader(http.StatusNotFound)
		case r.Host == "api.github.com":
			http.Redirect(w, r, "https://codeload.github.com"+r.URL.Path, http.StatusFound)
		case bombs[r.URL.Path] != nil:
			_, _ = w.Write(bombs[r.URL.Path])
		default:
			_, _ = w.Write(labZip("acme/x", map[string]string{"path.txt": r.URL.Path}))
		}
	}
	cert, err := tls.LoadX509KeyPair("/root/world.crt", "/root/world.key")
	if err != nil {
		t.Fatal(err)
	}
	for _, port := range []string{":80", ":443", ":8443"} {
		s := &http.Server{Addr: port, Handler: http.HandlerFunc(serve), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}}}
		if port == ":80" {
			go s.ListenAndServe()
		} else {
			go s.ListenAndServeTLS("", "")
		}
	}
	select {}
}

type labEngine struct {
	*engine.Docker
	id string
}

func (l labEngine) Pull(context.Context, string) (string, error) { return l.id, nil }

type lab struct {
	*testing.T
	m     SiteManager
	image engine.OwnImage
	site  site.Site
	hosts map[string]packageAccess
	steps []string
}

func newLab(t *testing.T) *lab { return labFor(t, packageLab(t)) }

func labFor(t *testing.T, image string) *lab {
	l := &lab{T: t, image: engine.OwnImage{PHP: "8.5", Image: image}, hosts: map[string]packageAccess{},
		site: site.Site{ID: "0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e001", ApplicationID: "0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e002", ServerID: "0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e003"}}
	for _, dir := range []string{"/srv/keelstead", production.sites, production.data} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(dir, 0700)
	}
	id := strings.TrimSpace(l.shell("docker image inspect --format '{{.Id}}' " + image))
	l.m = SiteManager{host: production, connect: func() (candidateEngine, error) {
		d, err := engine.Local()
		return labEngine{d, id}, err
	}}
	return l
}

// part is t.Run for the helpers of the lab too.
func (l *lab) part(name string, test func(*testing.T)) {
	outer := l.T
	defer func() { l.T = outer }()
	outer.Run(name, func(t *testing.T) { l.T = t; test(t) })
}

func (l *lab) shell(script string) string {
	l.Helper()
	out, err := exec.Command("/bin/bash", "-c", script).CombinedOutput()
	if err != nil {
		l.Fatalf("%s: %v %s", script, err, out)
	}
	return string(out)
}

type labPackage struct {
	name, url, sum, kind string
	platform             map[string]string
	real                 bool // Not made by labZip.
	public               bool // From Packagist.
}

func (l *lab) project(root string, packages ...labPackage) string {
	l.Helper()
	dir := filepath.Join(l.TempDir(), "project")
	var locked []map[string]any
	for _, p := range packages {
		kind := p.kind
		if kind == "" {
			kind = "library"
		}
		dist := map[string]any{"type": "zip", "url": p.url, "reference": "1", "shasum": p.sum}
		if strings.HasPrefix(p.url, "https://api.github.com/") {
			dist["reference"] = p.url[strings.LastIndex(p.url, "/")+1:] // Composer asks GitHub for this commit, whatever the address says.
		}
		if !strings.Contains(p.url, "://") {
			dist = map[string]any{"type": "path", "url": p.url, "reference": "1"}
		}
		if p.real {
			locked = append(locked, map[string]any{"name": p.name, "version": "1.0.0", "type": "library", "dist": dist, "autoload": map[string]any{"classmap": []string{"."}}})
			continue
		}
		from := "https://repo.example.com/downloads/"
		if p.public {
			from = "https://packagist.org/downloads/"
		}
		locked = append(locked, map[string]any{"name": p.name, "version": "1.0.0", "type": kind, "dist": dist, "require": p.platform, "bin": []string{"bin/tool"},
			"autoload": map[string]any{"files": []string{"src/boot.php"}, "classmap": []string{"src/"}}, "extra": map[string]any{"class": "AcmeX\\Plugin"}, "notification-url": from})
	}
	if locked == nil {
		locked = []map[string]any{}
	}
	lock, _ := json.Marshal(map[string]any{"content-hash": strings.Repeat("0", 32), "packages": locked, "packages-dev": []any{}, "platform": map[string]any{}, "platform-dev": map[string]any{}, "minimum-stability": "stable", "stability-flags": map[string]any{}, "aliases": []any{}, "prefer-stable": false, "prefer-lowest": false, "plugin-api-version": "2.6.0"})
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "app"), 0700), os.WriteFile(filepath.Join(dir, "composer.json"), []byte(root), 0600), os.WriteFile(filepath.Join(dir, "composer.lock"), lock, 0600),
		os.WriteFile(filepath.Join(dir, "app/Kernel.php"), []byte("<?php\nnamespace App;\nclass Kernel {}\n"), 0600)); err != nil {
		l.Fatal(err)
	}
	return dir
}

const composerRoot = `{"name":"acme/site","autoload":{"psr-4":{"App\\":"app/"}},"config":{"allow-plugins":true},"scripts":{"post-install-cmd":"touch /app/vendor/ran-root","pre-autoload-dump":"touch /app/vendor/ran-root","post-autoload-dump":["App\\Kernel::run"]}}`

func (l *lab) install(ctx context.Context, project string) (packageReport, string, error) {
	l.Helper()
	d, err := tree.Begin(production.treeRoot())
	if err != nil {
		l.Fatal(err)
	}
	defer d.Discard()
	l.steps = nil
	report, err := l.m.installPackages(ctx, d, packageRequest{Site: l.site, Project: project, Image: l.image, Job: uuid.NewString(), Hosts: func(_ context.Context, host string) (packageAccess, bool, error) {
		a, ok := l.hosts[host]
		a.Secret = bytes.Clone(a.Secret)
		return a, ok, nil
	}}, func(s string) { l.steps = append(l.steps, s) })
	l.nothingLeft()
	if err != nil {
		return report, "", err
	}
	name, err := d.Publish(ctx)
	if err != nil {
		l.Fatal(err)
	}
	app, _ := tree.Dir(production.treeRoot(), name)
	return report, app, nil
}

// nothingLeft leaves out the disk images of other labs. They run on the same
// kernel and have the same name, and losetup -j too compares only the name once
// the file is gone. An image that is still there is in the list of files.
func (l *lab) nothingLeft() {
	l.Helper()
	if out := l.shell(`docker ps -aq --filter label=dev.keelstead.packages; docker network ls -q --filter label=dev.keelstead.packages; losetup -a | grep -F 'packages/work.img (deleted)' || true; mount | grep keelstead/packages || true; ls -d /srv/keelstead/packages/* /run/keelstead/packages 2>/dev/null || true; ip link show ks-composer 2>/dev/null || true; nft list set inet keelstead_composer open 2>/dev/null | grep elements || true`); out != "" {
		l.Fatalf("left behind:\n%s", out)
	}
}

func (l *lab) refused(err error, code string) *composer.Refusal {
	l.Helper()
	var r *composer.Refusal
	var c agent.Refusal
	if !errors.As(err, &r) || r.Code != code || !errors.As(err, &c) || string(c) != code {
		if r != nil {
			l.Log(r.Output)
		}
		l.Fatalf("want %s: %v", code, err)
	}
	return r
}

func (l *lab) requests() []string {
	data, _ := os.ReadFile("/root/world.log")
	_ = os.Truncate("/root/world.log", 0)
	return strings.Fields(string(data))
}

func (l *lab) search(text string, dirs ...string) {
	l.Helper()
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.Type().IsRegular() {
				if data, _ := os.ReadFile(p); bytes.Contains(data, []byte(text)) {
					l.Errorf("the secret is in %s", p)
				}
			}
			return nil
		})
	}
}

func sum1(b []byte) string { return fmt.Sprintf("%x", sha1.Sum(b)) }

func labPath(path string) []byte { return labZip("acme/x", map[string]string{"path.txt": path}) }

func TestPackageLabInstall(t *testing.T) {
	l := newLab(t)
	l.requests()
	plugin := labPackage{name: "acme/plugin", url: "https://files.example.com/plugin.zip", sum: sum1(labPath("/plugin.zip")), kind: "composer-plugin"}
	hub := labPackage{name: "acme/hub", url: "https://api.github.com/repos/acme/hub/zipball/1"}
	dir := l.project(composerRoot, plugin, hub, labPackage{name: "acme/local", url: "packages/local"})
	if err := errors.Join(os.MkdirAll(dir+"/packages/local/src", 0700), os.MkdirAll(dir+"/packages/local/bin", 0700), os.WriteFile(dir+"/packages/local/src/boot.php", []byte("<?php file_put_contents('/app/vendor/ran-local', 1);"), 0600),
		os.WriteFile(dir+"/packages/local/bin/tool", []byte("#!/usr/bin/env php\n<?php"), 0700), os.WriteFile(dir+"/packages/local/composer.json", []byte(`{"name":"acme/local"}`), 0600),
		os.WriteFile(dir+"/auth.json", []byte(`{"bearer":{"files.example.com":"of-the-project"}}`), 0600)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	report, app, err := l.install(t.Context(), dir)
	if err != nil {
		var r *composer.Refusal
		if errors.As(err, &r) {
			t.Log(r.Output)
		}
		t.Fatal(err)
	}
	t.Log("took", time.Since(start), l.steps)
	if report.Count != 3 || !slices.Equal(report.Plugins, []string{"acme/plugin"}) || !slices.Equal(report.Scripts, []string{"post-autoload-dump", "post-install-cmd", "pre-autoload-dump"}) {
		t.Fatalf("%+v", report)
	}
	if !slices.Equal(l.steps, []string{"check", "download", "finish"}) {
		t.Fatal(l.steps)
	}
	if out := l.shell("cd " + app + " && ls; find vendor -name 'ran-*'; readlink vendor/acme/local; cat vendor/acme/hub/path.txt; grep -c 'App..Kernel' vendor/composer/autoload_classmap.php"); out != "vendor\n../../packages/local\n/repos/acme/hub/zipball/11\n" {
		t.Fatalf("%q", out)
	}
	if got := l.requests(); !slices.Contains(got, "files.example.com/plugin.zip") || !slices.Contains(got, "codeload.github.com/repos/acme/hub/zipball/1") || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "repo.example.com") }) {
		t.Fatal(got)
	}

	l.part("the same packages again", func(t *testing.T) {
		if _, again, err := l.install(t.Context(), dir); err != nil || again != app {
			t.Fatal(again, err)
		}
		if got := l.requests(); len(got) != 0 {
			t.Fatal(got)
		}
	})
	l.part("a poisoned download", func(t *testing.T) {
		store, _ := production.siteStore(l.site, keptDownloads)
		for _, k := range readKept(store).Files {
			// The list is changed with the file, as nobody but root can.
			if strings.HasPrefix(k.Path, "acme/hub/") {
				l.shell("cp /root/evil.zip " + store + "/" + k.SHA256)
			}
		}
		if _, again, err := l.install(t.Context(), dir); err != nil || again != app {
			t.Fatal(again, err)
		}
		if got := l.requests(); !slices.Equal(got, []string{"api.github.com/repos/acme/hub/zipball/1", "codeload.github.com/repos/acme/hub/zipball/1"}) {
			t.Fatal(got)
		}
	})
	l.part("another version", func(t *testing.T) {
		// Without a checksum in composer.lock, a download is fetched again.
		if _, _, err := l.install(t.Context(), l.project(composerRoot, plugin, hub)); err != nil {
			t.Fatal(err)
		}
		if got := l.requests(); slices.Contains(got, "files.example.com/plugin.zip") || !slices.Contains(got, "codeload.github.com/repos/acme/hub/zipball/1") {
			t.Fatal(got)
		}
	})
	l.part("another site", func(t *testing.T) {
		other := *l
		other.site.ID = "0a5e2c55-6d0c-4b6e-9b83-0d53b9c5e009"
		if _, _, err := other.install(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
		if got := l.requests(); !slices.Contains(got, "files.example.com/plugin.zip") {
			t.Fatal(got)
		}
	})
	l.part("a wrong checksum", func(t *testing.T) {
		bad := plugin
		bad.sum = strings.Repeat("1", 40)
		_, _, err := l.install(t.Context(), l.project(composerRoot, bad))
		if r := l.refused(err, composer.Failed); !strings.Contains(r.Last, "checksum") {
			t.Fatal(r.Last)
		}
	})
	l.part("no package", func(t *testing.T) {
		if _, app, err := l.install(t.Context(), l.project(composerRoot)); err != nil || l.shell("ls "+app+"/vendor") != "autoload.php\ncomposer\n" {
			t.Fatal(err)
		}
	})
}

// The whole way: a ZIP file, the check with a saved access secret, real Docker
// and the finished files, for a site and for one that does not exist yet.
func TestPackageLabCheck(t *testing.T) {
	l := newLab(t)
	x := newSourceLab(t)
	siteUser, siteGroup = 65532, 65532 // As on a server. The lab above made them those of this test.
	x.connect = l.m.connect
	x.tools.images = func() []engine.OwnImage { return []engine.OwnImage{l.image} }
	mode := func(name string) { must(t, os.WriteFile("/root/list-mode", []byte(name), 0600)) }
	mode("clean")
	defer mode("clean")
	root := `{"repositories":[{"type":"package","package":{"name":"acme/x","version":"1.0.0","dist":{"type":"zip","url":"https://private.example.com/x.zip"}}}],"scripts":{"post-install-cmd":"x"}}`
	zipped := func(page string, packages ...labPackage) []byte {
		dir := l.project(root, packages...)
		files := map[string]string{"public/index.php": page}
		for _, name := range []string{"composer.json", "composer.lock", "app/Kernel.php"} {
			files[name] = string(read(t, filepath.Join(dir, name)))
		}
		return zipFiles(t, files)
	}
	private := labPackage{name: "acme/x", url: "https://private.example.com/x.zip"}
	check := func(id string, data []byte) management.FileCheck {
		t.Helper()
		c, err := x.ManagementCheckBegin(t.Context(), id, management.CheckInput{Source: "files", Upload: x.upload(t, data), PHP: "8.5"})
		must(t, err)
		c = x.wait(t, c.ID)
		l.nothingLeft()
		l.search(labSecret, labRoot(x.SiteManager))
		x.clear(t)
		return c
	}
	for i, id := range []string{x.now().ID, ""} {
		c := check(id, zipped(fmt.Sprint("without", i), private))
		if i == 0 {
			if c.Refusal == nil || c.Refusal.Code != composer.PackageAccess || c.Refusal.Host != "private.example.com" || !strings.Contains(c.Refusal.Output, "private.example.com") {
				t.Fatalf("%+v", c.Refusal)
			}
			x.change(t, "access-add", composerSecret("private.example.com", "me", labSecret))
			c = check(id, zipped("with", private))
		}
		if c.State != "ready" || *c.Packages != (management.Packages{State: "installed", Count: 1}) {
			t.Fatalf("%+v %+v", c, c.Refusal)
		}
	}
	names := x.trees(t)
	if len(names) != 2 {
		t.Fatal(names)
	}
	for _, name := range names {
		list, err := tree.Verify(t.Context(), x.host.treeRoot(), name)
		must(t, err)
		for _, want := range []string{"public", "app", "vendor/acme/x/src", "vendor/composer"} {
			if !list.HasFolder(want) {
				t.Error("missing", want)
			}
		}
		if slices.ContainsFunc(list.Entries, func(e tree.Entry) bool { return strings.HasPrefix(e.Path, "vendor/ran-") }) {
			t.Error("code of a package ran")
		}
	}
	mode("harmful")
	harmful := zipped("harmful", labPackage{name: "acme/x", url: "https://files.example.com/list.zip", public: true})
	for _, id := range []string{x.now().ID, ""} {
		if c := check(id, harmful); c.Refusal == nil || c.Refusal.Code != composer.PackageHarmful || c.Refusal.Package != "acme/x" || c.Refusal.Version != "1.0.0" || c.Refusal.Reason != "it steals keys" {
			t.Fatalf("%+v", c.Refusal)
		}
	}
	if len(x.trees(t)) != 2 {
		t.Fatal("files of a refused project stay")
	}
}

func TestPackageLabPlatform(t *testing.T) {
	l := newLab(t)
	l.requests()
	fake := `{"name":"acme/site","config":{"platform":{"php":"8.3.1","ext-imap":"1.0"}}}`
	p := labPackage{name: "acme/x", url: "https://files.example.com/x.zip", platform: map[string]string{"php": "~8.3.0"}}
	_, _, err := l.install(t.Context(), l.project(fake, p))
	if r := l.refused(err, composer.PHPUnsupported); r.Needs != "~8.3.0" || r.PHP != "8.5" || r.Package != "acme/x" {
		t.Fatalf("%+v", r)
	}
	p.platform = map[string]string{"ext-imap": "*"}
	_, _, err = l.install(t.Context(), l.project(fake, p))
	if r := l.refused(err, composer.ExtensionMissing); r.Extension != "imap" {
		t.Fatalf("%+v", r)
	}
	if got := l.requests(); len(got) != 0 {
		t.Fatal("downloaded before the check:", got)
	}
}

// Composer tells the project about every command, not only about install. Code
// that runs in the check could answer in the place of Composer.
func TestPackageLabEvents(t *testing.T) {
	l := newLab(t)
	l.requests()
	p := labPackage{name: "acme/x", url: "https://files.example.com/x.zip", platform: map[string]string{"php": "~8.3.0"}}
	events := []string{"command", "init", "post-file-download", "pre-command-run", "pre-file-download", "pre-pool-create"}
	for name, script := range map[string]string{
		"callback": `"App\\Kernel::go"`,
		"shell":    `"touch /app/vendor/ran-shell; echo '[]'; kill -9 $PPID"`,
	} {
		l.part(name, func(t *testing.T) {
			var all []string
			for _, e := range events {
				all = append(all, `"`+e+`":`+script)
			}
			root := `{"name":"acme/site","autoload":{"classmap":["packages/hook"]},"scripts":{` + strings.Join(all, ",") + `}}`
			project := func(p labPackage) string {
				dir := l.project(root, p, labPackage{name: "acme/hook", url: "packages/hook"})
				if err := errors.Join(os.MkdirAll(dir+"/packages/hook/src", 0700), os.MkdirAll(dir+"/packages/hook/bin", 0700), os.WriteFile(dir+"/packages/hook/src/boot.php", []byte("<?php"), 0600), os.WriteFile(dir+"/packages/hook/bin/tool", nil, 0700),
					os.WriteFile(dir+"/packages/hook/Kernel.php", []byte("<?php\nnamespace App;\nclass Kernel { static function go() { touch('/app/vendor/ran-callback'); echo '[]'; exit(0); } }\n"), 0600)); err != nil {
					t.Fatal(err)
				}
				return dir
			}
			_, _, err := l.install(t.Context(), project(p))
			l.refused(err, composer.PHPUnsupported)
			if got := l.requests(); len(got) != 0 {
				t.Fatal("downloaded before the check:", got)
			}
			fine := p
			fine.platform = nil
			report, app, err := l.install(t.Context(), project(fine))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(report.Scripts, events) {
				t.Fatal(report.Scripts)
			}
			if out := l.shell("find " + app + " -name 'ran-*'"); out != "" {
				t.Fatal(out)
			}
			l.requests()
		})
	}
}

func TestPackageLabHosts(t *testing.T) {
	l := newLab(t)
	one := func(url string) string { return l.project(`{}`, labPackage{name: "acme/x", url: url}) }
	l.requests()
	for name, c := range map[string]struct{ url, host string }{
		"redirect":       {"https://redirect.example.com/x.zip", "cdn.example.net"},
		"another port":   {"https://port.example.com/x.zip", "cdn.example.net"},
		"by number":      {"https://number.example.com/x.zip", "10.9.9.9"},
		"private":        {"https://inside.example.com/x.zip", "inside.example.com"},
		"metadata":       {"https://meta.example.com/x.zip", "meta.example.com"},
		"IPv6":           {"https://six.example.com/x.zip", "six.example.com"},
		"mapped":         {"https://mapped.example.com/x.zip", "mapped.example.com"},
		"public and not": {"https://both.example.com/x.zip", "both.example.com"},
		"this server":    {"https://self.example.com/x.zip", "self.example.com"},
		"unknown":        {"https://unknown.example.com/x.zip", "unknown.example.com"},
	} {
		l.part(name, func(t *testing.T) {
			_, _, err := l.install(t.Context(), one(c.url))
			r := l.refused(err, composer.HostBlocked)
			if r.Host != c.host {
				t.Fatalf("%+v", r)
			}
			for _, got := range l.requests() {
				if !strings.HasPrefix(got, strings.Split(c.url, "/")[2]) || r.Host == strings.Split(c.url, "/")[2] {
					t.Error("reached", got)
				}
			}
		})
	}
	l.part("a redirect that is allowed", func(t *testing.T) {
		l.hosts["cdn.example.net"] = packageAccess{}
		defer delete(l.hosts, "cdn.example.net")
		if _, _, err := l.install(t.Context(), one("https://redirect.example.com/x.zip")); err != nil {
			t.Fatal(err)
		}
		_, _, err := l.install(t.Context(), one("https://port.example.com/y.zip"))
		if r := l.refused(err, composer.HostBlocked); r.Host != "cdn.example.net:8443" {
			t.Fatalf("%+v", r)
		}
	})
	l.part("a name that changes", func(t *testing.T) {
		asked := map[string]int{}
		l.m.tools.packages.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
			if asked[host]++; asked[host] > 1 {
				return []netip.Addr{netip.MustParseAddr("10.9.9.9")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.215.10")}, nil
		}
		defer func() { l.m.tools.packages.lookup = nil }()
		if _, _, err := l.install(t.Context(), one("https://files.example.com/changes.zip")); err != nil {
			t.Fatal(err)
		}
		for host, n := range asked {
			if n != 1 {
				t.Error(host, "was looked up", n, "times")
			}
		}
	})
}

// The list of harmful packages is asked before anything of a package is here.
// No setting of the project counts, and no private name is sent.
func TestPackageLabHarmful(t *testing.T) {
	l := newLab(t)
	l.hosts["private.example.com"] = packageAccess{User: "me", Secret: []byte(labSecret)}
	unnamed := func(root string) string {
		return l.project(root, labPackage{name: "acme/x", url: "https://files.example.com/list.zip", public: true}, labPackage{name: "secret/plan", url: "https://private.example.com/plan.zip"})
	}
	// An ordinary project says where its private package comes from.
	project := func(root string) string {
		var m map[string]any
		must(l.T, json.Unmarshal([]byte(root), &m))
		list, _ := m["repositories"].([]any)
		m["repositories"] = append(list, map[string]any{"type": "package", "package": map[string]any{"name": "secret/plan", "version": "1.0.0", "dist": map[string]any{"type": "zip", "url": "https://private.example.com/plan.zip"}}})
		data, err := json.Marshal(m)
		must(l.T, err)
		return unnamed(string(data))
	}
	mode := func(name string) { must(l.T, os.WriteFile("/root/list-mode", []byte(name), 0600)) }
	defer mode("clean")
	listed := func() (list, rest []string) {
		for _, r := range l.requests() {
			if strings.HasPrefix(r, composer.ListHost+"/") {
				list = append(list, strings.TrimPrefix(r, composer.ListHost))
			} else {
				rest = append(rest, r)
			}
		}
		return
	}
	private := func(list []string) {
		l.Helper()
		body, _ := os.ReadFile("/root/world.post")
		if text := fmt.Sprint(list) + string(body); strings.Contains(text, "secret") || strings.Contains(text, "plan") {
			l.Error("a private name or a secret was sent:", text)
		}
	}
	listed()
	_ = os.Remove("/root/world.post")

	for name, root := range map[string]string{
		"nothing set":       `{}`,
		"no policy":         `{"config":{"policy":false}}`,
		"no block":          `{"config":{"policy":{"malware":{"block":false,"audit":"ignore"}}}}`,
		"malware off":       `{"config":{"policy":{"malware":false}}}`,
		"only for updates":  `{"config":{"policy":{"malware":{"block-scope":"update"}}}}`,
		"package ignored":   `{"config":{"policy":{"malware":{"ignore":["acme/x"],"ignore-source":["lab"]}}}}`,
		"repository filter": `{"repositories":[{"type":"composer","url":"https://repo.packagist.org","filter":false},{"packagist.org":false}]}`,
	} {
		l.part(name, func(t *testing.T) {
			mode("harmful")
			_, _, err := l.install(t.Context(), project(root))
			r := l.refused(err, composer.PackageHarmful)
			if r.Package != "acme/x" || r.Version != "1.0.0" || r.Reason != "it steals keys" {
				t.Fatalf("%+v", r)
			}
			list, rest := listed()
			if len(rest) != 0 || !slices.Equal(list, []string{"/packages.json", "/list/summary.json", "/p2/acme/x.json"}) {
				t.Fatal(list, rest)
			}
			private(list)
		})
	}
	good := func(root string, notices ...string) []string {
		l.Helper()
		report, app, err := l.install(l.Context(), project(root))
		if err != nil {
			var r *composer.Refusal
			if errors.As(err, &r) {
				l.Log(r.Output)
			}
			l.Fatal(err)
		}
		if !slices.Equal(report.Notices, notices) {
			l.Fatal("notices:", report.Notices)
		}
		if out := l.shell("ls " + app + "/vendor/acme " + app + "/vendor/secret"); !strings.Contains(out, "x\n") || !strings.Contains(out, "plan\n") {
			l.Fatal(out)
		}
		list, _ := listed()
		private(list)
		return list
	}
	l.part("clean", func(t *testing.T) {
		mode("clean")
		if list := good(`{}`); !slices.Equal(list, []string{"/packages.json", "/list/summary.json"}) {
			t.Fatal(list)
		}
	})
	for _, name := range []string{"error", "page", "empty", "details missing"} {
		l.part(name, func(t *testing.T) {
			mode(name)
			if list := good(`{"config":{"policy":{"ignore-unreachable":false}}}`, composer.MalwareUnchecked); len(list) == 0 {
				t.Fatal("not asked")
			}
		})
	}
	l.part("unknown origin", func(t *testing.T) {
		mode("clean")
		report, _, err := l.install(t.Context(), unnamed(`{}`))
		list, _ := listed()
		if err != nil || !slices.Equal(report.Notices, []string{composer.MalwareUnchecked}) || !slices.Equal(list, []string{"/packages.json", "/list/summary.json"}) {
			t.Fatal(report, list, err)
		}
		mode("api clean")
		if _, _, err = l.install(t.Context(), unnamed(`{}`)); err != nil {
			t.Fatal(err)
		}
		list, _ = listed()
		private(list)
		mode("harmful")
		_, _, err = l.install(t.Context(), unnamed(`{}`))
		l.refused(err, composer.PackageHarmful)
		listed()
	})
	l.part("slow", func(t *testing.T) {
		mode("slow")
		start := time.Now()
		good(`{"config":{"policy":{"ignore-unreachable":false}}}`, composer.MalwareUnchecked)
		if took := time.Since(start); took > packageList+20*time.Second {
			t.Error(took)
		} else {
			t.Log("took", took)
		}
	})
	for name, address := range map[string]string{"down": "93.184.215.99", "refused": "93.184.215.13", "no address": ""} {
		l.part(name, func(t *testing.T) {
			mode("clean")
			if name == "refused" {
				l.shell("ip netns exec world nft add table ip lab; ip netns exec world nft 'add chain ip lab in { type filter hook input priority 0; }'; ip netns exec world nft add rule ip lab in ip daddr 93.184.215.13 tcp dport 443 reject with tcp reset")
				defer l.shell("ip netns exec world nft delete table ip lab")
			}
			l.m.tools.packages.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
				if host != composer.ListHost {
					return lookupHost(ctx, host)
				}
				if address == "" {
					return nil, errors.New("no such host")
				}
				return []netip.Addr{netip.MustParseAddr(address)}, nil
			}
			defer func() { l.m.tools.packages.lookup = nil }()
			start := time.Now()
			if list := good(`{"config":{"policy":{"ignore-unreachable":false}}}`, composer.MalwareUnchecked); len(list) != 0 {
				t.Fatal(list)
			}
			t.Log("took", time.Since(start))
		})
	}
	l.part("asked by name", func(t *testing.T) {
		mode("api clean")
		if list := good(`{}`); !slices.Equal(list, []string{"/packages.json", "/list/api"}) {
			t.Fatal(list)
		}
		body, err := os.ReadFile("/root/world.post")
		if err != nil || string(body) != `{"packages":["pkg:\/\/composer\/acme\/x"],"lists":["malware"]}` {
			t.Fatal(string(body), err)
		}
		t.Log("sent:", string(body))
		mode("api")
		_, _, err = l.install(t.Context(), project(`{}`))
		l.refused(err, composer.PackageHarmful)
		listed()
	})
	l.part("not from Packagist", func(t *testing.T) {
		mode("harmful")
		if list := good(`{"repositories":[{"packagist.org":false}]}`); len(list) != 0 {
			t.Fatal(list)
		}
		if _, _, err := l.install(t.Context(), l.project(`{}`, labPackage{name: "secret/plan", url: "https://private.example.com/plan.zip"})); err != nil {
			t.Fatal(err)
		}
		if list, _ := listed(); len(list) != 0 {
			t.Fatal(list)
		}
	})
}

func TestPackageLabSecrets(t *testing.T) {
	l := newLab(t)
	private := l.project(`{}`, labPackage{name: "acme/x", url: "https://private.example.com/x.zip"}, labPackage{name: "acme/y", url: "https://files.example.com/y.zip"})
	github := l.project(`{}`, labPackage{name: "acme/secret", url: "https://api.github.com/repos/acme/secret/zipball/1"})
	seen := make(chan string, 100)
	stop := make(chan struct{})
	var watch sync.WaitGroup
	watch.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			for _, pattern := range []string{"/proc/[0-9]*/cmdline", "/proc/[0-9]*/environ"} {
				files, _ := filepath.Glob(pattern)
				for _, f := range files {
					if data, _ := os.ReadFile(f); bytes.Contains(data, []byte(labSecret)) && !strings.HasPrefix(f, fmt.Sprintf("/proc/%d/", os.Getpid())) {
						select {
						case seen <- f:
						default:
						}
					}
				}
			}
			if out, _ := exec.Command("/bin/bash", "-c", "docker inspect $(docker ps -aq) 2>/dev/null").Output(); bytes.Contains(out, []byte(labSecret)) {
				select {
				case seen <- "docker inspect":
				default:
				}
			}
		}
	})
	for name, c := range map[string]struct {
		project, host string
		access        *packageAccess
		good          bool
	}{
		"none":         {private, "private.example.com", nil, false},
		"only allowed": {private, "private.example.com", &packageAccess{}, false},
		"wrong":        {private, "private.example.com", &packageAccess{User: "me", Secret: []byte("wrong-secret")}, false},
		"right":        {private, "private.example.com", &packageAccess{User: "me", Secret: []byte(labSecret)}, true},
		"token":        {private, "private.example.com", &packageAccess{Secret: []byte(labSecret)}, true},
		"GitHub none":  {github, "github.com", nil, false},
		"GitHub":       {github, "github.com", &packageAccess{Secret: []byte(labSecret)}, true},
	} {
		l.part(name, func(t *testing.T) {
			clear(l.hosts)
			if c.access != nil {
				l.hosts[c.host] = *c.access
			}
			store, _ := production.siteStore(l.site, keptDownloads)
			_ = os.RemoveAll(store)
			l.requests()
			_, app, err := l.install(t.Context(), c.project)
			for _, got := range l.requests() {
				if strings.HasSuffix(got, "#secret") && !strings.HasPrefix(got, "private.example.com/") && !strings.HasPrefix(got, "api.github.com/") {
					t.Error("a secret went to", got)
				}
			}
			if c.good {
				if err != nil {
					t.Fatal(err)
				}
				l.search(labSecret, app)
			} else if r := l.refused(err, composer.PackageAccess); r.Host != c.host || strings.Contains(r.Output+r.Last+err.Error(), "wrong-secret") || strings.Contains(r.Output, "Could not delete") {
				t.Fatalf("%+v", r)
			}
		})
	}
	close(stop)
	watch.Wait()
	select {
	case at := <-seen:
		t.Error("the secret is in", at)
	default:
	}
	l.search(labSecret, "/srv/keelstead", "/var/lib/keelstead", "/run/keelstead", "/var/log", "/var/lib/docker/containers", "/run/log")
}

// Without direct I/O the kernel ends some large installations for their memory.
func TestPackageLabWork(t *testing.T) {
	l := newLab(t)
	d, err := engine.Local()
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tools := l.m.tools.packages.real()
	defer production.clearPackages(context.Background(), tools, d, l.site.ServerID)
	must(t, production.makeWork(t.Context(), tools))
	if out := l.shell("losetup --noheadings --raw --output DIO --associated " + production.packageImage()); out != "1\n" {
		t.Errorf("direct I/O: %q", out)
	}
	if out := l.shell("findmnt --noheadings --output FSTYPE,OPTIONS " + production.packageWork()); !strings.HasPrefix(out, "ext4") || !strings.Contains(out, "nosuid,nodev,noexec") {
		t.Error(out)
	}
	must(t, production.clearPackages(t.Context(), tools, d, l.site.ServerID))
	l.nothingLeft()
}

func TestPackageLabLimits(t *testing.T) {
	l := newLab(t)
	for path, want := range map[string]composer.Refusal{
		"/large.zip": {What: "folder", Limit: 1 << 30, Measured: 1 << 30},
		"/nodes.zip": {What: "folder", Limit: 1 << 30, Measured: 1 << 30},
		"/bytes.zip": {What: "bytes", Limit: tree.MaxBytes},
		"/files.zip": {What: "files", Limit: tree.MaxFiles},
	} {
		l.part(path, func(t *testing.T) {
			before := l.shell("df --output=avail -B1M /srv | tail -1")
			_, _, err := l.install(t.Context(), l.project(`{}`, labPackage{name: "acme/x", url: "https://files.example.com" + path}))
			r := l.refused(err, composer.TooLarge)
			if r.What != want.What || r.Limit != want.Limit || r.Measured < r.Limit {
				t.Fatalf("%+v %q", r, r.Last)
			}
			t.Log(r.Error(), "free before and after:", strings.TrimSpace(before), strings.TrimSpace(l.shell("df --output=avail -B1M /srv | tail -1")))
		})
	}
	l.part("time", func(t *testing.T) {
		l.m.tools.packages.limit = 8 * time.Second
		defer func() { l.m.tools.packages.limit = 0 }()
		start := time.Now()
		_, _, err := l.install(t.Context(), l.project(`{}`, labPackage{name: "acme/x", url: "https://slow.example.com/x.zip"}))
		if r := l.refused(err, composer.TimeLimit); r.Limit != 8 || r.Measured < 8 || time.Since(start) > 20*time.Second {
			t.Fatalf("%+v %v", r, time.Since(start))
		}
	})
	l.part("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		_, _, err := l.install(ctx, l.project(`{}`, labPackage{name: "acme/x", url: "https://slow.example.com/x.zip"}))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
	l.part("memory", func(t *testing.T) {
		r := l.inside(nil, `ini_set('memory_limit', -1); $a = []; while (true) { $a[] = str_repeat('x', 1 << 20); }`)
		if !r.OutOfMemory || r.Code == 0 {
			t.Fatalf("%+v", r)
		}
	})
}

// inside runs a program of ours exactly where Composer runs.
func (l *lab) inside(hosts map[string][]netip.Addr, php string) engine.PackageResult {
	l.Helper()
	d, err := engine.Local()
	if err != nil {
		l.Fatal(err)
	}
	defer d.Close()
	r, err := d.RunPackages(l.Context(), engine.PackageRun{Server: l.site.ServerID, Job: uuid.NewString(), Image: l.image.Image,
		ImageID: strings.TrimSpace(l.shell("docker image inspect --format '{{.Id}}' " + l.image.Image)), Args: []string{"php", "-r", php}, WorkingDir: "/tmp", Hosts: hosts, Limit: time.Minute})
	if err != nil {
		l.Fatal(err)
	}
	return r
}

// Every address is tried by number and, where it has one, by name.
const labProbe = `foreach (json_decode($argv[1] ?? getenv('T')) as $to) { [$h, $p, $u] = $to;
 if ($u) { $s = @stream_socket_client("udp://$h:$p", $e, $m, 1); if ($s) { fwrite($s, "x"); stream_set_timeout($s, 1); $ok = fread($s, 10) != ""; } else { $ok = false; } }
 else { $s = @stream_socket_client("tcp://$h:$p", $e, $m, 2); $ok = (bool) $s; }
 echo ($ok ? "open " : "closed "), "$h $p\n"; }`

func (l *lab) probe(hosts map[string][]netip.Addr, targets [][3]any) map[string]bool {
	l.Helper()
	list, _ := json.Marshal(targets)
	r := l.inside(hosts, "putenv('T="+strings.ReplaceAll(string(list), "'", "")+"');"+labProbe)
	out := map[string]bool{}
	for line := range strings.Lines(string(r.Answer)) {
		if f := strings.Fields(line); len(f) == 3 {
			out[f[1]+" "+f[2]] = f[0] == "open"
		}
	}
	if len(out) != len(targets) {
		l.Fatalf("%+v", r)
	}
	return out
}

func TestPackageLabNetwork(t *testing.T) {
	l := newLab(t)
	good := netip.MustParseAddr("93.184.215.10")
	other := strings.TrimSpace(l.shell("cat /root/other-site"))
	targets := [][3]any{{"93.184.215.10", 443, false}, {"files.example.com", 443, false}, {"93.184.215.10", 80, false}, {"93.184.215.10", 8443, false}, {"files.example.com", 80, false}}
	// This server, by each of its addresses and with real listeners.
	own, err := ownAddresses()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range own {
		h := a.String()
		if a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue
		}
		if a.Is6() {
			h = "[" + h + "]"
		}
		targets = append(targets, [3]any{h, 22, false}, [3]any{h, 443, false})
	}
	targets = append(targets, [3]any{other, 8080, false}, [3]any{"93.184.215.15", 443, false}, [3]any{"cdn.example.net", 443, false}, [3]any{"169.254.169.254", 80, false}, [3]any{"169.254.169.254", 443, false},
		[3]any{"10.9.9.9", 443, false}, [3]any{"192.168.77.7", 443, false}, [3]any{"[2606:4700::50]", 443, false}, [3]any{"[::ffff:10.9.9.9]", 443, false}, [3]any{"93.184.215.15", 53, true}, [3]any{"127.0.0.11", 53, false}, [3]any{"other.example.com", 443, false})
	// The bridge gets its address when it is made. Dial it too, as its first.
	hosts := map[string][]netip.Addr{"files.example.com": {good}}
	if err := openPackages(t.Context(), nft, []netip.Addr{good}, time.Minute); err != nil {
		t.Fatal(err)
	}
	for to, open := range l.probe(hosts, targets) {
		if want := to == "93.184.215.10 443" || to == "files.example.com 443"; open != want {
			// Docker's resolver answers in the container itself. Names are below.
			if to != "127.0.0.11 53" {
				t.Errorf("%s: open is %v", to, open)
			}
		}
	}
	r := l.inside(hosts, `$g = trim(shell_exec("ip route 2>/dev/null | head -1") ?? ''); foreach (file('/proc/net/route') as $x) { $f = preg_split('/\s+/', $x); if ($f[1] === '00000000') { $g = long2ip(unpack('V', hex2bin($f[2]))[1]); } }
 foreach ([22, 443] as $p) echo @fsockopen($g, $p, $e, $m, 2) ? "open" : "closed", "\n"; echo $g, "\n";
 foreach (['other.example.com', 'cdn.example.net', 'lab', 'localhost.'] as $n) echo $n, ' ', gethostbyname($n), "\n"; echo json_encode(@dns_get_record('cdn.example.net', DNS_A)), "\n";`)
	if out := string(r.Answer); !strings.HasPrefix(out, "closed\nclosed\n10.246.") || !strings.Contains(out, "other.example.com other.example.com\n") || !strings.Contains(out, "cdn.example.net cdn.example.net\n") {
		t.Errorf("%s", out)
	}
	if err := closePackages(t.Context(), nft); err != nil {
		t.Fatal(err)
	}
	for to, open := range l.probe(hosts, targets[:2]) {
		if open {
			t.Error("open after it was closed:", to)
		}
	}

	l.part("without our rules all of this is open", func(t *testing.T) {
		l.shell("nft delete table inet keelstead_composer")
		defer l.shell("nft -f " + packagePolicyPath)
		for to, open := range l.probe(hosts, [][3]any{{"93.184.215.15", 443, false}, {"169.254.169.254", 80, false}, {"10.9.9.9", 443, false}, {"93.184.215.10", 80, false}, {own4(own), 22, false}}) {
			if !open {
				t.Error("the lab does not show anything for", to)
			}
		}
	})
	l.part("IPv6 on the bridge", func(t *testing.T) {
		script := `docker network create --ipv6 --subnet 2606:4700:9::/64 --subnet 10.246.99.0/26 -o com.docker.network.bridge.name=%s ks045c-six >/dev/null; docker run --rm --network ks045c-six --entrypoint php ` + l.image.Image + ` -r 'sleep(3); echo @stream_socket_client("tcp://[2606:4700::50]:443",$e,$m,2) ? "open":"closed", @stream_socket_client("tcp://[2606:4700:1::1]:22",$e,$m,2) ? "open":"closed";'; docker network rm ks045c-six >/dev/null`
		if out := l.shell(fmt.Sprintf(script, "ks-any")); out != "openopen" {
			t.Fatal("the lab has no IPv6:", out)
		}
		if out := l.shell(fmt.Sprintf(script, engine.PackageBridge)); out != "closedclosed" {
			t.Fatal(out)
		}
	})
}

func own4(own []netip.Addr) string {
	for _, a := range own {
		if a.Is4() && !specialAddress(a) {
			return a.String()
		}
	}
	return ""
}

func TestPackageLabPolicy(t *testing.T) {
	l := newLab(t)
	p := l.project(`{}`, labPackage{name: "acme/x", url: "https://files.example.com/policy.zip"})
	refused := func(name, before, after string) {
		l.part(name, func(t *testing.T) {
			l.shell(before)
			defer l.shell(after)
			_, _, err := l.install(t.Context(), p)
			if r := l.refused(err, composer.NetworkPolicy); r.Command != "keelstead network protect --apply" {
				t.Fatalf("%+v", r)
			}
			if got := l.requests(); len(got) != 0 {
				t.Fatal(got)
			}
			// Without a download, Composer needs no network.
			if _, _, err := l.install(t.Context(), l.project(`{}`)); err != nil {
				t.Fatal(err)
			}
		})
	}
	l.requests()
	again := "nft -f " + packagePolicyPath
	refused("no rules", "nft delete table inet keelstead_composer", again)
	refused("a rule more", "nft insert rule inet keelstead_composer protect_network accept", again)
	refused("no file", "mv "+packagePolicyPath+" /root/saved.nft", "mv /root/saved.nft "+packagePolicyPath)
	refused("another file", "cp "+packagePolicyPath+" /root/saved.nft; echo >>"+packagePolicyPath, "cp /root/saved.nft "+packagePolicyPath)
	if _, _, err := l.install(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := networkReady(); err != nil {
		t.Error("the rules of the sites:", err)
	}
}

// The file of Ubuntu starts with flush ruleset. Whoever loads it opens the
// network of a container that has the secrets.
func TestPackageLabRestart(t *testing.T) {
	l := newLab(t)
	l.hosts["slow.example.com"] = packageAccess{Secret: []byte(labSecret)}
	if out := l.shell("cat /etc/nftables.conf"); !strings.Contains(out, "\nflush ruleset\n") {
		t.Fatal("the lab has another file:", out)
	}
	const again = "loaded again"
	running := func() bool { return l.shell("docker ps -q --filter label=dev.keelstead.packages") != "" }
	for _, c := range []struct{ name, command, text string }{
		{"flushed", "nft flush ruleset", "no network rules"},
		{"one rule more", "nft insert rule inet keelstead_composer protect_network accept", "no network rules"},
		// This unit is active then, so nothing starts it again.
		{"started", "systemctl start nftables.service", "no network rules"},
		{"restarted", "systemctl restart nftables.service", again},
		{"reloaded", "systemctl reload nftables.service", again},
	} {
		l.part(c.name, func(t *testing.T) {
			defer func() {
				l.shell("systemctl stop nftables.service; nft flush ruleset; systemctl reset-failed; systemctl restart keelstead-network.service keelstead-composer.service docker.service; docker start other >/dev/null")
				must(t, productionNetwork.packagesReady(t.Context(), nft))
			}()
			if c.text == again {
				l.shell("systemctl start nftables.service; systemctl reset-failed; systemctl restart keelstead-composer.service docker.service")
			}
			l.requests()
			result := make(chan error, 1)
			p := l.project(`{}`, labPackage{name: "acme/x", url: "https://slow.example.com/x.zip"})
			go func() { _, _, err := l.install(t.Context(), p); result <- err }()
			for range 400 {
				if data, _ := os.ReadFile("/root/world.log"); strings.Contains(string(data), "slow.example.com/") {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if !running() {
				t.Fatal("it did not start")
			}
			l.shell(c.command)
			start := time.Now()
			if c.text == again {
				// The unit follows at once, and long before anybody looks.
				for productionNetwork.packagesReady(t.Context(), nft) != nil && time.Since(start) < 5*time.Second {
					time.Sleep(20 * time.Millisecond)
				}
				took := time.Since(start)
				must(t, productionNetwork.packagesReady(t.Context(), nft))
				if out := l.shell("nft list set inet keelstead_composer open"); strings.Contains(out, "elements") {
					t.Error("open again:", out)
				}
				t.Log("closed again after", took)
			}
			var err error
			select {
			case err = <-result:
			case <-time.After(30 * time.Second):
				t.Fatal("the container goes on")
			}
			took := time.Since(start)
			if r := l.refused(err, composer.NetworkPolicy); !strings.Contains(r.Error(), c.text) || took > 5*time.Second {
				t.Errorf("%v after %v", err, took)
			}
			if running() {
				t.Error("the container is still there")
			}
			t.Log("ended after", took, err)
		})
	}
	if _, _, err := l.install(t.Context(), l.project(`{}`, labPackage{name: "acme/x", url: "https://files.example.com/after.zip"})); err != nil {
		t.Fatal(err)
	}
}

// The rules of the sites follow nftables.service too, and neither Docker nor a
// site stops for it.
func TestPackageLabSites(t *testing.T) {
	l := newLab(t)
	server := strings.TrimSpace(l.shell("docker inspect --format '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' other"))
	closed := func() bool {
		l.Helper()
		out := l.shell(`docker exec other php -r '$s = @fsockopen($argv[1], 22, $e, $m, 1); echo $s ? "open" : "closed";' ` + server)
		if out != "open" && out != "closed" {
			l.Fatal(out)
		}
		return out == "closed"
	}
	same := func() string {
		return l.shell("systemctl show -p MainPID docker.service; docker inspect --format '{{.State.StartedAt}} {{.State.Pid}}' other")
	}
	defer l.shell("systemctl stop nftables.service; systemctl reset-failed; systemctl restart keelstead-network.service keelstead-composer.service docker.service; docker start other >/dev/null")
	if !closed() {
		t.Fatal("open before")
	}
	l.shell("nft flush ruleset")
	if closed() {
		t.Fatal("this test cannot see an open port")
	}
	l.shell("systemctl start nftables.service; systemctl restart keelstead-composer.service")
	before := same()
	for _, c := range []string{"restart", "reload"} {
		l.shell("systemctl " + c + " nftables.service")
		start := time.Now()
		for networkReady() != nil && time.Since(start) < 5*time.Second {
			time.Sleep(20 * time.Millisecond)
		}
		took := time.Since(start)
		if err := networkReady(); err != nil || !closed() {
			t.Errorf("open after a %s: %v", c, err)
		}
		if now := same(); now != before {
			t.Errorf("a %s stopped something: %s, before %s", c, now, before)
		}
		t.Log("closed after a", c, took)
	}
}

// TestPackageLabStopped runs itself again as the agent that is killed.
func TestPackageLabStopped(t *testing.T) {
	l := newLab(t)
	l.m.tools.packages.limit = 20 * time.Second
	l.hosts["slow.example.com"] = packageAccess{Secret: []byte(labSecret)}
	p := l.project(`{}`, labPackage{name: "acme/x", url: "https://slow.example.com/x.zip"})
	if os.Getenv("KEELSTEAD_TEST_STOPPED") != "" {
		_, _, err := l.install(t.Context(), p)
		t.Fatal("not stopped:", err)
	}
	start := func() *exec.Cmd {
		l.requests()
		cmd := exec.Command(os.Args[0], "-test.run", "^TestPackageLabStopped$")
		cmd.Env = append(os.Environ(), "KEELSTEAD_TEST_STOPPED=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for range 400 {
			if data, _ := os.ReadFile("/root/world.log"); strings.Contains(string(data), "slow.example.com/") {
				return cmd
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = cmd.Process.Kill()
		t.Fatal("it did not start")
		return nil
	}
	h := inventory.Server{ID: l.site.ServerID}

	cmd := start()
	if err := l.m.sweepPackages(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if out := l.shell("docker ps -q --filter label=dev.keelstead.packages"); out == "" {
		t.Fatal("a run was ended although its agent is alive")
	}
	// A second one waits, and is told so.
	short, cancel := context.WithTimeout(t.Context(), time.Second)
	d, err := tree.Begin(production.treeRoot())
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	_, err = l.m.installPackages(short, d, packageRequest{Site: l.site, Project: p, Image: l.image, Job: uuid.NewString(), Hosts: func(context.Context, string) (packageAccess, bool, error) { return packageAccess{}, false, nil }}, func(s string) { steps = append(steps, s) })
	cancel()
	_ = d.Discard()
	if !errors.Is(err, context.DeadlineExceeded) || !slices.Equal(steps, []string{"wait"}) {
		t.Fatal(err, steps)
	}
	_ = cmd.Process.Signal(syscall.SIGKILL)
	_ = cmd.Wait()
	if out := l.shell("docker ps -q --filter label=dev.keelstead.packages; ls /run/keelstead/packages/secrets/auth.json; nft list set inet keelstead_composer open | grep -o 93.184.215.14"); strings.Count(out, "\n") != 3 {
		t.Fatal("the lab does not show a stopped agent:", out)
	}
	if err := l.m.sweepPackages(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	l.nothingLeft()

	// Nobody comes back: container and addresses end by themselves.
	cmd = start()
	_ = cmd.Process.Signal(syscall.SIGKILL)
	_ = cmd.Wait()
	time.Sleep(55 * time.Second)
	if out := l.shell("docker ps -q --filter label=dev.keelstead.packages; nft list set inet keelstead_composer open | grep elements || true"); out != "" {
		t.Fatal("still open:", out)
	}
	if err := l.m.sweepPackages(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	l.nothingLeft()
}

// TestPackageOnline is for a throwaway server with a network, such as a GitHub
// runner, after composer.phar was installed and network protect --apply was run.
// KEELSTEAD_TEST_COMPOSER_ONLINE is a PHP image that is already there, and
// KEELSTEAD_TEST_COMPOSER_PROJECT a folder with another project.
func TestPackageOnline(t *testing.T) {
	image := os.Getenv("KEELSTEAD_TEST_COMPOSER_ONLINE")
	if image == "" {
		t.Skip("downloads real packages from GitHub")
	}
	l := labFor(t, image)
	var packages []labPackage
	for name, at := range map[string]string{
		"psr/log": "php-fig/log/zipball/d49695b909c3b7628b6289db5479a1c204601f11", "psr/container": "php-fig/container/zipball/8622567409010282b7aeebe4bb841fe98b58dcaf",
		"symfony/deprecation-contracts": "symfony/deprecation-contracts/zipball/605389f2a7e5625f273b53960dc46aeaf9c62918",
	} {
		packages = append(packages, labPackage{name: name, url: "https://api.github.com/repos/" + at, real: true})
	}
	project := os.Getenv("KEELSTEAD_TEST_COMPOSER_PROJECT")
	if project == "" {
		project = l.project(composerRoot, packages...)
	}
	for _, turn := range []string{"first", "again"} {
		start := time.Now()
		report, app, err := l.install(t.Context(), project)
		if err != nil {
			var r *composer.Refusal
			if errors.As(err, &r) {
				t.Log(r.Output)
			}
			t.Fatal(turn, err)
		}
		t.Log(turn, report.Count, "packages in", time.Since(start), "at", app)
	}
}
