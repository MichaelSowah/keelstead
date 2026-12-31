// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// TestAppsDocker is opt-in and runs through scripts/acceptance/apps/lab.sh in a
// disposable guest: finished images of real applications, real Docker and a real
// PostgreSQL. Only Caddy, the registry and the host's service checks are not
// real. The images are already there, and pass every check of a fresh pull.
type appDocker struct{ *engine.Docker }

func (d appDocker) Pull(ctx context.Context, image string) (string, error) {
	_, id, _ := strings.Cut(image, "@")
	return id, d.LocalImage(ctx, image, id)
}

type appLab struct {
	*dockerLab
	docker func(args ...string) string
}

// image names a local image as a site does, with a digest.
func (x *appLab) image(name, repository, tag string) string {
	x.docker("tag", name, repository+":"+tag)
	return x.docker("image", "inspect", "--format", "{{.Id}}", name)
}

// changed makes another image of the same application without a network.
func (x *appLab) changed(t *testing.T, name, repository, tag string, lines ...string) string {
	t.Helper()
	c := exec.Command("docker", "build", "-q", "--network", "none", "-t", repository+":"+tag, "-")
	c.Env = append(os.Environ(), "DOCKER_BUILDKIT=0") // The guest has no other builder.
	c.Stdin = strings.NewReader("FROM " + name + "\nLABEL lab=" + tag + "\n" + strings.Join(lines, "\n") + "\n")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return x.docker("image", "inspect", "--format", "{{.Id}}", repository+":"+tag)
}

// order reads from Docker when each container of the site ran after this one.
func (x *appLab) order(t *testing.T, before string, since time.Time) (_ int, list []string) {
	t.Helper()
	out := x.docker("events", "--since", since.Format(time.RFC3339Nano), "--until", time.Now().Format(time.RFC3339Nano),
		"--filter", "label=dev.keelstead.site="+x.now().ID, "--filter", "event=start", "--filter", "event=die", "--format", "{{.Action}} {{.Actor.ID}}")
	live, most := map[string]bool{before: true}, 1
	for line := range strings.Lines(out) {
		what, id, _ := strings.Cut(strings.TrimSpace(line), " ")
		list = append(list, what+" "+id[:min(12, len(id))])
		if live[id] = what == "start"; !live[id] {
			delete(live, id)
		}
		most = max(most, len(live))
	}
	return most, list
}

func (x *appLab) volumes(t *testing.T) {
	t.Helper()
	if out := x.docker("volume", "ls", "-q"); out != "" {
		t.Fatal("hidden volumes", out)
	}
}

func (x *appLab) kept(t *testing.T, folder string) string {
	s := x.now()
	return filepath.Join(x.host.sites, s.ApplicationID, s.ID, keptFolders, site.Folder{Path: folder}.Name())
}

func TestAppsDocker(t *testing.T) {
	given := strings.Fields(os.Getenv("KEELSTEAD_TEST_APP_IMAGES"))
	if len(given) == 0 {
		t.Skip("requires a disposable Docker guest")
	}
	x := &appLab{newDockerLab(t, sourceLabAt(t, 39), loadedDocker{}), dockerFor(t)}
	x.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		return appDocker{d}, err
	}
	secret := func(name, value string) management.SetupVariable {
		return management.SetupVariable{Name: name, Value: value, Secret: true}
	}
	for _, a := range []struct {
		name, health string
		port         int
		memory       int64
		folders      []string
		variables    []management.SetupVariable
		database     bool
		start        string // Its own command, given by the site.
	}{
		{name: "uptime-kuma", health: "/dashboard", port: 3001, folders: []string{"/app/data"}, start: "/usr/bin/dumb-init -- node server/server.js"},
		{name: "gitea", health: "/api/healthz", port: 3000, folders: []string{"/etc/gitea", "/var/lib/gitea"}},
		{name: "server", health: "/alive", port: 8080, folders: []string{"/data"}, variables: []management.SetupVariable{{Name: "ROCKET_PORT", Value: "8080"}}},
		{name: "ghost", health: "/", port: 2368, folders: []string{"/var/lib/ghost/content"}, variables: []management.SetupVariable{{Name: "url", Value: "https://ghost.test"},
			{Name: "database__client", Value: "sqlite3"}, {Name: "database__connection__filename", Value: "/var/lib/ghost/content/data/ghost.db"}, {Name: "database__useNullAsDefault", Value: "true"}}},
		{name: "n8n", health: "/healthz/readiness", port: 5678, memory: 1024, folders: []string{"/home/node"}},
		{name: "umami", health: "/api/heartbeat", port: 3000, database: true, variables: []management.SetupVariable{secret("APP_SECRET", "a-secret-of-this-lab")}},
	} {
		at := slices.IndexFunc(given, func(name string) bool { return strings.Contains(name, "/"+a.name+":") })
		if at < 0 {
			t.Log("not given:", a.name)
			continue
		}
		t.Run(a.name, func(t *testing.T) {
			name := given[at]
			repository, _, _ := strings.Cut(name, ":")
			x.domain = a.name + ".test"
			digest := x.image(name, repository, "lab")
			folder := ""
			form := &management.Setup{Type: "docker", Access: "public", Domain: x.domain, Image: repository + ":lab", Digest: digest, Port: a.port, Health: a.health,
				Folder: &folder, Memory: max(a.memory, 512), Database: a.database, Variables: a.variables, Start: a.start}
			for _, path := range a.folders {
				form.Writable = append(form.Writable, management.WritableFolder{Path: path, Kind: management.KeptFolder})
			}
			begin := time.Now()
			id := uuid.NewString()
			j, out := x.run(t, id, "setup", form)
			if out.State != agent.Success {
				_, tried, _ := x.ManagementRuntime(t.Context(), j.ID)
				t.Fatalf("%+v %+v", out, tried)
			}
			t.Log("first start with its setup took", time.Since(begin).Round(time.Second))
			page := func() {
				t.Helper()
				x.ready(t)
			}
			page()
			x.volumes(t)
			for _, path := range a.folders {
				entries, err := os.ReadDir(x.kept(t, path))
				must(t, err)
				if len(entries) == 0 {
					t.Error("nothing was saved in", path)
				}
				must(t, os.WriteFile(filepath.Join(x.kept(t, path), "lab.txt"), []byte("kept"), 0644))
			}

			// Another version stops this one first, and finds the data.
			second := x.changed(t, name, repository, "second")
			before := x.now().Active.ContainerID
			begin = time.Now()
			if out := x.update(t, management.Selection{Digest: second}); out.State != agent.Success {
				t.Fatalf("%+v", out)
			}
			most, order := x.order(t, before, begin)
			if stops := len(a.folders) > 0; stops != (most == 1) {
				t.Fatal("versions at once:", most, order)
			}
			t.Log("an update took", time.Since(begin).Round(time.Second))
			page()
			x.volumes(t)
			for _, path := range a.folders {
				if got := x.docker("exec", x.now().Active.ContainerID, "cat", path+"/lab.txt"); got != "kept" {
					t.Fatal(got)
				}
			}

			if len(a.folders) > 0 {
				x.failing(t, name, repository, a.folders[0])
				page()
			}
			must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
			page()
			if a.name == "gitea" {
				x.again(t, a.folders[1])
			}
			if a.database {
				x.again(t, "")
			}
			x.volumes(t)
			must(t, x.Lifecycle(t.Context(), x.domain, "stop", x.now().Revision))
		})
	}
}

// failing tries versions that cannot run. Each time the one online comes back.
func (x *appLab) failing(t *testing.T, name, repository, folder string) {
	t.Helper()
	online := x.now().Active
	type trial struct{ tag, code, path, digest string }
	list := []trial{
		{"volume", "volume_missing", "/elsewhere", x.changed(t, name, repository, "volume", "VOLUME /elsewhere")},
		{"nested", "volume_inside", folder + "/inner", x.changed(t, name, repository, "nested", "VOLUME "+folder+"/inner")},
		{"readonly", "read_only_folder", "/srv/cache", x.changed(t, name, repository, "readonly", `ENTRYPOINT ["mkdir","/srv/cache"]`, "CMD []")},
	}
	// A folder that the image itself declares cannot become a link in a build.
	if strings.Contains(name, "/uptime-kuma:") {
		list = append(list, trial{"link", "writable_image", "", x.changed(t, name, repository, "link", "USER 0", "RUN rm -rf "+folder+" && ln -s /etc "+folder)})
	}
	for _, c := range list {
		if c.tag == "readonly" && online.Tree.Start != "" {
			continue // The site has its own command, which hides that of the image.
		}
		j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Digest: c.digest})
		begin := time.Now()
		out := x.Execute(t.Context(), j, r, func() bool { return true })
		_, tried, err := x.ManagementRuntime(t.Context(), j.ID)
		must(t, err)
		if out.State != agent.Failed || out.Info != c.code || tried.Folder != c.path {
			t.Errorf("%s: %+v %+v", c.tag, out, tried)
		}
		if now := x.now(); now.Active.ID != online.ID || now.Candidate.Open() || x.docker("inspect", "--format", "{{.State.Running}}", online.ContainerID) != "true" {
			t.Fatalf("%s: %+v", c.tag, now)
		}
		if most, order := x.order(t, online.ContainerID, begin); most > 1 {
			t.Fatal(c.tag, most, order)
		}
		t.Log(c.tag, "took", time.Since(begin).Round(time.Second))
	}
	x.volumes(t)
}

// ready asks as Caddy does.
func (x *appLab) ready(t *testing.T) {
	t.Helper()
	s := x.now()
	s.Candidate = s.Active
	must(t, s.CheckHTTP(t.Context(), s.Active.Port))
}

// again restores the site from its backup as another one.
func (x *appLab) again(t *testing.T, folder string) {
	t.Helper()
	one, _, data := openBackup(t, x.SiteManager, x.key, x.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	var plan ImportPlan
	var err error
	for range 2 {
		plan, err = x.RestoreSite(t.Context(), one.ID, path, "copy-"+x.domain, plan.Confirmation, bytes.NewReader(read(t, x.host.key())))
		must(t, err)
	}
	was := x.domain
	x.domain = "copy-" + x.domain
	if folder != "" {
		if raw := string(read(t, filepath.Join(x.kept(t, folder), "lab.txt"))); raw != "kept" {
			t.Fatal(raw)
		}
	}
	// It is stopped until its operator has looked at it.
	if now := x.now(); now.Active.Image == "" {
		t.Fatalf("%+v", now)
	}
	if s := x.now(); !s.Stopped {
		must(t, x.Lifecycle(t.Context(), x.domain, "stop", s.Revision))
	}
	must(t, x.Lifecycle(t.Context(), x.domain, "start", x.now().Revision))
	x.ready(t)
	must(t, x.Lifecycle(t.Context(), x.domain, "stop", x.now().Revision))
	x.domain = was
}
