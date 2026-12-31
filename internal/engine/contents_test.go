// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

var ownImage = "registry.test/php@sha256:" + strings.Repeat("a", 64)

func publishImages(t *testing.T, images ...OwnImage) {
	t.Helper()
	real := phpImages
	phpImages = images
	t.Cleanup(func() { phpImages = real })
}

// filesSite is a version from files with every kind of folder.
func filesSite() site.Site {
	list := site.Contents{Mounts: []site.Mount{
		{Source: "/srv/files/one/app", Target: "/app"},
		{Source: "/srv/site/kept/storage", Target: "/app/storage", Writable: true},
		{Source: "/srv/site/made/key/bootstrap+cache", Target: "/app/bootstrap/cache", Writable: true},
		{Source: site.Socket, Target: site.Socket},
	}, Values: []string{site.VisitorVariable + "=/storage /storage/*"}}
	c := site.Candidate{ID: versionID, Image: ownImage, ImageID: "verified", ContainerID: "web", Port: 20000, Folder: "public",
		Tree: site.Tree{Files: strings.Repeat("1", 64), Folders: "[]", Contents: list.Encode()}}
	return site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Type: "php", Port: 8080}, Repository: "registry.test/php", Candidate: c, Active: c}
}

// made is the container that Docker makes of these options.
func made(id string, o client.ContainerCreateOptions) container.InspectResponse {
	raw, _ := json.Marshal(container.InspectResponse{ID: id, Name: "/" + o.Name, Image: "verified", Config: o.Config, HostConfig: o.HostConfig, State: &container.State{Running: true, Status: "running"}})
	var c container.InspectResponse
	if err := json.Unmarshal(raw, &c); err != nil {
		panic(err)
	}
	for _, m := range o.HostConfig.Mounts {
		c.Mounts = append(c.Mounts, container.MountPoint{Type: m.Type, Source: m.Source, Destination: m.Target, RW: !m.ReadOnly})
	}
	return c
}

var tampered = map[string]func(*container.InspectResponse){
	"a missing folder": func(c *container.InspectResponse) {
		c.Mounts, c.HostConfig.Mounts = c.Mounts[1:], c.HostConfig.Mounts[1:]
	},
	"a folder that Docker did not mount": func(c *container.InspectResponse) { c.Mounts = c.Mounts[1:] },
	"an extra folder": func(c *container.InspectResponse) {
		c.HostConfig.Mounts = append(c.HostConfig.Mounts, mount.Mount{Type: mount.TypeBind, Source: "/srv", Target: "/x"})
		c.Mounts = append(c.Mounts, container.MountPoint{Type: mount.TypeBind, Source: "/srv", Destination: "/x"})
	},
	"an extra bind":   func(c *container.InspectResponse) { c.HostConfig.Binds = []string{"/srv:/x"} },
	"an extra volume": func(c *container.InspectResponse) { c.HostConfig.VolumesFrom = []string{"other"} },
	"an extra mount that nobody asked for": func(c *container.InspectResponse) {
		c.Mounts = append(c.Mounts, container.MountPoint{Type: mount.TypeVolume, Destination: "/x", RW: true})
	},
	"another tmpfs": func(c *container.InspectResponse) { c.HostConfig.Tmpfs["/app/vendor"] = "rw" },
	"other files": func(c *container.InspectResponse) {
		i := slices.IndexFunc(c.HostConfig.Mounts, func(m mount.Mount) bool { return m.Target == "/app" })
		c.HostConfig.Mounts[i].Source, c.Mounts[i].Source = "/srv/files/two/app", "/srv/files/two/app"
	},
	"writable files": func(c *container.InspectResponse) {
		i := slices.IndexFunc(c.HostConfig.Mounts, func(m mount.Mount) bool { return m.Target == "/app" })
		c.HostConfig.Mounts[i].ReadOnly, c.Mounts[i].RW = false, true
	},
	"files that Docker made writable": func(c *container.InspectResponse) {
		i := slices.IndexFunc(c.Mounts, func(m container.MountPoint) bool { return m.Destination == "/app" })
		c.Mounts[i].RW = true
	},
	"another option": func(c *container.InspectResponse) {
		c.HostConfig.Mounts[0].BindOptions = &mount.BindOptions{Propagation: mount.PropagationShared}
	},
	"a writable system": func(c *container.InspectResponse) { c.HostConfig.ReadonlyRootfs = false },
	"another start":     func(c *container.InspectResponse) { c.Config.WorkingDir = "/tmp" },
	"no visitor rule": func(c *container.InspectResponse) {
		c.Config.Env = slices.DeleteFunc(c.Config.Env, func(v string) bool { return strings.HasPrefix(v, site.VisitorVariable) })
	},
	"a second visitor rule": func(c *container.InspectResponse) { c.Config.Env = append(c.Config.Env, site.VisitorVariable+"=/x") },
}

func TestContentsInEveryContainer(t *testing.T) {
	s := filesSite()
	env := site.Environment{Values: []string{"APP_ENV=production"}, UploadDir: "/enabled/later"}
	web := func() container.InspectResponse {
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, env)
		if err := errors.Join(applyFolder(s, &o, "/app/public"), applyContents(s, &o)); err != nil {
			t.Fatal(err)
		}
		c := made("web", o)
		c.NetworkSettings = &container.NetworkSettings{Ports: network.PortMap{backend(s): {{HostIP: netip.MustParseAddr("127.0.0.1"), HostPort: "20000"}}}}
		return c
	}
	process := func(p site.Process) func() container.InspectResponse {
		return func() container.InspectResponse {
			o := processOptions(s, p, env, "bridge")
			if err := applyContents(s, &o); err != nil {
				t.Fatal(err)
			}
			return made("process", o)
		}
	}
	worker := site.Process{Role: "worker", Generation: "one", Args: []string{"php", "artisan", "queue:work"}, GraceSeconds: 30}
	scheduler := site.Process{Role: "scheduler", Generation: "one", Args: []string{"php", "artisan", "schedule:work"}, GraceSeconds: 30}
	run := oneRun()
	own := run.own(s)
	own.Candidate.ContainerID = "run"
	command := func() container.InspectResponse {
		o := runOptions(s, run, env, "bridge")
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		return made("run", o)
	}
	for name, kind := range map[string]struct {
		make  func() container.InspectResponse
		check func(container.InspectResponse) error
	}{
		"web": {web, func(c container.InspectResponse) error { _, err := runtimeState(s, c); return err }},
		"stopped": {func() container.InspectResponse {
			c := web()
			c.State = &container.State{Status: "exited"}
			return c
		}, func(c container.InspectResponse) error { _, err := runtimeState(s, c); return err }},
		"address":   {web, func(c container.InspectResponse) error { _, err := binding(s, c); return err }},
		"worker":    {process(worker), func(c container.InspectResponse) error { _, err := processState(s, worker, c); return err }},
		"scheduler": {process(scheduler), func(c container.InspectResponse) error { _, err := processState(s, scheduler, c); return err }},
		"command":   {command, func(c container.InspectResponse) error { return verifyRun(own, c, "bridge") }},
	} {
		good := kind.make()
		if err := kind.check(good); err != nil {
			t.Fatal(name, err)
		}
		if len(good.HostConfig.Mounts) != 4 || good.Config.WorkingDir != "/app" || slices.ContainsFunc(good.Mounts, func(m container.MountPoint) bool { return m.Destination == "/uploads" }) {
			t.Error(name, good.HostConfig.Mounts)
		}
		for change, apply := range tampered {
			c := kind.make()
			apply(&c)
			if kind.check(c) == nil {
				t.Errorf("%s: accepted %s", name, change)
			}
		}
	}
	// Without its list a version cannot start or be checked.
	s.Candidate.Tree.Contents = ""
	o := createOptions(s, "bridge", "20000")
	if applyContents(s, &o) == nil || verifyContents(s, made("web", o)) == nil {
		t.Fatal("used a version without a saved list")
	}
}

// A finished image gets exactly the options it had before.
func TestContentsLeaveImagesAlone(t *testing.T) {
	s := filesSite()
	s.Candidate.Tree = site.Tree{}
	env := site.Environment{Values: []string{"PHPRC=/uploads"}, UploadDir: "/uploads", Postgres: true}
	o := createOptions(s, "bridge", "20000")
	applyEnvironment(&o, env)
	before, _ := json.Marshal(o)
	if err := applyContents(s, &o); err != nil {
		t.Fatal(err)
	}
	if after, _ := json.Marshal(o); string(after) != string(before) {
		t.Fatal(string(after))
	}
	if err := verifyContents(s, container.InspectResponse{}); err != nil {
		t.Fatal(err)
	}
}

func TestReservedInContents(t *testing.T) {
	s := filesSite()
	for name, want := range map[string]error{"PHP_INI_SCAN_DIR": site.FilesSetting, "PHPRC": site.FilesSetting, site.VisitorVariable: site.FolderSetting, "FRANKENPHP_CONFIG": site.FolderSetting} {
		o := createOptions(s, "bridge", "20000")
		applyEnvironment(&o, site.Environment{Values: []string{name + "=x"}})
		if err := applyContents(s, &o); !errors.Is(err, want) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
	}
	// What an addition sets, a site cannot set as well.
	list, err := s.Candidate.SavedContents()
	if err != nil {
		t.Fatal(err)
	}
	list.Values = append(list.Values, "TMPDIR=/keelstead/tmp")
	s.Candidate.Tree.Contents = list.Encode()
	o := createOptions(s, "bridge", "20000")
	applyEnvironment(&o, site.Environment{Values: []string{"TMPDIR=/uploads"}})
	if err := applyContents(s, &o); !errors.Is(err, site.FilesSetting) || !strings.Contains(err.Error(), "TMPDIR") {
		t.Fatal(err)
	}
}

// changedDocker answers with a container that was changed after it was made.
type changedDocker struct {
	*testing.T
	container container.InspectResponse
	started   bool
}

func (f *changedDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/start"):
		f.started = true
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/json") && strings.Contains(r.URL.Path, "/containers/"):
		_ = json.NewEncoder(w).Encode(f.container)
	default:
		f.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	}
}

func TestChangedContainerNeverStarts(t *testing.T) {
	s := filesSite()
	o := createOptions(s, "bridge", "20000")
	if err := errors.Join(applyFolder(s, &o, "/app/public"), applyContents(s, &o)); err != nil {
		t.Fatal(err)
	}
	memory, real := filepath.Join(t.TempDir(), "meminfo"), meminfo
	if err := os.WriteFile(memory, []byte("MemTotal: 8000000 kB\nMemAvailable: 8000000 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meminfo = memory
	t.Cleanup(func() { meminfo = real })
	for name, apply := range tampered {
		f := &changedDocker{T: t, container: made("web", o)}
		srv := httptest.NewServer(f)
		api, err := client.New(client.WithHost(srv.URL), client.WithAPIVersion("1.52"))
		if err != nil {
			t.Fatal(err)
		}
		d := &Docker{api: api}
		if err = d.Start(t.Context(), s); err != nil || !f.started {
			t.Fatal(err)
		}
		f.started = false
		apply(&f.container)
		if err = d.Start(t.Context(), s); !errors.Is(err, ErrContents) || f.started {
			t.Errorf("started with %s: %v", name, err)
		}
		if _, err = d.Binding(t.Context(), s); err == nil {
			t.Errorf("adopted with %s", name)
		}
		if state, err := d.Inspect(t.Context(), s); err == nil {
			t.Errorf("reported %q with %s", state.State, name)
		}
		srv.Close()
	}
}

// The end of a run belongs to its record. Whoever reads it or stops the run may
// know only the site, and that has another version waiting by then.
func TestRunOfAnotherVersion(t *testing.T) {
	f, d, s := newCommandDocker(t)
	files := filesSite()
	s.Type, s.Candidate.Folder, s.Candidate.Tree = "php", "public", files.Candidate.Tree
	waiting := s
	waiting.Candidate = site.Candidate{ID: "waiting", Image: s.Candidate.Image, ImageID: "other", Folder: "public",
		Tree: site.Tree{Files: strings.Repeat("2", 64), Folders: "[]", Contents: site.Contents{Mounts: []site.Mount{{Source: "/srv/files/two/app", Target: "/app"}}}.Encode()}}
	begin := func() CommandRun {
		t.Helper()
		run := oneRun()
		o := runOptions(s, run, pathOnly, "bridge-id")
		if err := applyContents(s, &o); err != nil {
			t.Fatal(err)
		}
		id := "id-" + o.Name
		c := made(id, o)
		c.State.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
		f.live[id], f.end[id] = &c, make(chan struct{})
		return run
	}
	run := begin()
	if r, err := d.InspectCommand(t.Context(), waiting, run); err != nil || r.State != CommandRunning {
		t.Fatal(r, err)
	}
	if r, err := d.StopCommand(t.Context(), waiting, run); err != nil || r.State != CommandDone {
		t.Fatal(r, err)
	}
	if r, err := d.WaitCommand(t.Context(), waiting, run); err != nil || r.State != CommandDone {
		t.Fatal(r, err)
	}
	if _, _, err := d.CommandOutput(t.Context(), waiting, run, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveCommand(t.Context(), waiting, run); err != nil || len(f.live) != 0 {
		t.Fatal(err, f.live)
	}
	run = begin()
	waiting.ID = "another"
	if _, err := d.InspectCommand(t.Context(), waiting, run); !errors.Is(err, errCommandOwner) {
		t.Fatal(err)
	}
	if _, err := d.StopCommand(t.Context(), waiting, run); !errors.Is(err, errCommandOwner) || !f.live["id-keelstead-"+run.ID].State.Running {
		t.Fatal(err)
	}
}

// newDocker makes a network and a container. It can lose the folders, as a
// Docker that ignored them would.
type newDocker struct {
	*testing.T
	options client.ContainerCreateOptions
	lose    bool
}

func (f *newDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path[strings.Index(r.URL.Path[1:], "/")+1:]
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case path == "/networks":
		write([]any{})
	case path == "/networks/create":
		write(map[string]any{"Id": "bridge"})
	case path == "/containers/create":
		var body struct {
			container.Config
			HostConfig *container.HostConfig
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.Error(err)
		}
		f.options = client.ContainerCreateOptions{Name: r.URL.Query().Get("name"), Config: &body.Config, HostConfig: body.HostConfig}
		write(map[string]any{"Id": "web"})
	case path == "/containers/web/json":
		c := made("web", f.options)
		if f.lose {
			c.Mounts = nil
		}
		write(c)
	default:
		f.Errorf("unexpected request %s %s", r.Method, path)
	}
}

func TestCreateFromFiles(t *testing.T) {
	if _, err := os.Stat("/usr/sbin/ip"); err != nil {
		t.Skip("a new network needs the routes of Linux")
	}
	s := filesSite()
	s.Domain, s.Health = "shop.test", "/"
	s.Active = site.Candidate{}
	memory, real := filepath.Join(t.TempDir(), "meminfo"), meminfo
	if err := os.WriteFile(memory, []byte("MemTotal: 8000000 kB\nMemAvailable: 8000000 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meminfo = memory
	t.Cleanup(func() { meminfo = real })
	f := &newDocker{T: t}
	srv := httptest.NewServer(f)
	defer srv.Close()
	api, err := client.New(client.WithHost(srv.URL), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	d := &Docker{api: api}
	if _, err = d.Create(t.Context(), s, site.Environment{UploadDir: "/enabled/later"}); err != nil {
		t.Fatal(err)
	}
	if o := f.options; len(o.HostConfig.Mounts) != 4 || !slices.Contains(o.Config.Env, "SERVER_ROOT=/app/public") || !slices.Contains(o.Config.Env, site.VisitorVariable+"=/storage /storage/*") {
		t.Fatalf("%+v %+v", o.HostConfig.Mounts, o.Config.Env)
	}
	f.lose = true
	if _, err = d.Create(t.Context(), s, site.Environment{}); !errors.Is(err, ErrContents) {
		t.Fatal(err)
	}
}

func TestWorkersFromFiles(t *testing.T) {
	s := filesSite()
	for _, role := range []string{"worker", "scheduler"} {
		o, dir, err := (&Docker{}).workerOptions(t.Context(), s, site.Process{Role: role, Args: []string{"php", "artisan"}}, site.Environment{UploadDir: "/enabled/later"}, "bridge")
		if err != nil || dir != "/app" || len(o.HostConfig.Mounts) != 4 {
			t.Fatal(role, err, dir, o.HostConfig.Mounts)
		}
	}
}

func TestStartCommandFromFiles(t *testing.T) {
	f, d, s := newCommandDocker(t)
	files := filesSite()
	s.Type, s.Candidate.Folder, s.Candidate.Tree = "php", "public", files.Candidate.Tree
	// This stand-in reports no mounts, as a Docker that ignored them would.
	if err := d.StartCommand(t.Context(), s, pathOnly, oneRun()); !errors.Is(err, ErrContents) {
		t.Fatal(err)
	}
	for _, c := range f.live {
		if c.State.Running || len(c.HostConfig.Mounts) != 4 {
			t.Fatal(c.State, c.HostConfig.Mounts)
		}
	}
}

// The list that the release carries. A site from files runs only these images.
func TestPublishedPHPImages(t *testing.T) {
	entry := regexp.MustCompile(`^ghcr\.io/keelstead/php@sha256:[0-9a-f]{64}$`)
	seen, newest := map[string]bool{}, map[string]string{}
	for _, p := range PHPImages() {
		if !entry.MatchString(p.Image) || seen[p.Image] || !strings.HasPrefix(p.Version, p.PHP+".") || !ownPHP(p.Image) {
			t.Error("wrong entry", p)
		}
		for _, day := range []string{p.Built, p.Support} {
			if _, err := time.Parse(time.DateOnly, day); err != nil {
				t.Error(p.Image, err)
			}
		}
		if last := newest[p.PHP]; last != "" && last < p.Built {
			t.Error("an older image is in front of", p)
		}
		seen[p.Image], newest[p.PHP] = true, p.Built
	}
	if len(PHPImages()) != len(phpImages) || newest["8.4"] == "" || newest["8.5"] == "" || newest["8.6"] == "" {
		t.Fatal("a PHP version has no image", PHPImages())
	}
	newest = map[string]string{}
	node := regexp.MustCompile(`^ghcr\.io/keelstead/node@sha256:[0-9a-f]{64}$`)
	for _, p := range NodeImages() {
		if !node.MatchString(p.Image) || seen[p.Image] || p.PHP != "" || !strings.HasPrefix(p.Version, p.Node+".") || p.ABI == "" || ownPHP(p.Image) {
			t.Error("wrong entry", p)
		}
		for _, day := range []string{p.Built, p.Support} {
			if _, err := time.Parse(time.DateOnly, day); err != nil {
				t.Error(p.Image, err)
			}
		}
		if last := newest[p.Node]; last != "" && last < p.Built {
			t.Error("an older image is in front of", p)
		}
		seen[p.Image], newest[p.Node] = true, p.Built
	}
	if len(NodeImages()) != 0 && (newest["24"] == "" || newest["26"] == "") {
		t.Fatal("a Node.js version has no image", NodeImages())
	}
	if ownPHP("ghcr.io/keelstead/php:8.5") || ownPHP("ghcr.io/keelstead/php@sha256:"+strings.Repeat("a", 64)) {
		t.Fatal("another image counts as published")
	}
}

func TestOwnServerFile(t *testing.T) {
	own := strings.ReplaceAll(ownPHPServer, "\n", "\n\t")
	block := ownPHPServer[strings.Index(ownPHPServer, "@kept"):strings.Index(ownPHPServer, "php_server")]
	if strings.Replace(ownPHPServer, block, "", 1) != phpServer {
		t.Fatal("our file has another change than the one rule")
	}
	// tree refuses these names for what a site can write.
	if !strings.Contains(ownPHPServer, "@code path_regexp "+tree.Programs+"\n") {
		t.Fatal("the server and the check of the files know other programs")
	}
	for _, c := range []struct {
		text      string
		own, want bool
	}{{own, true, true}, {own, false, false}, {phpConfig, false, true}, {phpConfig, true, false}, {strings.Replace(own, "respond @code 404", "", 1), true, false}} {
		if standardPHPServer(c.text, c.own) != c.want {
			t.Error(c.own, c.text)
		}
	}
	// An entry without a digest is no image, so nothing is accepted.
	publishImages(t, OwnImage{PHP: "8.5"})
	if len(PHPImages()) != 0 || ownPHP("") || ownPHP(ownImage) {
		t.Fatal("a placeholder counts as an image")
	}
	check := func(s site.Site, body string) error {
		t.Helper()
		f, d := newFolderDocker(t)
		f.files["/etc/frankenphp/Caddyfile"] = imageEntry{mode: 0644, body: body}
		_, err := d.CheckFolder(t.Context(), s)
		if len(f.live) != 0 {
			t.Fatal("left a check container behind")
		}
		return err
	}
	files := filesSite()
	if err := check(files, own); !errors.Is(err, site.FolderUnsupported) {
		t.Fatal(err)
	}
	publishImages(t, OwnImage{PHP: "8.5", Image: ownImage})
	// public is not in the image. The host looks for it in the saved files.
	if err := check(files, own); err != nil {
		t.Fatal(err)
	}
	if err := check(files, phpConfig); !errors.Is(err, site.FolderUnsupported) {
		t.Fatal("an image without the rule", err)
	}
	files.Candidate.Image = "registry.test/other@sha256:" + strings.Repeat("a", 64)
	if err := check(files, own); !errors.Is(err, site.FolderUnsupported) {
		t.Fatal("another image", err)
	}
	if err := check(folderSite("php", "web"), own); !errors.Is(err, site.FolderUnsupported) {
		t.Fatal("our text in another image", err)
	}
	if err := check(folderSite("php", "web"), phpConfig); err != nil {
		t.Fatal(err)
	}
}

// Programs of the project are looked up in the saved files.
func TestProgramInFiles(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"artisan": 0444, "vendor/bin/real": 0555, "storage/x": 0555} {
		file := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0755), os.WriteFile(file, nil, mode)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink("vendor/bin/real", filepath.Join(dir, "tool")), os.Symlink("storage/x", filepath.Join(dir, "kept"))); err != nil {
		t.Fatal(err)
	}
	_, d, s := newCommandDocker(t)
	s.Type, s.Candidate.ContainerID, s.Candidate.Port, s.Candidate.Folder = "php", "web", 20000, "public"
	s.Candidate.Tree = site.Tree{Files: strings.Repeat("1", 64), Contents: site.Contents{Mounts: []site.Mount{{Source: dir, Target: "/app"}, {Source: "/srv/kept", Target: "/app/storage", Writable: true}}}.Encode()}
	o := createOptions(s, "bridge", "20000")
	if err := applyContents(s, &o); err != nil {
		t.Fatal(err)
	}
	c := made("web", o)
	for file, want := range map[string]string{
		"/app/artisan": "", "/app/vendor/bin/real": "", "/app/tool": "", "/app/missing": absent, "/app/vendor/missing": absent,
		"/app/storage/x": unverified, "/app/kept": unverified, "/app/vendor": unverified,
	} {
		perm := os.FileMode(1)
		if file == "/app/artisan" {
			perm = 4
		}
		if got := d.imageFile(t.Context(), c, file, perm); got != want {
			t.Errorf("%s: %q", file, got)
		}
	}
	if d.imageFile(t.Context(), c, "/app/artisan", 1) != unverified {
		t.Error("a file that is no program")
	}
}

func TestPHP86(t *testing.T) {
	data := []byte(`["8.6.1",["Core","json"]]`)
	s := site.Site{Spec: site.Spec{Type: "php"}}
	if got, err := phpRuntime([]byte("FrankenPHP v1.14.3 PHP 8.6.1 Caddy"), data, data, s); err != nil || !strings.HasPrefix(got, "FrankenPHP v1.14.3 PHP 8.6.1 ") {
		t.Fatal(got, err)
	}
	for _, v := range []string{"8.3.1", "8.7.0", "9.0.0"} {
		if _, err := phpRuntime([]byte("FrankenPHP v1.14.3 PHP "+v), data, data, s); !errors.Is(err, ErrPHPVersion) {
			t.Error(v, err)
		}
	}
}

// The program of a Go site can also be a link to another file of the project.
func TestProgramRuntime(t *testing.T) {
	dir := t.TempDir()
	for name, err := range map[string]error{
		"program": errors.Join(os.Mkdir(filepath.Join(dir, "bin"), 0755), os.WriteFile(filepath.Join(dir, "bin/api"), []byte("a program"), 0755)),
		"links":   errors.Join(os.Symlink("bin/api", filepath.Join(dir, "api")), os.Symlink("bin", filepath.Join(dir, "now")), os.Symlink("/etc/hosts", filepath.Join(dir, "out")), os.Symlink("gone", filepath.Join(dir, "lost"))),
	} {
		if err != nil {
			t.Fatal(name, err)
		}
	}
	for name, good := range map[string]bool{"./bin/api": true, "./api": true, "now/api": true, "/app/api": true, "./out": false, "./lost": false, "./bin": false, "./now": false, "/etc/hosts": false} {
		c := container.InspectResponse{Path: name, Config: &container.Config{WorkingDir: "/app"}, HostConfig: &container.HostConfig{}, Mounts: []container.MountPoint{{Type: mount.TypeBind, Source: dir, Destination: "/app"}}}
		if got, err := programRuntime(c); (err == nil) != good || good && got != site.OtherProgram {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}
