// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// boxState are the containers of a test, in a file so that they outlive a
// process that is killed.
type boxState struct {
	Boxes map[string]*box // By version.
	Both  []string        // Versions that ran at once on the same folders.
	Order []string
	Sick  []string          // Images whose health page answers 500.
	Dies  map[string]string // Images whose program ends, with its last words.
}

type box struct {
	Site, Image, State string
	Started            time.Time
}

// boxDocker knows which version runs, unlike the engines of other tests.
type boxDocker struct {
	*setupDocker
	path string
	at   *crashPoint
	lock *sync.Mutex
}

func (d boxDocker) change(f func(*boxState)) boxState {
	d.lock.Lock()
	defer d.lock.Unlock()
	v := boxState{Boxes: map[string]*box{}, Dies: map[string]string{}}
	raw, err := os.ReadFile(d.path)
	if err == nil {
		err = json.Unmarshal(raw, &v)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		panic(err)
	}
	if f == nil {
		return v
	}
	f(&v)
	if raw, err = json.Marshal(v); err == nil {
		// A reader in another process never sees half of it.
		if err = os.WriteFile(d.path+".new", raw, 0600); err == nil {
			err = os.Rename(d.path+".new", d.path)
		}
	}
	if err != nil {
		panic(err)
	}
	return v
}

func (d boxDocker) hit() {
	if d.at != nil {
		d.at.hit()
	}
}

func (d boxDocker) CheckFolder(context.Context, site.Site) (string, error) {
	d.hit()
	return "", d.folderErr
}
func (d boxDocker) Create(ctx context.Context, s site.Site, env site.Environment) (string, error) {
	d.hit()
	id, err := d.setupDocker.Create(ctx, s, env)
	d.change(func(v *boxState) {
		v.Boxes[s.Candidate.ID] = &box{Site: s.ID, Image: s.Candidate.Image, State: "stopped"}
	})
	d.hit()
	return id, err
}
func (d boxDocker) Start(ctx context.Context, s site.Site) error {
	d.hit()
	if err := d.setupDocker.Start(ctx, s); err != nil {
		return err
	}
	d.change(func(v *boxState) {
		b := v.Boxes[s.Candidate.ID]
		for id, other := range v.Boxes {
			if id != s.Candidate.ID && other.Site == b.Site && other.State == "running" {
				v.Both = append(v.Both, id+" "+s.Candidate.ID)
			}
		}
		b.State, b.Started = "running", time.Now()
		if _, ends := v.Dies[b.Image]; ends {
			b.State = "stopped"
		}
		v.Order = append(v.Order, "start "+s.Candidate.ID)
	})
	d.hit()
	return nil
}
func (d boxDocker) Stop(_ context.Context, s site.Site) error {
	d.hit()
	if d.stopErr != nil {
		return d.stopErr
	}
	d.change(func(v *boxState) {
		if b := v.Boxes[s.Candidate.ID]; b != nil {
			b.State = "stopped"
			v.Order = append(v.Order, "stop "+s.Candidate.ID)
		}
	})
	d.hit()
	return nil
}
func (d boxDocker) Remove(ctx context.Context, s site.Site) error {
	d.hit()
	err := d.setupDocker.Remove(ctx, s)
	if err == nil {
		d.change(func(v *boxState) { delete(v.Boxes, s.Candidate.ID) })
	}
	d.hit()
	return err
}
func (d boxDocker) Binding(ctx context.Context, s site.Site) (uint16, error) {
	d.hit()
	// As in Docker, a container that ended has no port.
	if b := d.change(nil).Boxes[s.Candidate.ID]; b != nil && b.State != "running" {
		return 0, errors.New("missing loopback binding")
	}
	return d.setupDocker.Binding(ctx, s)
}
func (d boxDocker) Inspect(_ context.Context, s site.Site) (site.Runtime, error) {
	b := d.change(nil).Boxes[s.Candidate.ID]
	if b == nil {
		return site.Runtime{State: "missing"}, nil
	}
	return site.Runtime{State: b.State, StartedAt: b.Started}, nil
}
func (d boxDocker) StartCommand(ctx context.Context, s site.Site, env site.Environment, r engine.CommandRun) error {
	d.hit()
	err := d.setupDocker.StartCommand(ctx, s, env, r)
	d.hit()
	return err
}
func (d boxDocker) WaitCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	d.hit()
	defer d.hit()
	return d.setupDocker.WaitCommand(ctx, s, r)
}
func (d boxDocker) Logs(_ context.Context, s site.Site, _ int, _ bool, out io.Writer, _ []string) error {
	v := d.change(nil)
	if b := v.Boxes[s.Candidate.ID]; b != nil {
		_, err := io.WriteString(out, v.Dies[b.Image])
		return err
	}
	return nil
}

// boxRoutes keep the live routes across a kill.
type boxRoutes struct {
	*testRoutes
	at   *crashPoint
	path string
}

func (r boxRoutes) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	return (&crashRoutes{r.testRoutes, r.at, r.path}).Install(ctx, from, to, recovering)
}

// refusingRoutes never reach the versions of one image.
type refusingRoutes struct {
	*testRoutes
	image string
}

func (r refusingRoutes) Verify(ctx context.Context, s site.Site) error {
	if s.Active.Image == r.image {
		return errors.New("wrong revision")
	}
	return r.testRoutes.Verify(ctx, s)
}

// boxLab has a Docker site online with one kept folder.
type boxLab struct {
	*setupHost
	box  boxDocker
	id   string
	root string
}

const boxDomain = "store.test"

func imageForm(folders ...string) *management.Setup {
	folder := ""
	f := &management.Setup{Type: "docker", Access: "public", Domain: boxDomain, Image: stageRepo + ":1.0", Digest: updateDigest,
		Port: 8080, Health: "/", Folder: &folder, Memory: 512}
	for _, path := range folders {
		f.Writable = append(f.Writable, management.WritableFolder{Path: path, Kind: "kept"})
	}
	return f
}

func newBoxLab(t *testing.T, folders ...string) *boxLab {
	t.Helper()
	h := emptyBoxLab(t)
	h.id = uuid.NewString()
	if j, out := h.run(t, h.id, "setup", imageForm(folders...)); out.State != agent.Success {
		stages, _ := h.stages(t, j, out)
		t.Fatal(out, stages)
	}
	return h
}

func emptyBoxLab(t *testing.T) *boxLab {
	t.Helper()
	ownFolders(t)
	h := &boxLab{setupHost: setupHostLab(t, 39)}
	h.root = filepath.Dir(h.host.data)
	h.box = boxDocker{setupDocker: h.docker, path: h.root + "/boxes.json", lock: new(sync.Mutex)}
	h.connect = func() (candidateEngine, error) { return h.box, nil }
	// A version answers only while it runs.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		v, code := h.box.change(nil), 503
		for _, b := range v.Boxes {
			if _, ends := v.Dies[b.Image]; ends && !b.Started.IsZero() {
				code = 500 // Its own port, not the one of another site.
			}
			if b.State == "running" && code != 500 {
				code = 200
				if slices.Contains(v.Sick, b.Image) {
					code = 500
				}
			}
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	h.docker.port = uint16(srv.Listener.Addr().(*net.TCPAddr).Port)
	return h
}

func imageOf(digest string) string { return stageRepo + "@" + digest }

func (h *boxLab) now(t *testing.T) site.Site {
	t.Helper()
	s, err := h.recorded(boxDomain)
	must(t, err)
	return s
}

// settled checks what must be true after every change: one version runs, it is
// the one online, and no two ever ran at once.
func (h *boxLab) settled(t *testing.T) site.Site {
	t.Helper()
	s, v := h.now(t), h.box.change(nil)
	if s.Candidate.Open() {
		t.Fatal("still open", s.Candidate)
	}
	if len(v.Both) != 0 {
		t.Fatal("two versions on one folder", v.Both)
	}
	if len(v.Boxes) != 1 || v.Boxes[s.Active.ID] == nil || v.Boxes[s.Active.ID].State != "running" {
		t.Fatalf("online %s, boxes %+v", s.Active.ID, slices.Collect(maps.Keys(v.Boxes)))
	}
	visitorsReachAll(t, h.SiteManager)
	return s
}

func visitorsReachAll(t *testing.T, m SiteManager) {
	t.Helper()
	if r, ok := m.router.(refusingRoutes); ok {
		m.router = r.testRoutes
	}
	visitorsReach(t, m)
}

func (h *boxLab) do(t *testing.T, op string, in management.Selection) agent.Result {
	t.Helper()
	_, out := h.did(t, op, in)
	return out
}

func (h *boxLab) did(t *testing.T, op string, in management.Selection) (agent.Job, agent.Result) {
	t.Helper()
	j, r := reviewDeployment(t, h.SiteManager, h.now(t), op, in)
	out := h.Execute(t.Context(), j, r, func() bool { return true })
	if again := h.Recover(j); again != out {
		t.Fatal(out, again)
	}
	return j, out
}

func quickStart(t *testing.T) {
	first, ready := site.FirstStart, site.ReadyTime
	site.FirstStart, site.ReadyTime = 2*time.Second, time.Second
	t.Cleanup(func() { site.FirstStart, site.ReadyTime = first, ready })
}

func TestStopFirstOrder(t *testing.T) {
	h := newBoxLab(t, "/data")
	first := h.settled(t)
	folders, err := first.Active.WritableFolders()
	must(t, err)
	if !first.Managed || first.Overlap || len(folders) != 1 || folders[0].Path != "/data" {
		t.Fatalf("%+v %v", first, folders)
	}
	contents, err := first.Active.SavedContents()
	must(t, err)
	if len(contents.Mounts) != 1 || contents.Mounts[0].Target != "/data" || !contents.Mounts[0].Writable || !strings.HasSuffix(contents.Mounts[0].Source, "/kept/+data") {
		t.Fatalf("%+v", contents)
	}
	file := filepath.Join(contents.Mounts[0].Source, "kept.db")
	must(t, os.WriteFile(file, []byte("data"), 0600))

	p, _, err := h.ManagementDeployment(t.Context(), h.id, "update", management.Selection{Digest: secondDigest})
	must(t, err)
	if !p.Interrupts || len(p.Folders) != 1 || p.Folders[0].Path != "/data" {
		t.Fatalf("%+v", p)
	}
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	second := h.settled(t)
	order := h.box.change(nil).Order
	if want := []string{"start " + first.Active.ID, "stop " + first.Active.ID, "start " + second.Active.ID}; !slices.Equal(order[:3], want) {
		t.Fatal(order, want)
	}
	if string(read(t, file)) != "data" {
		t.Fatal("lost data")
	}

	// Each of these also makes a new container.
	if out := h.do(t, "restart", management.Selection{}); out.State != agent.Success {
		t.Fatal(out)
	}
	h.settled(t)
	if out := h.do(t, "runtime", management.Selection{Memory: 768, Restart: true}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s := h.settled(t); s.MemoryLimit() != 768 {
		t.Fatal(s.MemoryLimit())
	}
	line := "node server.js --port 8080"
	if out := h.do(t, "runtime", management.Selection{Start: &line, Restart: true}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s := h.settled(t); s.Active.Tree.StartLine() != line || s.Active.Tree.Folders != second.Active.Tree.Folders {
		t.Fatalf("%+v", s.Active.Tree)
	}

	back, _, err := h.ManagementRollback(t.Context(), h.id)
	must(t, err)
	if !back.Eligible || !back.Interrupts || !slices.Equal(back.Kept, []string{"/data"}) {
		t.Fatalf("%+v", back)
	}
	must(t, h.Rollback(t.Context(), boxDomain, back.CurrentRevision))
	h.settled(t)
}

// Whatever ends the new version, the one before answers again.
func TestStopFirstFails(t *testing.T) {
	quickStart(t)
	second := imageOf(secondDigest)
	for name, c := range map[string]struct {
		break_ func(*boxLab)
		code   string
	}{
		"does not start":  {func(h *boxLab) { h.failsOnce(second) }, ""},
		"sick":            {func(h *boxLab) { h.box.change(func(v *boxState) { v.Sick = []string{second} }) }, "readiness_failed"},
		"ends":            {func(h *boxLab) { h.says(second, "goodbye\n") }, "container_stopped"},
		"read-only":       {func(h *boxLab) { h.says(second, "Error: EROFS: read-only file system, mkdir '/srv/cache'\n") }, "read_only_folder"},
		"administrator":   {func(h *boxLab) { h.says(second, "setuid: Operation not permitted\n") }, "needs_administrator"},
		"route refused":   {func(h *boxLab) { h.router = refusingRoutes{h.router.(*testRoutes), second} }, ""},
		"folder is a way": {func(h *boxLab) { h.docker.folderErr = site.FoldersImage }, "writable_image"},
		"another volume": {func(h *boxLab) {
			h.docker.pull = func() error {
				h.docker.pull = nil
				return fmt.Errorf("%w: %w", engine.ErrImagePull, site.VolumeError{Path: "/elsewhere"})
			}
		}, "volume_missing"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newBoxLab(t, "/data")
			before := h.settled(t)
			c.break_(h)
			j, r := reviewDeployment(t, h.SiteManager, before, "update", management.Selection{Digest: secondDigest})
			out := h.Execute(t.Context(), j, r, func() bool { return true })
			if out.State != agent.Failed || c.code != "" && out.Info != c.code {
				t.Fatal(out)
			}
			h.docker.folderErr = nil
			if after := h.settled(t); after.Active.ID != before.Active.ID || after.Revision != 1 {
				t.Fatalf("%+v", after)
			}
			if want := map[string]string{"read_only_folder": "/srv/cache", "volume_missing": "/elsewhere"}[c.code]; want != "" {
				_, tried, err := h.ManagementRuntime(t.Context(), j.ID)
				must(t, err)
				if tried.Folder != want {
					t.Fatalf("%+v", tried)
				}
			}
			// The next one is not in the way of anything.
			if out := h.do(t, "update", management.Selection{Digest: thirdDigest}); out.State != agent.Success {
				t.Fatal(out)
			}
			h.settled(t)
		})
	}
}

func (h *boxLab) says(image, words string) {
	h.box.change(func(v *boxState) { v.Dies = map[string]string{image: words} })
}

func (h *boxLab) failsOnce(string) {
	h.docker.starting = func() error {
		h.docker.starting = nil
		return errors.New("no")
	}
}

// If the version before does not answer either, the job says so first.
func TestStopFirstBothFail(t *testing.T) {
	quickStart(t)
	h := newBoxLab(t, "/data")
	h.box.change(func(v *boxState) { v.Sick = []string{imageOf(updateDigest), imageOf(secondDigest)} })
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Failed || out.Info != string(errNotBack) {
		t.Fatal(out)
	}
	s := h.now(t)
	if s.Candidate.Open() || h.box.change(nil).Boxes[s.Active.ID].State != "running" {
		t.Fatalf("%+v", s)
	}
}

// The switch waits for the end of a deployment: a repair that no longer knows that
// the old version was stopped would leave it like that.
func TestOverlapWaits(t *testing.T) {
	h := newBoxLab(t, "/data")
	h.docker.starting = func() error { panic("killed") }
	func() {
		defer func() { _ = recover() }()
		h.do(t, "update", management.Selection{Digest: secondDigest})
	}()
	h.docker.starting = nil
	if !h.now(t).Candidate.Open() {
		t.Fatal("no open version")
	}
	on := true
	if _, _, err := h.ManagementDeployment(t.Context(), h.id, management.SaveOverlap, management.Selection{Overlap: &on}); !errors.Is(err, agent.Refusal("candidate_pending")) {
		t.Fatal(err)
	}
	if err := h.updateSite(t.Context(), boxDomain, false, func(db *inventory.Store, s site.Site) error { return changeOverlap(db, s, true) }); !errors.Is(err, agent.Refusal("candidate_pending")) {
		t.Fatal(err)
	}
}

// Without kept folders, and with the switch, the old version answers until the
// new one is online.
func TestVersionsOverlap(t *testing.T) {
	h := newBoxLab(t)
	if p, _, err := h.ManagementDeployment(t.Context(), h.id, "update", management.Selection{Digest: secondDigest}); err != nil || p.Interrupts {
		t.Fatal(p.Interrupts, err)
	}
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if v := h.box.change(nil); len(v.Both) != 1 {
		t.Fatal(v.Both)
	}

	h = newBoxLab(t, "/data")
	on := true
	p, _, err := h.ManagementDeployment(t.Context(), h.id, management.SaveOverlap, management.Selection{Overlap: &on})
	must(t, err)
	if !slices.Contains(management.Requires(p), "password") {
		t.Fatal(management.Requires(p))
	}
	if out := h.do(t, management.SaveOverlap, management.Selection{Overlap: &on}); out.State != agent.Success {
		t.Fatal(out)
	}
	if !h.now(t).Overlap {
		t.Fatal("not saved")
	}
	if _, _, err = h.ManagementDeployment(t.Context(), h.id, management.SaveOverlap, management.Selection{Overlap: &on}); !errors.Is(err, agent.Refusal("stale_plan")) {
		t.Fatal(err)
	}
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if v := h.box.change(nil); len(v.Both) != 1 {
		t.Fatal(v.Both)
	}
}

// A version cannot wait beside one that it would have to stop.
func TestStopFirstNeverWaits(t *testing.T) {
	h := newBoxLab(t, "/data")
	if _, _, err := h.ManagementDeployment(t.Context(), h.id, "launch", management.Selection{Digest: secondDigest}); !errors.Is(err, errStopsFirst) {
		t.Fatal(err)
	}
	if _, err := h.Launch(t.Context(), boxDomain, imageOf(secondDigest), 1); !errors.Is(err, errStopsFirst) {
		t.Fatal(err)
	}
	h.settled(t)
}

// Workers stop with the version online and come back with it.
func TestStopFirstWorkers(t *testing.T) {
	quickStart(t)
	h := newBoxLab(t, "/data")
	if out := h.do(t, management.SaveWorker, ownWorker("mail", "node worker.js", 1)); out.State != agent.Success {
		t.Fatal(out)
	}
	live := func() int {
		h.docker.mu.Lock()
		defer h.docker.mu.Unlock()
		return len(h.docker.live)
	}
	if live() != 1 {
		t.Fatal(h.docker.live)
	}
	during := -1
	h.docker.starting = func() error {
		if during < 0 {
			during = live()
		}
		return nil
	}
	h.says(imageOf(secondDigest), "")
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Failed {
		t.Fatal(out)
	}
	h.settled(t)
	if during != 0 || live() != 1 {
		t.Fatal("workers while the next version started:", during, "after it failed:", live())
	}
}

// Commands run while no version answers. One that fails brings the version
// before back, and so does a switch of any other kind.
func TestStopFirstLaterSteps(t *testing.T) {
	quickStart(t)
	line := "node migrate.js"
	h := newBoxLab(t, "/data")
	h.save(t, boxDomain, site.CommandSet{Commands: []site.Command{{Text: line, Limit: 5}}})
	online := func() string { return h.box.change(nil).Boxes[h.now(t).Active.ID].State }
	during := ""
	h.docker.deploy.did = func(string) engine.CommandResult {
		during = online()
		return ended(3)
	}
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Failed || during != "stopped" {
		t.Fatal(out, during)
	}
	if s := h.settled(t); s.Revision != 1 {
		t.Fatalf("%+v", s)
	}
	h.docker.deploy.did = nil
	if out := h.do(t, "update", management.Selection{Digest: secondDigest}); out.State != agent.Success {
		t.Fatal(out)
	}
	if s := h.settled(t); s.Revision != 2 {
		t.Fatalf("%+v", s)
	}

	// From the terminal, which has no job.
	lab := &routeLab{testRoutes: h.router.(*testRoutes)}
	h.router = lab
	short := nameWait
	nameWait = 0
	t.Cleanup(func() { nameWait = short })
	s := lab.done(t, h.SiteManager, h.now(t), management.AddNames, named("serve", newMain))
	h.failsOnce("")
	if err := h.ChangeMainName(t.Context(), boxDomain, newMain, s.Revision); err == nil {
		t.Fatal("no failure")
	}
	h.router = lab.testRoutes
	h.settled(t)
	h.router = lab
	must(t, h.ChangeMainName(t.Context(), boxDomain, newMain, s.Revision))
	moved := byID(t, h.SiteManager, h.id)
	if v := h.box.change(nil); moved.Domain != newMain || moved.Candidate.Open() || len(v.Both) != 0 || len(v.Boxes) != 1 || v.Boxes[moved.Active.ID].State != "running" {
		t.Fatalf("%+v %+v", moved, v)
	}
}

// A site that stops first can also be stopped and started like any other.
func TestStopFirstPower(t *testing.T) {
	h := newBoxLab(t, "/data")
	for _, op := range []string{"stop", "start"} {
		if out := h.do(t, op, management.Selection{}); out.State != agent.Success {
			t.Fatal(op, out)
		}
	}
	h.settled(t)
}

const stopFirstChild = "KS_BOX_CHILD"

// The agent dies at every contact with the outside. A repair, once or twice,
// ends with one version that runs and is online.
func TestStopFirstCrash(t *testing.T) {
	if root := os.Getenv(stopFirstChild); root != "" {
		boxCrashChild(t, root)
		return
	}
	ownFolders(t)
	line := "node other.js"
	for name, c := range map[string]struct {
		op     string
		in     management.Selection
		sick   bool
		points int
	}{
		"update":   {"update", management.Selection{Digest: secondDigest}, false, 22},
		"commands": {"update", management.Selection{Digest: secondDigest}, false, 30},
		"failing":  {"update", management.Selection{Digest: secondDigest}, true, 26},
		"runtime":  {"runtime", management.Selection{Start: &line, Restart: true}, false, 20},
		"restart":  {"restart", management.Selection{}, false, 24},
	} {
		t.Run(name, func(t *testing.T) {
			var lock sync.Mutex
			seen := map[string]int{}
			t.Run("points", func(t *testing.T) {
				for n := 1; n <= c.points; n++ {
					t.Run(strconv.Itoa(n), func(t *testing.T) {
						t.Parallel()
						h := newBoxLab(t, "/data")
						if name == "commands" {
							h.save(t, boxDomain, site.CommandSet{Commands: []site.Command{{Text: "node migrate.js", Limit: 5}}})
						}
						if c.sick {
							h.says(imageOf(secondDigest), "EROFS")
						}
						row := h.crash(t, c.op, c.in, n)
						lock.Lock()
						defer lock.Unlock()
						seen[row]++
					})
				}
			})
			t.Log(seen)
			if seen["before is back"] == 0 || !c.sick && seen["next is online"] == 0 || seen["finished"] == 0 {
				t.Error("not every end was seen", seen)
			}
		})
	}
}

func (h *boxLab) crash(t *testing.T, op string, in management.Selection, point int) string {
	before := h.settled(t)
	j, r := reviewDeployment(t, h.SiteManager, before, op, in)
	job, err := json.Marshal(j)
	must(t, err)
	input, err := json.Marshal(r)
	must(t, err)
	routes := h.router.(*testRoutes)
	saved, err := json.Marshal(routes.file)
	must(t, err)
	must(t, os.WriteFile(h.root+"/routes.json", saved, 0600))
	child := exec.Command(os.Args[0], "-test.run=^TestStopFirstCrash$")
	child.Env = append(os.Environ(), stopFirstChild+"="+h.root, "KS_POINT="+strconv.Itoa(point), "KS_JOB="+string(job), "KS_INPUT="+string(input), "KS_PORT="+strconv.Itoa(int(h.docker.port)))
	log, err := child.CombinedOutput()
	if err != nil && (child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL) {
		t.Fatalf("missing kill %v %s", err, log)
	}
	must(t, json.Unmarshal(read(t, h.root+"/routes.json"), &routes.file))
	got := h.Recover(j)
	if again := h.Recover(j); again != got {
		t.Fatal("changed its mind", got, again)
	}
	after := h.settled(t)
	switch {
	case err == nil:
		return "finished"
	case after.Active.ID != before.Active.ID:
		if got.State != agent.Switched && !(op == "runtime" && got.State == agent.Success) || after.Revision != before.Revision+1 {
			t.Fatal(got, after)
		}
		return "next is online"
	case after.Revision != before.Revision || got.State != agent.Failed:
		t.Fatal(got, after)
	}
	// Nothing keeps the site from its next change.
	h.box.change(func(v *boxState) { v.Dies = map[string]string{} })
	if j, out := h.did(t, op, in); out.State != agent.Success {
		stages, last := h.stages(t, j, out)
		t.Fatalf("%v %v %+v", out, stages, last)
	}
	h.settled(t)
	return "before is back"
}

func boxCrashChild(t *testing.T, root string) {
	ownFolders(t)
	at := &crashPoint{}
	var err error
	at.left, err = strconv.Atoi(os.Getenv("KS_POINT"))
	must(t, err)
	port, err := strconv.Atoi(os.Getenv("KS_PORT"))
	must(t, err)
	var j agent.Job
	var r agent.Request
	must(t, json.Unmarshal([]byte(os.Getenv("KS_JOB")), &j))
	must(t, json.Unmarshal([]byte(os.Getenv("KS_INPUT")), &r))
	routes := boxRoutes{&testRoutes{}, at, root + "/routes.json"}
	must(t, json.Unmarshal(read(t, routes.path), &routes.file))
	m := SiteManager{host: layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, supported: func() error { return nil }, router: routes}
	base := &setupDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: &testDocker{port: uint16(port)}}, owners: map[string]string{}},
		live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}, pg: &setupPostgres{}}
	d := boxDocker{setupDocker: base, path: root + "/boxes.json", at: at, lock: new(sync.Mutex)}
	m.connect = func() (candidateEngine, error) { return d, nil }
	m.services = func() []Check { at.hit(); return nil }
	ctx := agent.WithProgress(t.Context(), func(string) { at.hit() })
	m.Execute(ctx, j, r, func() bool { at.hit(); return true })
}

// A command in the terminal that was killed has no job that repairs it.
func TestVersionsReturn(t *testing.T) {
	h := newBoxLab(t, "/data")
	s := h.settled(t)
	must(t, h.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		next, err := db.NextRelease(s, site.Release{Image: imageOf(secondDigest)})
		if err != nil {
			return err
		}
		_, err = db.BeginRelease(s, next, s.Revision)
		return err
	}))
	open := h.now(t)
	open.Candidate = open.Active
	must(t, h.box.Stop(t.Context(), open))
	must(t, h.returnVersions(t.Context()))
	if after := h.settled(t); after.Active.ID != s.Active.ID {
		t.Fatal(after)
	}
}
