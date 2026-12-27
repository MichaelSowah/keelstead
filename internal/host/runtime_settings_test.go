// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// portDocker runs images that listen on one port and answer on one path. A
// container that was told another port has nothing that answers.
type portDocker struct {
	*testDocker
	images  map[string]site.Serving
	also    site.Serving   // Every image may listen on a second port.
	created []site.Serving // What each new container was given.
	ended   []int          // The grace period of each container that stopped.
	servers map[string]uint16
	dead    uint16
	// Give up at once where nothing answers, and not after 30 seconds.
	quick bool
	t     *testing.T
}

func (d *portDocker) Create(ctx context.Context, s site.Site, e site.Environment) (string, error) {
	at := s.As(s.Candidate)
	d.created = append(d.created, site.Serving{Port: at.Port, Health: at.Health, MemoryMiB: at.MemoryLimit(), GraceSeconds: s.Candidate.Grace()})
	return d.testDocker.Create(ctx, s, e)
}

func (d *portDocker) Binding(_ context.Context, s site.Site) (uint16, error) {
	image, ok := d.images[s.Candidate.Image]
	if !ok {
		d.t.Fatal("unknown image", s.Candidate.Image)
	}
	if at := s.As(s.Candidate); at.Port == d.also.Port {
		image = d.also
	} else if at.Port != image.Port {
		if d.quick {
			d.dead++
		}
		return d.dead, nil
	}
	return d.servers[image.Health], nil
}

func (d *portDocker) Remove(ctx context.Context, s site.Site) error {
	if s.Candidate.Step == "draining" {
		d.ended = append(d.ended, s.Candidate.Grace())
	}
	return d.testDocker.Remove(ctx, s)
}

func (d *portDocker) Stop(ctx context.Context, s site.Site) error {
	d.ended = append(d.ended, s.Candidate.Grace())
	return d.testDocker.Stop(ctx, s)
}

func listen(t *testing.T, path string) uint16 {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
}

const otherImage = stageRepo + "@" + updateDigest

func runtimeLab(t *testing.T, schema int) (SiteManager, *portDocker) {
	t.Helper()
	m, d, _ := runtimeLabKey(t, schema)
	return m, d
}

func runtimeLabKey(t *testing.T, schema int) (SiteManager, *portDocker, age.Identity) {
	t.Helper()
	m, base, key := deploymentLabKey(t, schema)
	d := &portDocker{testDocker: base, t: t, servers: map[string]uint16{"/": listen(t, "/"), "/up": listen(t, "/up")}, dead: listen(t, "never"),
		images: map[string]site.Serving{sourceImage: {Port: 8080, Health: "/"}, otherImage: {Port: 3000, Health: "/up"}}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	return m, d, key
}

// brief bounds the wait for a port where nothing answers.
func brief(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func recordedSite(t *testing.T, m SiteManager, domain string) site.Site {
	t.Helper()
	s, err := m.recorded(domain)
	must(t, err)
	return s
}

func TestRuntimeSettings(t *testing.T) {
	m, d := runtimeLab(t, 31)
	s := onlineSite(t, m, stageSource)
	d.images[sourceImage] = site.Serving{Port: 3000, Health: "/up"}
	in := management.Selection{Port: 3000, Health: "/up", Memory: 512, Grace: 40, Restart: true}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, "runtime", in)
	must(t, err)
	if *p.Running != (management.Serving{Port: 8080, Health: "/", Memory: 256, Grace: 15}) || *p.Next != (management.Serving{Port: 3000, Health: "/up", Memory: 512, Grace: 40}) ||
		!p.Restarts || p.MemorySum != 512 || p.Workers != 0 || len(p.Earlier) != 0 {
		t.Fatalf("%+v %+v %+v", p, p.Running, p.Next)
	}
	s = applyDeployment(t, m, s, "runtime", in)
	want := site.Serving{Port: 3000, Health: "/up", MemoryMiB: 512, GraceSeconds: 40}
	if s.Revision != 2 || s.Port != 3000 || s.Health != "/up" || s.MemoryMiB != 512 || s.GraceSeconds != 40 || s.Active.Serving != want || s.Active.Image != sourceImage || s.Candidate.Open() {
		t.Fatal(s)
	}
	if d.created[1] != want || !slices.Equal(d.ended, []int{40}) {
		t.Fatal(d.created, d.ended)
	}
	list, err := m.ManagementReleases(t.Context(), s.ID, 10)
	must(t, err)
	if list[0].Action != "runtime" {
		t.Fatal(list)
	}
	// Stop waits as long as this version may take.
	s = applyDeployment(t, m, s, "stop", management.Selection{})
	if d.ended[1] != 40 {
		t.Fatal(d.ended)
	}
	folderReviews{t, m}.refused(s, "runtime", in, "site_stopped")
}

func TestRuntimeForLater(t *testing.T) {
	m, d := runtimeLab(t, 31)
	s := onlineSite(t, m, stageSource)
	later := management.Selection{Memory: 512, Grace: 30}
	s = applyDeployment(t, m, s, "runtime", later)
	if s.Revision != 1 || s.MemoryMiB != 512 || s.GraceSeconds != 30 || s.Active.Serving.MemoryMiB != 256 || s.Active.Grace() != 15 || len(d.created) != 1 {
		t.Fatal(s, d.created)
	}
	out, err := m.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	if r := out.Runtime; r.Memory.Active != int64(256) || r.Memory.Saved != int64(512) || r.Grace.Active != 15 || r.Grace.Saved != 30 || r.Port.Active != 8080 || !r.Port.Editable || r.Health.Saved != "/" {
		data, _ := json.Marshal(r)
		t.Fatal(string(data))
	}
	_, err = m.ChangeSettings(s.Domain, map[string]site.Setting{"MARKER": {Value: "one"}})
	must(t, err)
	// A restart for one value also applies the ones that waited, and says so.
	in := management.Selection{Health: "/", Restart: true}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, "runtime", in)
	must(t, err)
	if !slices.Equal(p.Earlier, []string{"memory", "grace", "variables"}) || p.Running.Memory != 256 || p.Next.Memory != 512 || p.Next.Grace != 30 {
		t.Fatalf("%+v %+v %+v", p.Earlier, p.Running, p.Next)
	}
	if p, _, err = m.ManagementDeployment(t.Context(), s.ID, "runtime", management.Selection{Memory: 300, Restart: true}); err != nil || !slices.Equal(p.Earlier, []string{"grace", "variables"}) {
		t.Fatal(p.Earlier, err)
	}
	j, r := reviewDeployment(t, m, s, "runtime", in)
	must(t, m.SetMemory(s.Domain, 1024))
	if got := m.Execute(t.Context(), j, r, func() bool { t.Fatal("started"); return true }); got.Info != "stale_plan" {
		t.Fatal(got)
	}
	s = applyDeployment(t, m, s, "runtime", in)
	if s.Active.Serving != (site.Serving{Port: 8080, Health: "/", MemoryMiB: 1024, GraceSeconds: 30}) || s.Active.Config != s.Config {
		t.Fatal(s.Active)
	}
}

func TestRuntimeFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		in     management.Selection
		breaks func(*portDocker)
		info   string
	}{
		"port":   {management.Selection{Port: 4000, Memory: 512, Restart: true}, func(*portDocker) {}, "checks_failed"},
		"path":   {management.Selection{Health: "/missing", Restart: true}, func(*portDocker) {}, "checks_failed"},
		"memory": {management.Selection{Memory: 4096, Restart: true}, func(d *portDocker) { d.startErr = &engine.MemoryError{Needed: 4352, Free: 700} }, "capacity: 4352 MiB needed, 700 MiB free"},
		"start":  {management.Selection{Grace: 5, Restart: true}, func(d *portDocker) { d.startErr = errors.New("secret") }, "restart_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, d := runtimeLab(t, 31)
			s := onlineSite(t, m, stageSource)
			j, r := reviewDeployment(t, m, s, "runtime", tc.in)
			tc.breaks(d)
			out := m.Execute(brief(t), j, r, func() bool { return true })
			if out != (agent.Result{State: agent.Failed, Info: tc.info}) || m.Recover(j) != out {
				t.Fatal(out, m.Recover(j))
			}
			after := recordedSite(t, m, s.Domain)
			if after.Spec != s.Spec || after.MemoryMiB != s.MemoryMiB || after.GraceSeconds != 0 || after.Active.ID != s.Active.ID || after.Revision != 1 || after.Candidate.Open() || len(d.ended) != 0 {
				t.Fatal("changed by a failed attempt", after)
			}
			rev, tried, err := m.ManagementRuntime(t.Context(), j.ID)
			must(t, err)
			at := s.Serve(tc.in.Serving())
			if rev != 0 || tried.Port != at.Port || tried.Health != at.Health {
				t.Fatal(rev, tried)
			}
		})
	}
}

func TestRuntimeRefusals(t *testing.T) {
	base, _ := runtimeLab(t, 31)
	m := folderReviews{t, base}
	s, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	m.refused(s, "runtime", management.Selection{Port: 3000, Restart: true}, "deployment_required")
	must(t, m.Authorize(s.Domain, stageRepo))
	c, err := m.Launch(t.Context(), s.Domain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	for field, in := range map[string]management.Selection{
		"port": {Port: 15000, Restart: true}, "healthPath": {Health: "up", Restart: true}, "graceSeconds": {Grace: 61}, "memoryMiB": {Memory: 100},
	} {
		m.refused(s, "runtime", in, "invalid")
		if _, _, err = m.ManagementDeployment(t.Context(), s.ID, "runtime", in); site.RefusedField(err) != field {
			t.Error(field, err)
		}
	}
	// A port that only waits would never be checked.
	m.refused(s, "runtime", management.Selection{Port: 3000}, "invalid")
	if m.ChangeRuntime(t.Context(), s.Domain, site.Serving{Port: 3000}, false, 1) == nil || m.ChangeRuntime(t.Context(), s.Domain, site.Serving{GraceSeconds: 5}, true, 7) == nil {
		t.Fatal("accepted")
	}
	c, err = m.Launch(t.Context(), s.Domain, sourceImage, 1)
	must(t, err)
	m.refused(s, "runtime", management.Selection{Grace: 5}, "candidate_pending")
	must(t, m.Discard(s.Domain, c.ID))

	static, err := m.Create(site.Spec{Domain: "files.test", Type: "static", Health: "/"})
	must(t, err)
	m.refused(static, "runtime", management.Selection{Memory: 512}, "invalid")
	out, err := m.ManagementSettings(t.Context(), static.ID)
	must(t, err)
	if r := out.Runtime; r.Health.Editable || r.Health.Reason != "fixed" || r.Port != nil || r.Memory != nil {
		t.Fatal(r)
	}
}

// Before the upgrade everything of v0.4.2 works, and the new choices name
// what is missing.
func TestRuntimeBeforeUpgrade(t *testing.T) {
	base, d := runtimeLab(t, 30)
	m := folderReviews{t, base}
	s := onlineSite(t, base, stageSource)
	for op, in := range map[string]management.Selection{
		"runtime": {Port: 3000, Restart: true}, "update": {Digest: updateDigest, Port: 3000}, "launch": {Digest: updateDigest, Health: "/up"},
	} {
		m.refused(s, op, in, "upgrade_required")
	}
	m.refused(s, "runtime", management.Selection{Memory: 512}, "upgrade_required")
	s = applyDeployment(t, base, s, "memory", management.Selection{Memory: 512})
	s = applyDeployment(t, base, s, "restart", management.Selection{})
	d.images[otherImage] = site.Serving{Port: 8080, Health: "/"}
	s = applyDeployment(t, base, s, "update", management.Selection{Digest: updateDigest})
	if s.Revision != 3 || s.Active.Serving != (site.Serving{}) || d.created[2].MemoryMiB != 512 || d.ended[1] != 15 {
		t.Fatal(s, d.created, d.ended)
	}
	p, _, err := m.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !p.Eligible || p.Running != nil || p.Next != nil || p.RanWith != nil {
		t.Fatalf("%+v", p)
	}
	out, err := m.ManagementSettings(t.Context(), s.ID)
	must(t, err)
	if r := out.Runtime; r.Port.Editable || r.Port.Reason != "upgrade_required" || r.Memory.Saved != int64(512) {
		t.Fatal(r)
	}
}

// The first change of the port comes after the upgrade, and the rollback goes
// to a version from before it.
func TestPortAcrossUpgrade(t *testing.T) {
	m, d := runtimeLab(t, 30)
	s := onlineSite(t, m, stageSource)
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.UpgradeServingSchema(t.Context(), uuid.NewString())
	}))
	in := management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, "update", in)
	must(t, err)
	if *p.Running != (management.Serving{Port: 8080, Health: "/"}) || *p.Next != (management.Serving{Port: 3000, Health: "/up"}) {
		t.Fatal(p.Running, p.Next)
	}
	s = applyDeployment(t, m, s, "update", in)
	if s.Port != 3000 || s.Health != "/up" || s.Active.Image != otherImage || s.Revision != 2 {
		t.Fatal(s)
	}
	s = applyDeployment(t, m, s, "runtime", management.Selection{Memory: 512, Grace: 30, Restart: true})
	back, _, err := m.ManagementRollback(t.Context(), s.ID)
	must(t, err)
	if !back.Eligible || back.TargetRevision != 1 || *back.Running != (management.Serving{Port: 3000, Health: "/up", Memory: 512, Grace: 30}) ||
		*back.Next != (management.Serving{Port: 8080, Health: "/", Memory: 512, Grace: 30}) || *back.RanWith != (management.Limits{Grace: 15}) {
		t.Fatalf("%+v %+v %+v", back.Running, back.Next, back.RanWith)
	}
	for rev, want := range map[int64]int{1: 8080, 2: 3000} {
		v, err := m.ManagementRelease(t.Context(), s.ID, rev)
		must(t, err)
		if v.Port != want || v.RanWith.Grace != 15 {
			t.Fatal(rev, v)
		}
	}
	must(t, m.Rollback(t.Context(), s.Domain, s.Revision))
	s = recordedSite(t, m, s.Domain)
	if s.Port != 8080 || s.Health != "/" || s.MemoryMiB != 512 || s.GraceSeconds != 30 || s.Active.Image != sourceImage {
		t.Fatal(s)
	}
	if last := d.created[len(d.created)-1]; last != (site.Serving{Port: 8080, Health: "/", MemoryMiB: 512, GraceSeconds: 30}) {
		t.Fatal(last)
	}
}

func TestUpdatePort(t *testing.T) {
	m, d := runtimeLab(t, 31)
	d.quick = true
	s := onlineSite(t, m, stageSource)
	// The new image listens elsewhere. Without its port it never goes online.
	j, r := reviewDeployment(t, m, s, "update", management.Selection{Digest: updateDigest})
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Failed, Info: "readiness_failed"}) {
		t.Fatal(out)
	}
	if _, tried, err := m.ManagementRuntime(t.Context(), j.ID); err != nil || tried.Port != 8080 || tried.Health != "/" {
		t.Fatal(tried, err)
	}
	if now := recordedSite(t, m, s.Domain); now.Active.ID != s.Active.ID || now.Candidate.Open() || now.Port != 8080 || len(d.ended) != 0 {
		t.Fatal(now)
	}
	// Launch keeps the port with the private version until it goes online.
	in := management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"}
	s = applyDeployment(t, m, s, "launch", in)
	if s.Port != 8080 || s.Candidate.Serving.Port != 3000 || s.Candidate.Step != "ready" {
		t.Fatal(s)
	}
	id := s.Candidate.ID
	c, err := m.ManagementCandidate(t.Context(), s.ID)
	must(t, err)
	if c.Candidate.Port != 3000 || c.Candidate.Health != "/up" {
		t.Fatal(c.Candidate)
	}
	if _, err = m.LaunchServing(t.Context(), s.Domain, otherImage, nil, site.Serving{Port: 3001}, 1); err == nil {
		t.Fatal("reused a private version on another port")
	}
	live := management.Selection{Candidate: id, Visibility: "local"}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, "activate", live)
	must(t, err)
	if p.Running.Port != 8080 || p.Next.Port != 3000 {
		t.Fatal(p.Running, p.Next)
	}
	s = applyDeployment(t, m, s, "activate", live)
	if s.Port != 3000 || s.Health != "/up" || s.Active.ID != id {
		t.Fatal(s)
	}
}

func TestProxyHealth(t *testing.T) {
	m, d := runtimeLab(t, 31)
	up := false
	m.connect = func() (candidateEngine, error) { return &portLab{testDocker: d.testDocker, ports: "32768 60999"}, nil }
	url := localUpstream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && !(up && r.URL.Path == "/up") {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	s, err := m.Create(site.Spec{Domain: "api.test", Type: "proxy", Health: "/"})
	must(t, err)
	_, err = m.AuthorizeOrigin(t.Context(), s.Domain, url, false)
	must(t, err)
	c, err := m.Prepare(t.Context(), s.Domain, "proxy", url, 0, false)
	must(t, err)
	must(t, m.Activate(t.Context(), s.Domain, c.ID, "local", 0))
	s = recordedSite(t, m, s.Domain)
	folderReviews{t, m}.refused(s, "runtime", management.Selection{Port: 3000, Restart: true}, "invalid")
	in := management.Selection{Health: "/up", Restart: true}
	j, r := reviewDeployment(t, m, s, "runtime", in)
	if out := m.Execute(t.Context(), j, r, func() bool { return true }); out != (agent.Result{State: agent.Failed, Info: "checks_failed"}) {
		t.Fatal(out)
	}
	if now := recordedSite(t, m, s.Domain); now.Health != "/" || now.Candidate.Open() || now.Active.Digest != s.Active.Digest {
		t.Fatal(now)
	}
	up = true
	s = applyDeployment(t, m, s, "runtime", in)
	if s.Health != "/up" || s.Revision != 2 {
		t.Fatal(s)
	}
	must(t, m.Rollback(t.Context(), s.Domain, 2))
	if s = recordedSite(t, m, s.Domain); s.Health != "/" {
		t.Fatal(s)
	}
}

// Killed at any moment, a site has the old values or the new ones.
func TestRuntimeCrash(t *testing.T) {
	if root := os.Getenv("KS_UPDATE_CHILD"); root != "" {
		updateCrashChild(t, root)
		return
	}
	var lock sync.Mutex
	seen := map[string]int{}
	t.Run("points", func(t *testing.T) {
		for n := 1; n <= 24; n++ {
			t.Run(strconv.Itoa(n), func(t *testing.T) {
				t.Parallel()
				row := crashRuntime(t, n)
				lock.Lock()
				defer lock.Unlock()
				seen[row]++
			})
		}
	})
	t.Log(seen)
	for _, row := range []string{"nothing", "switched", "finished"} {
		if seen[row] == 0 {
			t.Error("never interrupted at:", row)
		}
	}
}

func crashRuntime(t *testing.T, point int) string {
	m, d := deploymentLabAt(t, 31)
	s := onlineSite(t, m, stageSource)
	routes := m.router.(*testRoutes)
	root := filepath.Dir(m.host.data)
	saved, e := json.Marshal(routes.file)
	must(t, e)
	must(t, os.WriteFile(root+"/routes.json", saved, 0600))
	in := management.Selection{Port: 3000, Health: "/up", Memory: 512, Grace: 40, Restart: true}
	j, r := reviewDeployment(t, m, s, "runtime", in)
	job, e := json.Marshal(j)
	must(t, e)
	input, e := json.Marshal(r)
	must(t, e)
	child := exec.Command(os.Args[0], "-test.run=^TestRuntimeCrash$")
	child.Env = append(os.Environ(), "KS_UPDATE_CHILD="+root, "KS_POINT="+strconv.Itoa(point), "KS_JOB="+string(job), "KS_INPUT="+string(input), "KS_PORT="+strconv.Itoa(int(d.port)))
	log, err := child.CombinedOutput()
	finished := err == nil
	if !finished && (child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL) {
		t.Fatalf("missing kill %v %s", err, log)
	}
	must(t, json.Unmarshal(read(t, root+"/routes.json"), &routes.file))
	values := func(s site.Site) string {
		return strings.Join([]string{strconv.Itoa(s.Port), s.Health, strconv.FormatInt(s.MemoryLimit(), 10), strconv.Itoa(s.GraceLimit())}, " ")
	}
	const before, changed = "8080 / 256 15", "3000 /up 512 40"
	// Even before the repair the values belong to the version online.
	if now := recordedSite(t, m, s.Domain); values(now) != map[int64]string{1: before, 2: changed}[now.Revision] {
		t.Fatal("mixture", now)
	}
	repairEngine(&m, d)
	got := m.Recover(j)
	if again := m.Recover(j); again != got {
		t.Fatal("changed its mind", got, again)
	}
	after := recordedSite(t, m, s.Domain)
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if e := requireSettled(db); e != nil {
			return e
		}
		items, e := db.Sites()
		if e != nil {
			return e
		}
		want, e := routing.Render(items)
		if e == nil && !equal(want, routes.file) {
			t.Fatal("visitors do not reach the recorded version")
		}
		return e
	}))
	if after.Candidate.Open() {
		t.Fatal("left a private copy", after.Candidate)
	}
	if after.Revision == 2 {
		if got.State != agent.Success || values(after) != changed || after.Active.Serving.Port != 3000 {
			t.Fatal(got, after)
		}
		if finished {
			return "finished"
		}
		return "switched"
	}
	if after.Active.ID != s.Active.ID || got.State != agent.Failed || values(after) != before {
		t.Fatal(got, after)
	}
	after = applyDeployment(t, m, after, "runtime", in)
	if values(after) != changed {
		t.Fatal(after)
	}
	return "nothing"
}
