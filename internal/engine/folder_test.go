// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// The official file has the same lines with indentation and comments.
var phpConfig = "# https://frankenphp.dev/docs/config\n\n\t" + strings.ReplaceAll(phpServer, "\n", "\r\n\n\t") + "#\t{$MERCURE_EXTRA_DIRECTIVES}\n"

type imageEntry struct {
	mode     os.FileMode
	uid, gid int
	link     string
	body     string
}

// folderDocker serves one image and its unstarted check container.
type folderDocker struct {
	*testing.T
	image   map[string]any
	files   map[string]imageEntry
	live    map[string]container.InspectResponse
	created []string
	fault   string
}

func (f *folderDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path[strings.Index(r.URL.Path[1:], "/")+1:]
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	find := func(key string) (string, bool) {
		for id, c := range f.live {
			if id == key || c.Name == "/"+key {
				return id, true
			}
		}
		w.WriteHeader(http.StatusNotFound)
		write(map[string]string{"message": "missing"})
		return "", false
	}
	switch {
	case strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/json"):
		write(f.image)
	case path == "/containers/json":
		items := []container.Summary{}
		for id, c := range f.live {
			items = append(items, container.Summary{ID: id, Names: []string{c.Name}, Labels: c.Config.Labels})
		}
		write(items)
	case path == "/containers/create":
		if f.fault == "create" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var body struct {
			container.Config
			HostConfig *container.HostConfig
		}
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			f.Error(err)
		}
		if body.WorkingDir != "" || len(body.Env) != 0 || body.HostConfig.NetworkMode != "none" || slices.ContainsFunc(body.HostConfig.Mounts, func(m mount.Mount) bool { return m.Type != mount.TypeTmpfs || m.Source != "" }) || len(body.HostConfig.Binds) != 0 || len(body.HostConfig.PortBindings) != 0 || !body.HostConfig.ReadonlyRootfs {
			f.Errorf("check container can hide a missing folder or reach the host: %s", data)
		}
		id := "check-" + string(rune('a'+len(f.created)))
		f.created = append(f.created, id)
		f.live[id] = container.InspectResponse{ID: id, Name: "/" + r.URL.Query().Get("name"), Image: "verified", Config: &body.Config, HostConfig: body.HostConfig, State: &container.State{Status: "created"}}
		write(map[string]any{"Id": id})
	case strings.HasPrefix(path, "/containers/"):
		key, op, _ := strings.Cut(strings.TrimPrefix(path, "/containers/"), "/")
		id, ok := find(key)
		if !ok {
			return
		}
		switch {
		case r.Method == "DELETE":
			delete(f.live, id)
			w.WriteHeader(http.StatusNoContent)
		case op == "json":
			write(f.live[id])
		case op == "archive":
			name := r.URL.Query().Get("path")
			e, ok := f.files[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				write(map[string]string{"message": "missing"})
				return
			}
			raw, _ := json.Marshal(map[string]any{"mode": e.mode, "linkTarget": e.link, "size": len(e.body)})
			w.Header().Set("X-Docker-Container-Path-Stat", base64.StdEncoding.EncodeToString(raw))
			if r.Method == "HEAD" {
				return
			}
			h, _ := tar.FileInfoHeader(entryInfo{e}, "")
			h.Name, h.Uid, h.Gid = name, e.uid, e.gid
			tw := tar.NewWriter(w)
			_ = tw.WriteHeader(h)
			_, _ = io.WriteString(tw, e.body)
			_ = tw.Close()
		default:
			f.Errorf("a check must never start or change a container: %s %s", r.Method, path)
			w.WriteHeader(http.StatusBadRequest)
		}
	default:
		f.Errorf("unexpected request %s %s", r.Method, path)
	}
}

func newFolderDocker(t *testing.T) (*folderDocker, *Docker) {
	t.Helper()
	dir := func(perm os.FileMode) imageEntry { return imageEntry{mode: os.ModeDir | perm} }
	f := &folderDocker{T: t, live: map[string]container.InspectResponse{},
		image: map[string]any{"Id": "verified", "Config": map[string]any{"WorkingDir": "/app", "Env": []string{"PATH=/usr/bin", "SERVER_NAME=:8080", "FRANKENPHP_CONFIG=num_threads 2", "SERVER_ROOT=/elsewhere"},
			"Entrypoint": []string{"docker-php-entrypoint"}, "Cmd": []string{"--config", "/etc/frankenphp/Caddyfile", "--adapter", "caddyfile"}}},
		files: map[string]imageEntry{
			"/app": dir(0755), "/app/web": dir(0755), "/app/web/en": dir(0755), "/app/file": {mode: 0644},
			"/app/out":        {mode: os.ModeSymlink | 0777, link: "/etc"},
			"/app/closed":     dir(0700),
			"/app/list":       dir(0711),
			"/app/owner":      {mode: os.ModeDir | 0700, uid: 65532},
			"/app/group":      {mode: os.ModeDir | 0750, gid: 65532},
			"/linked":         {mode: os.ModeSymlink | 0777, link: "/app"},
			"/etc":            dir(0755),
			"/etc/frankenphp": dir(0755), "/etc/frankenphp/Caddyfile": {mode: 0644, body: phpConfig},
		}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	api, err := client.New(client.WithHost(srv.URL), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatal(err)
	}
	return f, &Docker{api: api}
}

func folderSite(kind, folder string) site.Site {
	return site.Site{ID: "site", ServerID: "host", Spec: site.Spec{Type: kind, Port: 8080}, Candidate: site.Candidate{ID: "job", Image: "image", ImageID: "verified", Folder: folder}}
}

func TestCheckFolder(t *testing.T) {
	for _, tc := range []struct {
		kind, folder, workdir, want string
		refused                     error
	}{
		{"docker", ".", "/app", "/app", nil},
		{"go", "web", "/app", "/app/web", nil},
		{"node", "web/en", "/app/", "/app/web/en", nil},
		{"php", "web", "/app", "/app/web", nil},
		{"docker", "owner", "/app", "/app/owner", nil},
		{"docker", "group", "/app", "/app/group", nil},
		{"docker", "Web", "/app", "", site.FolderMissing},
		{"docker", "missing", "/app", "", site.FolderMissing},
		{"docker", "web/missing", "/app", "", site.FolderMissing},
		{"docker", "file", "/app", "", site.FolderMissing},
		{"docker", "out", "/app", "", site.FolderLink},
		{"docker", "out/frankenphp", "/app", "", site.FolderLink},
		{"docker", "closed", "/app", "", site.FolderUnreadable},
		{"docker", "list", "/app", "", site.FolderUnreadable},
		{"docker", "web", "", "", site.FolderUnsupported},
		{"docker", "web", "/", "", site.FolderUnsupported},
		{"docker", "web", "app", "", site.FolderUnsupported},
		{"docker", "web", "/linked", "", site.FolderUnsupported},
		{"docker", "web", "/gone", "", site.FolderUnsupported},
		{"docker", "x", "/tmp", "", site.FolderUnsupported},
	} {
		t.Run(tc.kind+" "+tc.workdir+" "+tc.folder, func(t *testing.T) {
			f, d := newFolderDocker(t)
			f.image["Config"].(map[string]any)["WorkingDir"] = tc.workdir
			got, err := d.CheckFolder(t.Context(), folderSite(tc.kind, tc.folder))
			if got != tc.want || !errors.Is(err, tc.refused) || tc.refused == nil && err != nil {
				t.Fatal(got, err)
			}
			if len(f.live) != 0 {
				t.Fatal("left a check container behind")
			}
		})
	}
}

func TestCheckFolderPHP(t *testing.T) {
	config := func(body string) func(*folderDocker) {
		return func(f *folderDocker) {
			f.files["/etc/frankenphp/Caddyfile"] = imageEntry{mode: 0644, body: body}
		}
	}
	env := func(v string) func(*folderDocker) {
		return func(f *folderDocker) { f.image["Config"].(map[string]any)["Env"] = []string{v} }
	}
	for _, change := range []func(*folderDocker){
		config(phpServer),
		env("SERVER_NAME=http://:8080, https://shop.example.com:8443"),
		env("FRANKENPHP_CONFIG=num_threads 2\n\tmax_threads auto"),
		env("CADDY_EXTRA_CONFIG="),
		func(f *folderDocker) {
			f.image["Config"].(map[string]any)["Entrypoint"] = nil
			f.image["Config"].(map[string]any)["Cmd"] = []string{"frankenphp", "run", "--config", "/etc/frankenphp/Caddyfile"}
		},
	} {
		f, d := newFolderDocker(t)
		change(f)
		if got, err := d.CheckFolder(t.Context(), folderSite("php", "web")); err != nil || got != "/app/web" {
			t.Fatal(got, err, f.image)
		}
	}
	for name, change := range map[string]func(*folderDocker){
		"own configuration": config("# root {$SERVER_ROOT:public/}\n:8080 {\n\troot public/\n}\n"),
		// Each of these served the project instead of the folder on real Caddy.
		"unused snippet":             config("(unused) {\n\troot {$SERVER_ROOT:public/}\n}\n:8080 {\n\troot /app\n\tphp_server\n}\n"),
		"snippet added":              config("(unused) {\n\troot {$SERVER_ROOT:public/}\n}\n" + phpConfig),
		"second root":                config(strings.Replace(phpConfig, "php_server {", "root /app\n\tphp_server {", 1)),
		"root of some paths":         config(strings.Replace(phpConfig, "root {$", "root /files/* {$", 1)),
		"root of the server":         config(strings.Replace(phpConfig, "php_server {", "php_server {\n\troot /app", 1)),
		"second website":             config(phpConfig + "http://127.0.0.1:8080 {\n\troot /app\n\tphp_server\n}\n"),
		"other import":               config(phpConfig + "import /app/Caddyfile\n"),
		"setting inside a comment":   config(phpConfig + "# {$APP_NAME}\n"),
		"extra website file":         func(f *folderDocker) { f.files["/etc/frankenphp/Caddyfile.d"] = imageEntry{mode: os.ModeDir | 0755} },
		"extra directives":           env("CADDY_SERVER_EXTRA_DIRECTIVES=root /app"),
		"extra website":              env("CADDY_EXTRA_CONFIG=http://127.0.0.1:8080 {\nroot /app\n}"),
		"global options":             env("CADDY_GLOBAL_OPTIONS=order root after php_server"),
		"website in the server name": env("SERVER_NAME=http://127.0.0.1:8080 {\nroot /app\n}\n:8080"),
		"import in the server name":  env("SERVER_NAME=import /app/site"),
		"website in the PHP options": env("FRANKENPHP_CONFIG=num_threads 2\n}\n}\n:8080 {\nroot /app"),
		"worker":                     env("FRANKENPHP_CONFIG=worker /app/public/index.php"),
		"directive in a comment":     env("MERCURE_EXTRA_DIRECTIVES=\nroot /app"),
		"space in the application directory": func(f *folderDocker) {
			f.image["Config"].(map[string]any)["WorkingDir"] = "/app data"
			f.files["/app data"], f.files["/app data/web"] = f.files["/app"], f.files["/app/web"]
		},
		"shell command": func(f *folderDocker) {
			f.image["Config"].(map[string]any)["Entrypoint"] = []string{"sh", "-c", "frankenphp php-server --root /app"}
		},
		"extra argument": func(f *folderDocker) {
			f.image["Config"].(map[string]any)["Cmd"] = []string{"--config", "/etc/frankenphp/Caddyfile", "--config", "/app/Caddyfile"}
		},
		"no configuration": func(f *folderDocker) { delete(f.files, "/etc/frankenphp/Caddyfile") },
		"large file": func(f *folderDocker) {
			f.files["/etc/frankenphp/Caddyfile"] = imageEntry{mode: 0644, body: strings.Repeat("#\n", 1<<16) + phpConfig}
		},
		"other command": func(f *folderDocker) {
			f.image["Config"].(map[string]any)["Cmd"] = []string{"php-server", "--root", "public"}
		},
		"command names another file": func(f *folderDocker) {
			f.image["Config"].(map[string]any)["Cmd"] = []string{"--config", "/app/Caddyfile"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, d := newFolderDocker(t)
			change(f)
			if _, err := d.CheckFolder(t.Context(), folderSite("php", "web")); !errors.Is(err, site.FolderUnsupported) || len(f.live) != 0 {
				t.Fatal(err, f.live)
			}
		})
	}
}

// A check interrupted by a kill leaves one stopped container. The next check
// or a reconcile removes it. Nothing else is touched.
func TestFolderCheckCleanup(t *testing.T) {
	f, d := newFolderDocker(t)
	s := folderSite("docker", "web")
	leave := func(id, name, siteID, server, role string) {
		f.live[id] = container.InspectResponse{ID: id, Name: "/" + name, Config: &container.Config{Labels: map[string]string{"dev.keelstead.server": server, "dev.keelstead.site": siteID, "dev.keelstead.role": role}}, State: &container.State{Status: "created"}}
	}
	leave("old", "keelstead-check-site", "site", "host", "folder-check")
	if _, err := d.CheckFolder(t.Context(), s); err != nil || len(f.live) != 0 {
		t.Fatal(err, f.live)
	}
	// Never remove a container that only has the same name.
	leave("foreign", "keelstead-check-site", "site", "other", "folder-check")
	if _, err := d.CheckFolder(t.Context(), s); err == nil || len(f.live) != 1 {
		t.Fatal(err, f.live)
	}
	leave("old", "keelstead-check-gone", "gone", "host", "folder-check")
	leave("busy", "keelstead-check-busy", "busy", "host", "folder-check")
	leave("worker", "keelstead-worker", "site", "host", "worker")
	if err := d.SweepFolderChecks(t.Context(), "host", func(id string) bool { return id == "busy" }); err != nil {
		t.Fatal(err)
	}
	if _, old := f.live["old"]; old || len(f.live) != 3 {
		t.Fatal(f.live)
	}
	delete(f.live, "foreign")
	f.fault = "create"
	if _, err := d.CheckFolder(t.Context(), s); err == nil || len(f.live) != 2 {
		t.Fatal(err, f.live)
	}
}

func TestFolderOptions(t *testing.T) {
	env := site.Environment{Values: []string{"A=1"}}
	for _, kind := range []string{"php", "go", "node", "docker"} {
		s := folderSite(kind, "web")
		opts := createOptions(s, "bridge", "32768")
		applyEnvironment(&opts, env)
		if err := applyFolder(s, &opts, "/app/web"); err != nil {
			t.Fatal(err)
		}
		php := kind == "php"
		if (opts.Config.WorkingDir == "/app/web") == php || slices.Contains(opts.Config.Env, "SERVER_ROOT=/app/web") != php {
			t.Fatal(kind, opts.Config)
		}
		c := container.InspectResponse{Config: opts.Config}
		if err := verifyFolder(s, c, "/app/web"); err != nil {
			t.Fatal(kind, err)
		}
		if verifyFolder(s, c, "/app/other") == nil {
			t.Fatal(kind, "accepted another folder")
		}
	}
	s := folderSite("php", "web")
	opts := createOptions(s, "bridge", "32768")
	for _, v := range []string{"SERVER_ROOT=/elsewhere", "CADDY_SERVER_EXTRA_DIRECTIVES=root /app", "SERVER_NAME=:8080"} {
		applyEnvironment(&opts, site.Environment{Values: []string{v}})
		if err := applyFolder(s, &opts, "/app/web"); !errors.Is(err, site.FolderSetting) {
			t.Fatal(v, err)
		}
	}
	// Workers and commands follow the application, not the document root.
	for kind, want := range map[string]string{"php": "", "node": "/app/web"} {
		s := folderSite(kind, "web")
		opts := commandOptions(s, env, []string{"work"})
		applyCommandFolder(s, &opts, "/app/web")
		if opts.Config.WorkingDir != want || slices.Contains(opts.Config.Env, "SERVER_ROOT=/app/web") {
			t.Fatal(kind, opts.Config)
		}
	}
	// Releases without a folder keep exactly today's settings.
	s = folderSite("node", "")
	opts = createOptions(s, "bridge", "32768")
	if err := applyFolder(s, &opts, ""); err != nil || opts.Config.WorkingDir != "" || len(opts.Config.Env) != 0 {
		t.Fatal(err, opts.Config)
	}
}

type entryInfo struct{ imageEntry }

func (e entryInfo) Name() string       { return "entry" }
func (e entryInfo) Size() int64        { return int64(len(e.body)) }
func (e entryInfo) Mode() os.FileMode  { return e.mode }
func (e entryInfo) ModTime() time.Time { return time.Time{} }
func (e entryInfo) IsDir() bool        { return e.mode.IsDir() }
func (e entryInfo) Sys() any           { return nil }

// Workers belong to the active release, whatever candidate is open.
func TestWorkerFolder(t *testing.T) {
	for kind, want := range map[string]string{"node": "/app/web", "php": ""} {
		_, d := newFolderDocker(t)
		s := folderSite(kind, "web")
		s.Active, s.Candidate = s.Candidate, site.Candidate{ID: "next", Image: "other", ImageID: "other", Folder: "missing"}
		for _, candidate := range []site.Candidate{s.Candidate, {}} {
			s.Candidate = candidate
			opts, dir, err := d.workerOptions(t.Context(), s, site.Process{Role: "worker", Args: []string{"work"}}, site.Environment{}, "bridge")
			if err != nil || opts.Config.WorkingDir != want || dir != want {
				t.Fatal(kind, opts.Config, dir, err)
			}
		}
		s.Active.Folder = ""
		opts, dir, err := d.workerOptions(t.Context(), s, site.Process{Role: "worker", Args: []string{"work"}}, site.Environment{}, "bridge")
		if err != nil || opts.Config.WorkingDir != "" || dir != "" {
			t.Fatal(kind, opts.Config, err)
		}
	}
}

func TestWorkingDir(t *testing.T) {
	for dir, want := range map[string]string{"/app/": "/app", "/srv/site": "/srv/site", "/": "", "": "", "app": "", "/app data": "", "/app@v2": "", "/" + strings.Repeat("a", 4096): ""} {
		f := &folderDocker{T: t, image: map[string]any{"Id": "image", "Config": map[string]any{"WorkingDir": dir}}}
		srv := httptest.NewServer(f)
		api, err := client.New(client.WithHost(srv.URL), client.WithAPIVersion("1.52"))
		if err != nil {
			t.Fatal(err)
		}
		d := &Docker{api: api}
		if got := d.WorkingDir(t.Context(), site.Site{Active: site.Candidate{ImageID: "image"}}); got != want {
			t.Errorf("%q: %q", dir, got)
		}
		if got := d.WorkingDir(t.Context(), site.Site{Active: site.Candidate{ImageID: "other"}}); got != "" {
			t.Errorf("reported another image: %q", got)
		}
		srv.Close()
	}
}
