// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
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

const (
	// It has no code for a stop, and holds every connection for as long as it can.
	labServer = `const http = require('node:http'), fs = require('node:fs'), v8 = require('node:v8');
const db = new (require('pg').Pool)({ connectionString: process.env.DATABASE_URL });
const write = f => { try { fs.writeFileSync(f, 'x'); return 'yes' } catch (e) { return e.code } };
const read = f => { try { return fs.readFileSync(f, 'utf8').trim() } catch (e) { return e.code } };
const held = [];
http.createServer(async (q, r) => {
  if (q.url === '/heap') for (;;) held.push(new Array(1e5).fill(Math.random()));
  if (q.url === '/buffers') for (;;) held.push(Buffer.alloc(16 << 20, 1));
  try {
    const { rows } = await db.query("SELECT current_user AS name, to_regclass('made') IS NOT NULL AS made");
    r.end(JSON.stringify({ version: read('/app/version.txt'), node: process.versions.node, user: rows[0].name, made: rows[0].made, first: read('/proc/1/comm'), uid: process.getuid(),
      heap: Math.round(v8.getHeapStatistics().heap_size_limit / 1048576), code: write('/app/server.js'), cache: write('/app/.next/cache/x'), kept: write('/app/.data/x'),
      prepared: read('/app/.next/cache/prepared'), worker: read('/app/.data/worker'), job: read('/app/.data/job'), npm: fs.existsSync('/usr/local/bin/npm') || fs.existsSync('/usr/local/bin/npx'),
      args: process.execArgv, port: process.env.PORT, env: process.env.NODE_ENV }));
  } catch (e) { r.statusCode = 500; r.end(String(e)) }
}).on('upgrade', (q, s) => {
  s.on('error', () => {}).on('data', d => s.write(read('/app/version.txt') + ' ' + d));
  s.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n');
}).listen(+process.env.PORT, process.env.HOST, () => console.log('listening\n' + process.env.DATABASE_URL));
`
	labMigrate = `const db = new (require('pg').Client)({ connectionString: process.env.DATABASE_URL });
db.connect().then(() => db.query('CREATE TABLE IF NOT EXISTS made(id int)')).then(() => db.query('GRANT SELECT ON made TO PUBLIC')).then(() => db.end()).then(() => console.log('migrated with', process.version));
`
	labWorker = `const fs = require('node:fs');
setInterval(() => fs.writeFileSync('/app/.data/worker', fs.readFileSync('/app/version.txt')), 100);
`
	labJob = `const db = new (require('pg').Client)({ connectionString: process.env.DATABASE_URL });
db.connect().then(() => db.query('SELECT count(*) FROM made')).then(() => db.end()).then(() => require('node:fs').writeFileSync('/app/.data/job', process.version + ' ' + process.env.NODE_ENV));
`
)

// zipOf packs a folder of this machine and more files.
func zipOf(t *testing.T, dir string, more map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	must(t, w.AddFS(os.DirFS(dir)))
	for name, text := range more {
		f, err := w.Create(name)
		must(t, err)
		_, err = io.WriteString(f, text)
		must(t, err)
	}
	must(t, w.Close())
	return b.Bytes()
}

// TestNodeDocker is opt-in and runs through scripts/acceptance/node/lab.sh in a
// disposable guest: real Docker, a real PostgreSQL, our Node.js images, the
// driver from npm and a real build of Next.js. Only Caddy, the registry and the
// host's service checks are not real.
func TestNodeDocker(t *testing.T) {
	names := strings.Fields(os.Getenv("KEELSTEAD_TEST_NODE_IMAGES"))
	if len(names) == 0 {
		t.Skip("requires a disposable Docker guest")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	loaded := loadedDocker{images: map[string]string{}}
	var images []engine.OwnImage
	for i, name := range names {
		id := docker("image", "inspect", "--format", "{{.Id}}", name)
		docker("tag", name, fmt.Sprint("ghcr.io/keelstead/node:", i))
		facts := strings.Fields(docker("run", "--rm", "--network", "none", name, "node", "-p", "process.versions.node.split('.')[0]+' '+process.versions.node+' '+process.versions.modules"))
		image := "ghcr.io/keelstead/node@" + id
		loaded.images[image] = id
		images = append(images, engine.OwnImage{Node: facts[0], Version: facts[1], ABI: facts[2], Image: image})
	}
	x := &deployLab{sourceLab: newNodeCheckLab(t)}
	x.tools = siteTools{}
	x.connectFiles(t, &x.SiteManager)
	x.tools.nodeImages = func() []engine.OwnImage { return images }
	x.connect = func() (candidateEngine, error) {
		d, err := engine.Local()
		if err != nil {
			return nil, err
		}
		return loadedDocker{d, loaded.images}, nil
	}
	check := func(id string, data []byte, in management.CheckInput) management.FileCheck {
		t.Helper()
		in.Source, in.Upload = "files", x.upload(t, data)
		c := x.checked(t, id, in)
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		return c
	}
	first := func(domain string, c func(id string) management.FileCheck, before func()) {
		t.Helper()
		x.domain = domain
		_, err := x.Create(site.Spec{Domain: domain, Type: "node", Health: "/", Port: 3000})
		must(t, err)
		must(t, x.Authorize(domain, "ghcr.io/keelstead/node"))
		must(t, x.SetMemory(domain, 512)) // As the form does.
		before()
		v, err := x.LaunchPrepared(t.Context(), domain, c(x.now().ID).ID, nil, 0)
		must(t, err)
		must(t, x.Activate(t.Context(), domain, v.ID, "local", 0))
	}
	get := func(address string) (int, string, error) {
		r, err := http.NewRequestWithContext(t.Context(), "GET", fmt.Sprintf("http://127.0.0.1:%d%s", x.now().Active.Port, address), nil)
		must(t, err)
		r.Host = x.domain
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			return 0, "", err
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		return res.StatusCode, string(data), err
	}
	type answer struct {
		Version, Node, User, First, Code, Cache, Kept, Prepared, Worker, Job, Port, Env string
		Made, Npm                                                                       bool
		Heap, UID                                                                       int
		Args                                                                            []string
	}
	page := func(want string) (a answer) {
		t.Helper()
		_, text, err := get("/")
		must(t, err)
		if err := json.Unmarshal([]byte(text), &a); err != nil {
			t.Fatal(err, text)
		}
		if a.Version != want || a.User == "" || a.First != "docker-init" || a.UID != 65532 || a.Code != "EROFS" || a.Cache != "yes" || a.Kept != "yes" || a.Npm || a.Port != "3000" || a.Env != "production" {
			t.Fatalf("%s instead of version %s", text, want)
		}
		// 60 % of 512 MiB, and what Node.js adds for new objects.
		if limit := int(x.now().MemoryLimit()); a.Heap < limit*55/100 || a.Heap > limit*78/100 {
			t.Fatal("memory for the program", a.Heap)
		}
		return
	}
	within := func(limit time.Duration, what string, done func() bool) {
		t.Helper()
		begin := time.Now()
		for !done() {
			if time.Since(begin) > limit {
				t.Fatal(what, "not after", limit)
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("%s after %v", what, time.Since(begin).Round(100*time.Millisecond))
	}
	modules := os.Getenv("KEELSTEAD_TEST_NODE_DRIVER") // A folder with node_modules/pg.
	project := func(version string) []byte {
		t.Helper()
		return zipOf(t, modules, map[string]string{"server.js": labServer, "app/start.js": "require('../server.js');", "migrate.js": labMigrate, "worker.js": labWorker, "job.js": labJob,
			"prepare.js": "require('node:fs').writeFileSync('/app/.next/cache/prepared', process.env.NODE_ENV); process.env.DATABASE_URL || process.exit(3)", ".next/BUILD_ID": version, "version.txt": version})
	}

	// The first version. Then the database has its table, made by a command.
	first("api.test", func(id string) management.FileCheck {
		return check(id, project("one"), management.CheckInput{Node: images[0].Node, Start: "node server.js", Writable: nextCache})
	}, func() {
		_, err := x.CreateDatabase(t.Context(), x.domain, site.DatabaseChoice{Name: "api"})
		must(t, err)
	})
	if a := page("one"); a.Node != images[0].Version || a.Made || a.Prepared != "ENOENT" || len(a.Args) != 0 {
		t.Fatalf("%+v", a)
	}
	x.save(t, x.domain, site.CommandSet{Migration: &site.Command{Text: "node migrate.js", Limit: 1}, Files: []site.Command{{Text: "node prepare.js", Limit: 1}}})
	applyDeployment(t, x.SiteManager, x.now(), management.SaveWorker, management.Selection{Group: "queue", Definition: management.OwnWorker, Command: "node worker.js", Replicas: 1, Drain: 5})
	within(20*time.Second, "worker", func() bool { return page("one").Worker == "one" })

	// Somebody is connected during the next deployment, which changes the version
	// of Node.js and the start command too.
	conn, err := net.Dial("tcp", fmt.Sprint("127.0.0.1:", x.now().Active.Port))
	must(t, err)
	defer conn.Close()
	must(t, conn.SetDeadline(time.Now().Add(3*time.Minute)))
	_, err = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: api.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
	must(t, err)
	lines := bufio.NewReader(conn)
	for {
		line, err := lines.ReadString('\n')
		must(t, err)
		if line == "\r\n" {
			break
		}
	}
	talk := func() (string, error) {
		if _, err := io.WriteString(conn, "hello\n"); err != nil {
			return "", err
		}
		line, err := lines.ReadString('\n')
		return strings.TrimSpace(line), err
	}
	if got, err := talk(); err != nil || got != "one hello" {
		t.Fatal(got, err)
	}
	begin := time.Now()
	c := check(x.now().ID, project("two"), management.CheckInput{Node: images[len(images)-1].Node, Start: "node --enable-source-maps app/start.js"})
	if got, err := talk(); err != nil || got != "one hello" {
		t.Fatal("the check ends connections", got, err)
	}
	out := x.update(t, management.Selection{Prepared: c.ID, Backup: true})
	if out.State != agent.Success {
		t.Fatal(out)
	}
	t.Log("check and deployment with an open connection took", time.Since(begin).Round(100*time.Millisecond))
	if got, err := talk(); err == nil {
		t.Fatal("the version before still answers", got)
	}
	if a := page("two"); a.Node != images[len(images)-1].Version || !a.Made || a.Prepared != "production" || len(a.Args) != 1 || a.Args[0] != "--enable-source-maps" {
		t.Fatalf("%+v", a)
	}
	within(20*time.Second, "worker of the new version", func() bool { return page("two").Worker == "two" })

	// A cron job has the Node.js, the database and the folders of the site.
	applyDeployment(t, x.SiteManager, x.now(), management.SaveCron, cronForm("", "Nightly", "* * * * *", "node job.js"))
	state, err := x.ManagementCron(t.Context(), x.now().ID)
	must(t, err)
	run, err := x.startCron(t.Context(), activity.Run{ID: uuid.NewString(), Job: state.Jobs[0].ID, Site: x.now().ID, Due: time.Now().UTC().Truncate(time.Minute), Manual: true})
	if err != nil || run.State != "running" {
		t.Fatal(run, err)
	}
	must(t, x.followCron(t.Context(), run))
	if a := page("two"); a.Job != "v"+images[len(images)-1].Version+" production" {
		t.Fatalf("%+v", a)
	}
	// The page Logs has what the program prints, without the password.
	logs, _, err := x.ManagementLogs(t.Context(), x.now().ID, begin, time.Now(), 50)
	must(t, err)
	var printed string
	for _, l := range logs.Lines {
		printed += l.Text + "\n"
	}
	if printed != "listening\n[redacted]\n" {
		t.Fatalf("%+v", logs)
	}

	// A program that uses too much memory ends alone, and starts again.
	for _, address := range []string{"/heap", "/buffers"} {
		if status, text, err := get(address); err == nil {
			t.Fatal(address, status, text)
		}
		within(40*time.Second, "back after "+address, func() bool { _, _, err := get("/"); return err == nil })
		page("two")
	}
	t.Log("restarts", docker("inspect", "--format", "{{.RestartCount}} {{.State.OOMKilled}}", x.now().Active.ContainerID))

	begin = time.Now()
	must(t, x.Lifecycle(t.Context(), x.domain, "stop", x.now().Revision))
	if took := time.Since(begin); took > 8*time.Second {
		t.Fatal("a program without code for a stop took", took)
	}
	must(t, x.Lifecycle(t.Context(), x.domain, "start", x.now().Revision))
	page("two")
	must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
	if a := page("one"); a.Node != images[0].Version || len(a.Args) != 0 {
		t.Fatalf("%+v", a)
	}
	// Another memory limit counts after a restart, also inside Node.js.
	must(t, x.SetMemory(x.domain, 768))
	must(t, x.Lifecycle(t.Context(), x.domain, "restart", x.now().Revision))
	page("one")
	if left := docker("ps", "-aq", "--filter", "status=exited"); left != "" {
		t.Fatal("left containers", left)
	}

	// A copy tries other files with another command, and production takes both.
	x.staged(t)
	c = check(x.now().ID, project("three"), management.CheckInput{Node: images[0].Node, Start: "node app/start.js"})
	st := applyDeployment(t, x.SiteManager, x.stage(t), "stage-launch", management.Selection{Prepared: c.ID})
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	if args := docker("inspect", "--format", "{{.Path}} {{join .Args \" \"}}", st.Active.ContainerID); args != "node app/start.js" {
		t.Fatal(args)
	}
	page("one")
	now := applyDeployment(t, x.SiteManager, x.now(), "stage-promote", management.Selection{})
	if a := page("three"); now.Active.Tree.StartLine() != "node app/start.js" || !a.Made || a.Prepared != "production" {
		t.Fatalf("%+v %+v", a, now.Active)
	}

	// A program that ends at once leaves the version online.
	c = check(x.now().ID, zipOf(t, modules, map[string]string{"server.js": "process.exit(1)", ".next/BUILD_ID": "x"}), management.CheckInput{Start: "node server.js"})
	online := x.now()
	if out = x.update(t, management.Selection{Prepared: c.ID, Backup: true}); out.State != agent.Failed || x.now().Active != online.Active {
		t.Fatal(out)
	}
	page("three")

	// A real build, with nothing but what the check suggests.
	for _, i := range images {
		next := zipOf(t, os.Getenv("KEELSTEAD_TEST_NODE_NEXT"), nil)
		probe := x.checked(t, "", management.CheckInput{Type: "node", Source: "files", Upload: x.upload(t, next), Node: i.Node})
		if probe.State != "ready" || probe.Detected.Start != "node server.js" {
			t.Fatalf("%+v %+v", probe, probe.Refusal)
		}
		first("next"+i.Node+".test", func(id string) management.FileCheck {
			return check(id, next, management.CheckInput{Node: i.Node, Start: probe.Detected.Start, Writable: probe.Detected.Writable})
		}, func() {})
		if status, text, err := get("/"); err != nil || status != 200 || !strings.Contains(text, "<html") {
			t.Fatal(status, text, err)
		}
		if log := docker("logs", x.now().Active.ContainerID); strings.Contains(log, "EROFS") || strings.Contains(log, "EACCES") {
			t.Error("Next.js misses a folder", log)
		}
	}
}
