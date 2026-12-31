// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
	"github.com/keelstead/keelstead/internal/site"
)

// crashPoint dies at the nth contact with anything outside the inventory.
// Every record lies between two of them.
type crashPoint struct{ left int }

func (c *crashPoint) hit() {
	if c.left--; c.left == 0 {
		killCrashChild()
	}
}

type crashEngine struct {
	candidateEngine
	at *crashPoint
}

func (d crashEngine) CheckNewBridges(ctx context.Context, n int) error {
	d.at.hit()
	return d.candidateEngine.CheckNewBridges(ctx, n)
}
func (d crashEngine) CheckBridge(ctx context.Context, s site.Site, ps []site.Process, n int) error {
	d.at.hit()
	return d.candidateEngine.CheckBridge(ctx, s, ps, n)
}
func (d crashEngine) Pull(ctx context.Context, image string) (string, error) {
	d.at.hit()
	return d.candidateEngine.Pull(ctx, image)
}
func (d crashEngine) Create(ctx context.Context, s site.Site, e site.Environment) (string, error) {
	d.at.hit()
	_, err := d.candidateEngine.Create(ctx, s, e)
	d.at.hit()
	// Never the ID of the version online.
	return "interrupted", err
}
func (d crashEngine) Start(ctx context.Context, s site.Site) error {
	d.at.hit()
	err := d.candidateEngine.Start(ctx, s)
	d.at.hit()
	return err
}
func (d crashEngine) Binding(ctx context.Context, s site.Site) (uint16, error) {
	d.at.hit()
	return d.candidateEngine.Binding(ctx, s)
}
func (d crashEngine) Runtime(ctx context.Context, s site.Site) (string, error) {
	if s.Type == "node" {
		return node26, nil
	}
	return d.candidateEngine.Runtime(ctx, s)
}
func (d crashEngine) Remove(ctx context.Context, s site.Site) error {
	d.at.hit()
	err := d.candidateEngine.Remove(ctx, s)
	d.at.hit()
	return err
}

// crashRunner also runs the commands that create files.
type crashRunner struct {
	crashEngine
	run *setupDocker
}

func (d crashRunner) CheckProgram(ctx context.Context, s site.Site, args []string) string {
	return d.run.CheckProgram(ctx, s, args)
}
func (d crashRunner) StartCommand(ctx context.Context, s site.Site, e site.Environment, r engine.CommandRun) error {
	d.at.hit()
	return d.run.StartCommand(ctx, s, e, r)
}
func (d crashRunner) InspectCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	return d.run.InspectCommand(ctx, s, r)
}
func (d crashRunner) WaitCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	d.at.hit()
	defer d.at.hit()
	return d.run.WaitCommand(ctx, s, r)
}
func (d crashRunner) StopCommand(ctx context.Context, s site.Site, r engine.CommandRun) (engine.CommandResult, error) {
	return d.run.StopCommand(ctx, s, r)
}
func (d crashRunner) CommandOutput(ctx context.Context, s site.Site, r engine.CommandRun, mask []string) (string, bool, error) {
	return d.run.CommandOutput(ctx, s, r, mask)
}
func (d crashRunner) RemoveCommand(ctx context.Context, s site.Site, r engine.CommandRun) error {
	d.at.hit()
	return d.run.RemoveCommand(ctx, s, r)
}
func (d crashRunner) LeftCommands(ctx context.Context, id string) ([]engine.LeftCommand, error) {
	return d.run.LeftCommands(ctx, id)
}
func (d crashRunner) EndCommand(ctx context.Context, c engine.LeftCommand) error {
	return d.run.EndCommand(ctx, c)
}

// The saved file stands in for Caddy's live routes across the crash.
type crashRoutes struct {
	*testRoutes
	at   *crashPoint
	path string
}

func (r *crashRoutes) Install(ctx context.Context, from, to routing.Config, recovering bool) error {
	r.at.hit()
	if err := r.testRoutes.Install(ctx, from, to, recovering); err != nil {
		return err
	}
	data, err := json.Marshal(r.file)
	if err != nil {
		return err
	}
	if err = os.WriteFile(r.path, data, 0600); err != nil {
		return err
	}
	r.at.hit()
	return nil
}

func updateCrashChild(t *testing.T, root string) {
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
	routes := &crashRoutes{&testRoutes{}, at, root + "/routes.json"}
	must(t, json.Unmarshal(read(t, routes.path), &routes.file))
	m := SiteManager{host: layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, supported: func() error { return nil }, router: routes}
	m.connect = func() (candidateEngine, error) { return crashEngine{&testDocker{port: uint16(port)}, at}, nil }
	m.services = func() []Check { at.hit(); return nil }
	if os.Getenv("KS_FILES") != "" {
		ownFolders(t)
		m.tools.images = func() []engine.OwnImage { at.hit(); return labImages() }
		m.tools.nodeImages = func() []engine.OwnImage { at.hit(); return labNodeImages() }
		m.tools.additions = func(s site.Site, c site.Candidate) (site.Addition, error) {
			at.hit()
			if s.Type == "node" {
				return SiteManager{}.ownAddition(s, c)
			}
			return site.Addition{Name: "limits.ini", Folder: "/keelstead/limits", Text: []byte("a")}, nil
		}
		m.connect = func() (candidateEngine, error) {
			return crashRunner{crashEngine{&testDocker{port: uint16(port)}, at}, &setupDocker{}}, nil
		}
	}
	if os.Getenv("KS_PUSH") != "" {
		m.tools.images = func() []engine.OwnImage { at.hit(); return approvedImages() }
		m.tools.additions = nil
	}
	ctx := agent.WithProgress(t.Context(), func(string) { at.hit() })
	out := m.Execute(ctx, j, r, func() bool { at.hit(); return true })
	if out.State != agent.Success {
		t.Fatal(out)
	}
}

func TestUpdateCrash(t *testing.T) {
	if root := os.Getenv("KS_UPDATE_CHILD"); root != "" {
		updateCrashChild(t, root)
		return
	}
	crashes(t, 40, func(t *testing.T, n int) string {
		m, d := deploymentLab(t)
		s := onlineSite(t, m, stageSource)
		return crashUpdate(t, m, d, s, n, management.Selection{Digest: updateDigest, Backup: true}, stageRepo+"@"+updateDigest)
	})
}

// The same for a version from files, whose folders and commands come first.
func TestDeployFilesCrash(t *testing.T) {
	ownFolders(t)
	crashes(t, 60, func(t *testing.T, n int) string {
		x := newDeployLab(t, site.Command{Text: "php cache.php", Limit: 1})
		// The engine of this test gives all containers the same name.
		x.sql(t, "UPDATE candidates SET container_id='container'")
		x.first = x.now()
		c := x.zipped(t, page("two", nil))
		x.tools.additions = func(site.Site, site.Candidate) (site.Addition, error) {
			return site.Addition{Name: "limits.ini", Folder: "/keelstead/limits", Text: []byte("a")}, nil
		}
		row := crashUpdate(t, x.SiteManager, x.docker.testDocker, x.first, n, management.Selection{Prepared: c.ID, Backup: true}, x.first.Active.Image)
		now := x.now()
		if want := x.prepared(t)[0].Files; now.Active.Tree.Files != want || now.Active.Tree.Commands != x.first.Active.Tree.Commands {
			t.Fatalf("%+v", now.Active)
		}
		return row
	})
}

// And for a Node.js site that gets another start command. An interrupted version
// never leaves the command of one beside the files of the other.
func TestDeployNodeCrash(t *testing.T) {
	ownFolders(t)
	crashes(t, 50, func(t *testing.T, n int) string {
		x := newNodeDeployLab(t)
		x.sql(t, "UPDATE candidates SET container_id='container'")
		x.first = x.now()
		c := x.nodeZip(t, build("two", nil), management.CheckInput{Start: "node worker.js"})
		row := crashUpdate(t, x.SiteManager, x.docker.testDocker, x.first, n, management.Selection{Prepared: c.ID, Backup: true}, x.first.Active.Image)
		now := x.now()
		if want := x.prepared(t)[0].Files; now.Active.Tree.Files != want || now.Active.Tree.StartLine() != "node worker.js" || now.Active.Tree.Folders != x.first.Active.Tree.Folders {
			t.Fatalf("%+v", now.Active)
		}
		return row
	})
}

func crashes(t *testing.T, points int, run func(*testing.T, int) string) {
	var lock sync.Mutex
	seen := map[string]int{}
	t.Run("points", func(t *testing.T) {
		for n := 1; n <= points; n++ {
			t.Run(strconv.Itoa(n), func(t *testing.T) {
				t.Parallel()
				row := run(t, n)
				lock.Lock()
				defer lock.Unlock()
				seen[row]++
			})
		}
	})
	t.Log(seen)
	for _, row := range []string{"nothing", "backup unfinished", "backup complete", "removed", "ready", "switched", "finished"} {
		if seen[row] == 0 {
			t.Error("never interrupted at:", row)
		}
	}
}

// repairEngine also answers for workers and the scheduler.
func repairEngine(m *SiteManager, d *testDocker) {
	full := &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: d}}, live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}
	m.connect = func() (candidateEngine, error) { return full, nil }
}

// repairRunner also runs commands. It takes the names of crashEngine.
type repairRunner struct{ *setupDocker }

func (d repairRunner) Create(ctx context.Context, s site.Site, e site.Environment) (string, error) {
	return d.replicaDocker.Create(ctx, s, e)
}
func (d repairRunner) Remove(ctx context.Context, s site.Site) error {
	return d.replicaDocker.Remove(ctx, s)
}

// crashJob runs a job in a process that dies at a point, and reports if it ended
// before that.
func crashJob(t *testing.T, m SiteManager, port uint16, j agent.Job, r agent.Request, point int, env ...string) bool {
	t.Helper()
	routes := m.router.(*testRoutes)
	root := filepath.Dir(m.host.data)
	saved, e := json.Marshal(routes.file)
	must(t, e)
	must(t, os.WriteFile(root+"/routes.json", saved, 0600))
	job, e := json.Marshal(j)
	must(t, e)
	input, e := json.Marshal(r)
	must(t, e)
	child := exec.Command(os.Args[0], "-test.run=^TestUpdateCrash$")
	child.Env = append(append(os.Environ(), "KS_UPDATE_CHILD="+root, "KS_POINT="+strconv.Itoa(point), "KS_JOB="+string(job), "KS_INPUT="+string(input), "KS_PORT="+strconv.Itoa(int(port))), env...)
	log, err := child.CombinedOutput()
	if err != nil && (child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL) {
		t.Fatalf("missing kill %v %s", err, log)
	}
	must(t, json.Unmarshal(read(t, root+"/routes.json"), &routes.file))
	return err == nil
}

// crashUpdate kills one update and names the row of the recovery table it
// ended in. Any other state fails the test.
func crashUpdate(t *testing.T, m SiteManager, d *testDocker, s site.Site, point int, in management.Selection, image string) string {
	online := s.Revision
	j, r := reviewDeployment(t, m, s, "update", in)
	finished := crashJob(t, m, d.port, j, r, point, "KS_FILES="+in.Prepared)
	if in.Prepared == "" {
		repairEngine(&m, d)
	} else {
		connect := m.connect
		m.connect = func() (candidateEngine, error) {
			d, err := connect()
			return repairRunner{d.(*setupDocker)}, err
		}
	}
	got := m.Recover(j)
	if again := m.Recover(j); again != got {
		t.Fatal("changed its mind", got, again)
	}
	after, e := m.recorded(s.Domain)
	must(t, e)
	visitorsReach(t, m)
	if finished {
		if got.State != agent.Success || after.Revision != online+1 {
			t.Fatal(got, after)
		}
		return "finished"
	}
	if after.Revision == online+1 {
		if got.State != agent.Switched || after.Candidate.Open() || after.Active.Image != image {
			t.Fatal(got, after)
		}
		return "switched"
	}
	if after.Revision != online || after.Active.ID != s.Active.ID || got.State != agent.Failed {
		t.Fatal(got, after)
	}
	attempts := attemptsOf(t, m, j.ID)
	row := "nothing"
	if len(attempts) == 1 {
		row = "backup " + attempts[0].State
	}
	journal, e := m.JobJournal(j.ID)
	if e == nil && len(journal.Jobs) > 0 {
		row = "removed"
	}
	if after.Candidate.Step == "ready" {
		if got.Info != inventory.UpdateReady {
			t.Fatal(got)
		}
		after = applyDeployment(t, m, after, "activate", management.Selection{Candidate: after.Candidate.ID, Visibility: "local"})
		row = "ready"
	} else {
		if after.Candidate.Open() || got.Info == inventory.UpdateReady {
			t.Fatal(got, after.Candidate)
		}
		after = applyDeployment(t, m, after, "update", in)
	}
	if after.Revision != online+1 || after.Active.Image != image {
		t.Fatal(fmt.Sprint("the next step did not work from ", row), after)
	}
	return row
}

// visitorsReach compares the live routes with the recorded versions.
func visitorsReach(t *testing.T, m SiteManager) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		if e := requireSettled(db); e != nil {
			return e
		}
		items, e := db.Sites()
		if e != nil {
			return e
		}
		want, e := routing.Render(items)
		if e == nil && !equal(want, m.router.(*testRoutes).file) {
			t.Fatal("visitors do not reach the recorded version")
		}
		return e
	}))
}

// The agent dies at every contact with the outside during a push with a backup,
// a command that creates files and one that can change data. What status says is
// always true about the data, and a second run never repeats a finished command.
func TestPushCrash(t *testing.T) {
	ownFolders(t)
	var lock sync.Mutex
	seen := map[string]int{}
	t.Run("points", func(t *testing.T) {
		for n := 1; n <= 75; n++ {
			t.Run(strconv.Itoa(n), func(t *testing.T) {
				t.Parallel()
				row := crashPush(t, n)
				lock.Lock()
				defer lock.Unlock()
				seen[row]++
			})
		}
	})
	t.Log(seen)
	for _, row := range []string{"interrupted without a backup", "interrupted with a backup", "command_failed", "not_switched", "switched", "finished"} {
		if seen[row] == 0 {
			t.Error("never interrupted at:", row)
		}
	}
}

func crashPush(t *testing.T, point int) string {
	x := newPushLab(t)
	x.sql(t, "UPDATE candidates SET container_id='container'") // As in TestDeployFilesCrash.
	x.save(t, x.domain, site.CommandSet{Files: []site.Command{{Text: "php cache.php", Limit: 1}}, Commands: []site.Command{{Text: clearLine, Limit: 5}}})
	must(t, x.atOnce(t.Context(), func(db *inventory.Store) error { return db.SetCICommands(x.g.SiteID, true) }))
	s := x.now()
	j, r := x.filesJob(t, x.g, "two")
	finished := crashJob(t, x.SiteManager, x.docker.port, j, r, point, "KS_FILES=1", "KS_PUSH=1")
	m, connect := x.SiteManager, x.connect
	m.connect = func() (candidateEngine, error) {
		d, err := connect()
		return repairRunner{d.(*setupDocker)}, err
	}
	got := m.Recover(j)
	if again := m.Recover(j); again != got {
		t.Fatal("changed its mind", got, again)
	}
	visitorsReach(t, m)
	x.SiteManager = m
	now, last := x.now(), x.last(t)
	v, ran := sentBy(t, m, j.ID), x.results(t, j.ID)
	if last.ID != j.ID || string(last.Reason) != v.Reason || last.State != v.State || last.State == "running" {
		t.Fatalf("%+v %+v", last, v)
	}
	if now.Revision == s.Revision+1 {
		if last.State != "done" || last.Job != now.Active.ID || ran != "1 ok 0" {
			t.Fatalf("%+v %q", last, ran)
		}
		if status, err := m.CIStatus(x.g); err != nil || status.SHA256 != v.SHA256 {
			t.Fatalf("%+v %v", status, err) // A second run skips the files.
		}
		if finished {
			return "finished"
		}
		return "switched"
	}
	if finished || now.Revision != s.Revision || now.Active.ID != s.Active.ID || last.State != "failed" {
		t.Fatalf("%v %+v", got, last)
	}
	row, want := string(last.Reason), CIInterrupted
	switch ran {
	case "", "1 planned", "1 skipped":
		row += " without a backup"
		if list := attemptsOf(t, m, j.ID); len(list) > 0 {
			row = v.Reason + " with a backup"
		}
	case "1 ok 0":
		want = CINotSwitched
	default:
		want = CICommandFailed
	}
	if last.Reason != want {
		t.Fatal(last.Reason, ran, got)
	}
	// The second run of the same files.
	j, r = x.filesJob(t, x.g, "two")
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	switch {
	case want == CINotSwitched && (out.Info == "commands_finished" || out.Info == "candidate_pending"):
	case want != CINotSwitched && out.State == agent.Success:
	default:
		t.Fatal("again", want, out)
	}
	return row
}

// Without the host lock the agent cannot repair, so it must not guess.
func TestUpdateRecoveryNeedsWriter(t *testing.T) {
	m, d, _, s := updateLab(t)
	repairEngine(&m, d.testDocker)
	j, _ := reviewDeployment(t, m, s, "update", management.Selection{Digest: updateDigest})
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		return db.BeginRequest(j.ID, "update", s.ID, [32]byte{})
	}))
	g, e := waitLock(asCaller(t.Context(), ciWriter), m.host.data)
	must(t, e)
	if got := m.recoverUpdate(j, 50*time.Millisecond); got.State != agent.Review {
		t.Fatal(got)
	}
	must(t, g.Close())
	if got := m.Recover(j); got != (agent.Result{State: agent.Failed, Info: inventory.UpdateNotSwitched}) {
		t.Fatal(got)
	}
}

// Only the interrupted site is repaired. The neighbor keeps its own open
// work for the operator.
func TestUpdateRepairsOneSite(t *testing.T) {
	m, d, _, s := updateLab(t)
	repairEngine(&m, d.testDocker)
	other := onlineSite(t, m, "other.test")
	var id string
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		c, e := db.BeginCandidate(other, stageRepo+"@"+updateDigest, "", 1)
		id = c.ID
		return e
	}))
	j, _ := reviewDeployment(t, m, s, "update", management.Selection{Digest: updateDigest})
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		if e := db.BeginRequest(j.ID, "update", s.ID, [32]byte{}); e != nil {
			return e
		}
		_, e := db.BeginCandidate(s, stageRepo+"@"+updateDigest, "", 1)
		return e
	}))
	if got := m.Recover(j); got.State != agent.Failed {
		t.Fatal(got)
	}
	mine, e := m.recorded(s.Domain)
	must(t, e)
	theirs, e := m.recorded(other.Domain)
	must(t, e)
	if mine.Candidate.Open() || theirs.Candidate.ID != id || !theirs.Candidate.Open() {
		t.Fatal(mine.Candidate, theirs.Candidate)
	}
}
