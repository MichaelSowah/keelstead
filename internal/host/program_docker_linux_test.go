// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// TestPythonDocker and TestGoDocker are opt-in and run through
// scripts/acceptance/programs/lab.sh in a disposable guest: real Docker, a real
// PostgreSQL, our own images, real packages and real drivers. Only Caddy, the
// registry and the host's service checks are not real.

// programFacts is what both projects answer. They ask for it in every request.
type programFacts struct {
	Version, First, Code, Kept, Worker, Job, Port, Static, Python, Go string
	Users, Args                                                       []string
	Made, Zone, Roots                                                 bool
	UID, Limit                                                        int
}

type programLab struct {
	*dockerLab
	docker func(args ...string) string
}

func newProgramLab(t *testing.T, loaded loadedDocker) *programLab {
	return &programLab{newDockerLab(t, sourceLabAt(t, 38), loaded), dockerFor(t)}
}

func (x *programLab) page(t *testing.T, want string) (a programFacts) {
	t.Helper()
	_, text, err := x.get(t, "/")
	must(t, err)
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		t.Fatal(err, text)
	}
	if a.Version != want || a.First != "docker-init" || a.UID != 65532 || a.Code != "read-only file system" || a.Kept != "yes" || a.Port != fmt.Sprint(x.now().Port) || !a.Zone || !a.Roots {
		t.Fatalf("%s instead of version %s", text, want)
	}
	// Every driver took the address as it is, and has the application's login.
	if len(a.Users) < 2 || slices.ContainsFunc(a.Users, func(u string) bool { return u == "" || u != a.Users[0] }) {
		t.Fatal(a.Users)
	}
	return
}

// job runs a saved cron job once.
func (x *programLab) job(t *testing.T, command string) {
	t.Helper()
	applyDeployment(t, x.SiteManager, x.now(), management.SaveCron, cronForm("", "Nightly", "* * * * *", command))
	state, err := x.ManagementCron(t.Context(), x.now().ID)
	must(t, err)
	run, err := x.startCron(t.Context(), activity.Run{ID: uuid.NewString(), Job: state.Jobs[0].ID, Site: x.now().ID, Due: time.Now().UTC().Truncate(time.Minute), Manual: true})
	if err != nil || run.State != "running" {
		t.Fatal(run, err)
	}
	must(t, x.followCron(t.Context(), run))
}

// rest is the same for both: what is printed, too much memory, a stop, rollback
// and a version that does not start.
func (x *programLab) rest(t *testing.T, before, now string, begin time.Time, broken func() management.FileCheck) {
	t.Helper()
	logs, _, err := x.ManagementLogs(t.Context(), x.now().ID, begin, time.Now(), 50)
	must(t, err)
	printed := ""
	for _, l := range logs.Lines {
		printed += l.Text + "\n"
	}
	if !strings.Contains(printed, "listening\n[redacted]\n") || strings.Contains(printed, "postgres") {
		t.Fatalf("%+v", logs)
	}
	if status, text, err := x.get(t, "/hold"); err == nil && status == 200 {
		t.Fatal(status, text)
	}
	within(t, 40*time.Second, "back after too much memory", func() bool { status, _, err := x.get(t, "/"); return err == nil && status == 200 })
	x.page(t, now)
	t.Log("restarts", x.docker("inspect", "--format", "{{.RestartCount}} {{.State.OOMKilled}}", x.now().Active.ContainerID))

	stop := time.Now()
	must(t, x.Lifecycle(t.Context(), x.domain, "stop", x.now().Revision))
	if took := time.Since(stop); took > 8*time.Second {
		t.Fatal("a stop took", took)
	}
	must(t, x.Lifecycle(t.Context(), x.domain, "start", x.now().Revision))
	x.page(t, now)
	must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
	x.page(t, before)
	c, online := broken(), x.now()
	if out := x.update(t, management.Selection{Prepared: c.ID, Backup: true}); out.State != agent.Failed || x.now().Active != online.Active {
		t.Fatal(out)
	}
	x.page(t, before)
	if left := x.docker("ps", "-aq", "--filter", "status=exited", "--filter", "label=dev.keelstead.site="+x.now().ID); left != "" {
		t.Fatal("left containers", left)
	}
}

func labText(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	must(t, err)
	return string(data)
}

func TestPythonDocker(t *testing.T) {
	names, given := strings.Fields(os.Getenv("KEELSTEAD_TEST_PYTHON_IMAGES")), os.Getenv("KEELSTEAD_TEST_PYTHON_PROJECTS")
	if len(names) == 0 {
		t.Skip("requires a disposable Docker guest")
	}
	docker := dockerFor(t)
	loaded := loadedDocker{images: map[string]string{}}
	var images []engine.OwnImage
	for i, name := range names {
		id := docker("image", "inspect", "--format", "{{.Id}}", name)
		docker("tag", name, fmt.Sprint("ghcr.io/keelstead/python:", i))
		exact := docker("run", "--rm", "--network", "none", name, "python3", "-c", "import platform; print(platform.python_version())")
		parts := strings.Split(exact, ".")
		image := "ghcr.io/keelstead/python@" + id
		loaded.images[image] = id
		images = append(images, engine.OwnImage{Python: parts[0] + "." + parts[1], Version: exact, Image: image})
	}
	x := newProgramLab(t, loaded)
	x.tools.pythonImages = func() []engine.OwnImage { return images }
	// A project brings its packages, as from CI. No installer runs here.
	project := func(kind, version, python string, more map[string]string) []byte {
		t.Helper()
		files := map[string]string{"version.txt": version}
		entries, err := os.ReadDir(filepath.Join(given, "projects", kind))
		must(t, err)
		dir := t.TempDir()
		must(t, os.CopyFS(filepath.Join(dir, site.PackagesFolder), os.DirFS(filepath.Join(given, "packages", python))))
		for _, e := range entries {
			from := filepath.Join(given, "projects", kind, e.Name())
			if e.IsDir() {
				must(t, os.CopyFS(filepath.Join(dir, e.Name()), os.DirFS(from)))
				continue
			}
			files[e.Name()] = labText(t, from)
		}
		files["facts.py"] = labText(t, filepath.Join(given, "projects", "facts.py"))
		for name, text := range more {
			files[name] = text
		}
		return zipOf(t, dir, files)
	}
	data := []management.WritableFolder{{Path: "data", Kind: management.KeptFolder}}
	old, current := images[0], images[len(images)-1]

	// Django with gunicorn. Its table and its static files are made by commands.
	files := project("django", "one", old.Python, nil)
	probe := x.checked(t, "", management.CheckInput{Type: "python", Source: "files", Upload: x.upload(t, files), Python: old.Python})
	if probe.State != "ready" || probe.Detected.Framework != "django" || probe.Detected.Migration == nil || len(probe.Detected.Commands) != 1 || !strings.HasPrefix(probe.Detected.Start, "gunicorn mysite.wsgi") {
		t.Fatalf("%+v %+v %+v", probe, probe.Refusal, probe.Detected)
	}
	x.begin(t, site.Spec{Domain: "shop.test", Type: "python", Health: "/", Port: 8000}, "ghcr.io/keelstead/python", 512, func(id string) management.FileCheck {
		return x.ready(t, id, files, management.CheckInput{Python: old.Python, Start: probe.Detected.Start, Writable: append(slices.Clone(probe.Detected.Writable), data...)})
	}, func() {
		_, err := x.CreateDatabase(t.Context(), x.domain, site.DatabaseChoice{Name: "shop"})
		must(t, err)
	})
	if a := x.page(t, "one"); a.Python != old.Version || a.Made || a.Static != "" {
		t.Fatalf("%+v", a)
	}
	x.save(t, x.domain, site.CommandSet{Migration: &site.Command{Text: probe.Detected.Migration.Text, Limit: 1}, Files: []site.Command{{Text: probe.Detected.Commands[0].Text, Limit: 1}}})
	applyDeployment(t, x.SiteManager, x.now(), management.SaveWorker, management.Selection{Group: "queue", Definition: management.OwnWorker, Command: "python worker.py", Replicas: 1, Drain: 5})
	within(t, 20*time.Second, "worker", func() bool { return x.page(t, "one").Worker == "one" })

	// The next deployment changes the version of Python too.
	begin := time.Now()
	c := x.ready(t, x.now().ID, project("django", "two", current.Python, nil), management.CheckInput{Python: current.Python, Start: "gunicorn mysite.wsgi --workers 2 --access-logfile -"})
	if out := x.update(t, management.Selection{Prepared: c.ID, Backup: true}); out.State != agent.Success {
		t.Fatal(out)
	}
	if a := x.page(t, "two"); a.Python != current.Version || !a.Made || a.Static == "" {
		t.Fatalf("%+v", a)
	}
	within(t, 20*time.Second, "worker of the new version", func() bool { return x.page(t, "two").Worker == "two" })
	x.job(t, "python job.py")
	if a := x.page(t, "two"); a.Job != current.Version {
		t.Fatalf("%+v", a)
	}
	// Packages for another version of Python are not taken.
	wrong := x.checked(t, x.now().ID, management.CheckInput{Source: "files", Upload: x.upload(t, project("django", "x", old.Python, nil)), Python: current.Python})
	if wrong.Refusal == nil || wrong.Refusal.Code != wrongPlatform || wrong.Refusal.Found == 0 {
		t.Fatalf("%+v %+v", wrong, wrong.Refusal)
	}
	x.rest(t, "one", "two", begin, func() management.FileCheck {
		return x.ready(t, x.now().ID, project("django", "x", old.Python, map[string]string{"broken.py": "raise SystemExit(1)"}), management.CheckInput{Python: old.Python, Start: "python broken.py"})
	})

	// The others, with nothing but what the check suggests.
	for _, kind := range []string{"fastapi", "flask"} {
		files := project(kind, kind, current.Python, nil)
		probe := x.checked(t, "", management.CheckInput{Type: "python", Source: "files", Upload: x.upload(t, files), Python: current.Python})
		if probe.State != "ready" || probe.Detected.Framework != kind || probe.Detected.Start == "" {
			t.Fatalf("%+v %+v %+v", probe, probe.Refusal, probe.Detected)
		}
		t.Log(kind, probe.Detected.Start)
		x.begin(t, site.Spec{Domain: kind + ".test", Type: "python", Health: "/", Port: 8000}, "ghcr.io/keelstead/python", 512, func(id string) management.FileCheck {
			return x.ready(t, id, files, management.CheckInput{Python: current.Python, Start: probe.Detected.Start, Writable: data})
		}, func() {
			_, err := x.CreateDatabase(t.Context(), x.domain, site.DatabaseChoice{Name: kind})
			must(t, err)
		})
		x.page(t, kind)
	}
}

func TestGoDocker(t *testing.T) {
	name, given := os.Getenv("KEELSTEAD_TEST_GO_IMAGE"), os.Getenv("KEELSTEAD_TEST_GO_PROGRAMS")
	if name == "" {
		t.Skip("requires a disposable Docker guest")
	}
	docker := dockerFor(t)
	id := docker("image", "inspect", "--format", "{{.Id}}", name)
	docker("tag", name, "ghcr.io/keelstead/go:0")
	image := engine.OwnImage{Go: true, Version: "13", Image: "ghcr.io/keelstead/go@" + id}
	x := newProgramLab(t, loadedDocker{images: map[string]string{image.Image: id}})
	x.tools.goImages = func() []engine.OwnImage { return []engine.OwnImage{image} }
	// The ZIP says nothing about who may run the program, as one from Windows.
	project := func(version string) []byte {
		return zipOf(t, "", map[string]string{"api": labText(t, filepath.Join(given, "go-"+version)), "templates/a.html": ""})
	}
	data := []management.WritableFolder{{Path: "data", Kind: management.KeptFolder}}
	files := project("one")
	probe := x.checked(t, "", management.CheckInput{Type: "go", Source: "files", Upload: x.upload(t, files)})
	if probe.State != "ready" || probe.Detected.Start != "./api" || len(probe.Programs) != 1 {
		t.Fatalf("%+v %+v", probe, probe.Refusal)
	}
	x.begin(t, site.Spec{Domain: "api.test", Type: "go", Health: "/", Port: 8080}, "ghcr.io/keelstead/go", 256, func(id string) management.FileCheck {
		return x.ready(t, id, files, management.CheckInput{Start: probe.Detected.Start, Writable: data})
	}, func() {
		_, err := x.CreateDatabase(t.Context(), x.domain, site.DatabaseChoice{Name: "api"})
		must(t, err)
	})
	if a := x.page(t, "one"); a.Made || a.Limit != 230 || a.Go != "go"+probe.Programs[0].Go || len(a.Args) != 0 {
		t.Fatalf("%+v", a)
	}
	x.save(t, x.domain, site.CommandSet{Migration: &site.Command{Text: "./api migrate", Limit: 1}})
	applyDeployment(t, x.SiteManager, x.now(), management.SaveWorker, management.Selection{Group: "queue", Definition: management.OwnWorker, Command: "./api worker", Replicas: 1, Drain: 5})
	within(t, 20*time.Second, "worker", func() bool { return x.page(t, "one").Worker == "one" })

	begin := time.Now()
	c := x.ready(t, x.now().ID, project("two"), management.CheckInput{Start: "./api serve"})
	if out := x.update(t, management.Selection{Prepared: c.ID, Backup: true}); out.State != agent.Success {
		t.Fatal(out)
	}
	if a := x.page(t, "two"); !a.Made || !slices.Equal(a.Args, []string{"serve"}) {
		t.Fatalf("%+v", a)
	}
	within(t, 20*time.Second, "worker of the new version", func() bool { return x.page(t, "two").Worker == "two" })
	x.job(t, "./api job")
	if a := x.page(t, "two"); a.Job != "two" {
		t.Fatalf("%+v", a)
	}
	// Much more than its memory in all, but little at once: the program stays.
	if status, text, err := x.get(t, "/churn"); err != nil || status != 200 || text != "done 8" {
		t.Fatal(status, text, err)
	}
	if n := docker("inspect", "--format", "{{.RestartCount}}", x.now().Active.ContainerID); n != "0" {
		t.Fatal("restarts", n)
	}
	x.rest(t, "one", "two", begin, func() management.FileCheck {
		return x.ready(t, x.now().ID, project("two"), management.CheckInput{Start: "./api migrate"}) // It ends at once.
	})
	// Another limit counts after a restart, also inside the program.
	must(t, x.SetMemory(x.domain, 512))
	must(t, x.Lifecycle(t.Context(), x.domain, "restart", x.now().Revision))
	if a := x.page(t, "one"); a.Limit != 460 {
		t.Fatalf("%+v", a)
	}
}
