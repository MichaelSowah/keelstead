// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const workerDomain = "orders.example.org"

func workerHost(t *testing.T) (SiteManager, *replicaDocker, age.Identity) {
	t.Helper()
	m, id := backupFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	t.Cleanup(srv.Close)
	web := &stageDocker{testDocker: &testDocker{port: uint16(srv.Listener.Addr().(*net.TCPAddr).Port)}}
	d := &replicaDocker{processDocker: &processDocker{stageDocker: web}, live: map[string]string{}, identities: map[string]site.Process{}, stuck: map[string]bool{}}
	m.connect = func() (candidateEngine, error) { return d, nil }
	m.services = func() []Check { return nil }
	return m, d, id
}
func workerSource(t *testing.T) (SiteManager, *replicaDocker, age.Identity, site.Site) {
	t.Helper()
	m, d, key := workerHost(t)
	_, err := m.Create(site.Spec{Domain: workerDomain, Type: "docker", Health: "/", Port: 8080})
	must(t, err)
	must(t, m.Authorize(workerDomain, stageRepo))
	c, err := m.Launch(t.Context(), workerDomain, sourceImage, 0)
	must(t, err)
	must(t, m.Activate(t.Context(), workerDomain, c.ID, "public", 0))
	s, err := m.recorded(workerDomain)
	must(t, err)
	return m, d, key, s
}
func restoreWorkers(t *testing.T, src SiteManager, id string, data []byte) (SiteManager, *replicaDocker, age.Identity) {
	t.Helper()
	m, d, key := workerHost(t)
	path := filepath.Join(t.TempDir(), "worker.tar")
	must(t, os.WriteFile(path, data, 0600))
	old := read(t, src.host.key())
	plan, err := m.Restore(t.Context(), id, path, "", bytes.NewReader(old))
	must(t, err)
	_, err = m.Restore(t.Context(), id, path, plan.Confirmation, bytes.NewReader(old))
	must(t, err)
	if len(d.starts) != 0 {
		t.Fatal("automatic recovery start", d.starts)
	}
	return m, d, key
}
func cutoverWorkers(t *testing.T, m SiteManager, domain string) {
	t.Helper()
	ctx := t.Context()
	s, err := m.recorded(domain)
	must(t, err)
	must(t, m.Lifecycle(ctx, domain, "stop", s.Revision))
	p, err := m.Cutover(ctx, domain, "")
	must(t, err)
	_, err = m.Cutover(ctx, domain, p.Confirmation)
	must(t, err)
}
func workerRecords(t *testing.T, m SiteManager, domain string) (ps []site.Process) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := db.Site(domain)
		if e != nil {
			return e
		}
		ps, e = db.Processes(s)
		return e
	}))
	return ps
}
func TestWorkerRecoverySnapshot(t *testing.T) {
	ctx := t.Context()
	m, d, key, src := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	_, err := m.Create(site.Spec{Domain: "zz.test", Type: "static", Health: "/"})
	must(t, err)
	p := groupRequest("mail", 4)
	p.Args = []string{"send", "a b", "--batch=4"}
	p.GraceSeconds = 51
	must(t, m.SetProcess(ctx, workerDomain, p))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("imports", 2)))
	must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
	old := workerRecords(t, m, workerDomain)
	finish := slowCapture(t, m, "", "zz.test")
	must(t, m.ScaleWorkers(ctx, workerDomain, "mail", 1))
	r, err := finish()
	must(t, err)
	target, rt, identity := restoreWorkers(t, m, r.ID, plaintext(t, m, key, r))
	private := src.ID + ".restore.test"
	saved, err := target.SuspendedProcesses(ctx, private)
	must(t, err)
	if len(saved) != 3 || saved[0].Role != "scheduler" || saved[1].Group != "imports" || saved[2].Group != "mail" || saved[2].Replicas != 4 || saved[2].GraceSeconds != 51 || !reflect.DeepEqual(saved[2].Args, p.Args) {
		t.Fatal(saved)
	}
	if len(workerRecords(t, target, private)) != 0 || len(d.live) != 4 {
		t.Fatal("wrong active counts")
	}
	if target.ResumeWorker(ctx, private, "mail") == nil {
		t.Fatal("private resume")
	}
	cutoverWorkers(t, target, private)
	if len(rt.live) != 0 {
		t.Fatal("automatic start on cutover")
	}
	rt.over = true
	if e := target.ResumeWorker(ctx, workerDomain, "mail"); !errors.Is(e, engine.ErrOvercommit) || rt.extra != 4*src.MemoryLimit() || len(rt.starts) != 0 {
		t.Fatal(e, rt.extra, rt.starts)
	}
	after, e := target.SuspendedProcesses(ctx, workerDomain)
	must(t, e)
	if !reflect.DeepEqual(saved, after) || len(workerRecords(t, target, workerDomain)) != 0 {
		t.Fatal("capacity refusal consumed definition")
	}
	rt.over = false
	rt.fail = "mail/2"
	if e = target.ResumeWorker(ctx, workerDomain, "mail"); e == nil {
		t.Fatal("hidden partial failure")
	}
	if len(rt.live) != 3 || target.ResumeWorker(ctx, workerDomain, "mail") == nil {
		t.Fatal("repeated resume", rt.live)
	}
	rt.fail = ""
	must(t, target.Reconcile(ctx))
	active := workerRecords(t, target, workerDomain)
	if len(active) != 4 || len(rt.live) != 4 || len(rt.starts) != 4 {
		t.Fatal("duplicate or missing starts", rt.starts)
	}
	for _, q := range active {
		if q.Group != "mail" || q.GroupID == old[len(old)-1].GroupID || q.Generation == saved[2].Generation || q.ContainerID != rt.live[replicaKey(q)] || !reflect.DeepEqual(q.Args, p.Args) {
			t.Fatal(q)
		}
	}
	remaining, e := target.SuspendedProcesses(ctx, workerDomain)
	must(t, e)
	if !reflect.DeepEqual(remaining, saved[:2]) {
		t.Fatal(remaining)
	}
	// Recapture a recovered host. Only mail has resumed. The other two
	// definitions must survive and the new mail generation must be unique.
	r, _, data := openBackup(t, target, identity, "")
	again, d2, nextKey := restoreWorkers(t, target, r.ID, data)
	got, e := again.SuspendedProcesses(ctx, private)
	must(t, e)
	if len(got) != 3 || !reflect.DeepEqual(got[:2], remaining) || got[2].Generation != active[0].Generation {
		t.Fatal(got)
	}
	cutoverWorkers(t, again, private)
	must(t, again.SetProcess(ctx, workerDomain, groupRequest("mail", 1)))
	id := d2.live["mail/1"]
	if e = again.ResumeWorker(ctx, workerDomain, "mail"); e == nil || !strings.Contains(e.Error(), "already active") || d2.live["mail/1"] != id {
		t.Fatal(e, d2.live)
	}
	must(t, again.ResumeWorker(ctx, workerDomain, "imports"))
	if len(d2.live) != 3 || d2.live["/0"] != "" {
		t.Fatal(d2.live)
	}

	// A manually enabled group can shadow a different saved command.
	// Recover both generations, but only the newer one may ever resume.
	r, _, data = openBackup(t, again, nextKey, "")
	last, d3, _ := restoreWorkers(t, again, r.ID, data)
	history, e := last.SuspendedProcesses(ctx, private)
	must(t, e)
	if len(history) != 4 || history[2].Group != "mail" || !history[2].Enabled || history[2].Replicas != 1 ||
		history[3].Enabled || history[3].Generation != got[2].Generation {
		t.Fatal(history)
	}
	cutoverWorkers(t, last, private)
	must(t, last.ResumeWorker(ctx, workerDomain, "mail"))
	ps := workerRecords(t, last, workerDomain)
	if len(ps) != 1 || !reflect.DeepEqual(ps[0].Args, groupRequest("mail", 1).Args) || len(d3.live) != 1 {
		t.Fatal(ps, d3.live)
	}
	must(t, last.SetProcess(ctx, workerDomain, site.Process{Role: "worker", Group: "mail"}))
	if last.ResumeWorker(ctx, workerDomain, "mail") == nil || len(d3.live) != 0 {
		t.Fatal("superseded definition became eligible again")
	}
}
func TestWorkerRecoveryPendingDrains(t *testing.T) {
	ctx := t.Context()
	m, d, key, s := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 4)))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("imports", 3)))
	d.stuck["mail/4"], d.stuck["imports/1"] = true, true
	if m.ScaleWorkers(ctx, workerDomain, "mail", 2) == nil || m.SetProcess(ctx, workerDomain, site.Process{Role: "worker", Group: "imports"}) == nil {
		t.Fatal("expected unfinished drains")
	}
	r, _, data := openBackup(t, m, key, "")
	target, rt, _ := restoreWorkers(t, m, r.ID, data)
	private := s.ID + ".restore.test"
	cutoverWorkers(t, target, private)
	if target.ResumeWorker(ctx, workerDomain, "imports") == nil {
		t.Fatal("resurrected disabled group")
	}
	must(t, target.ResumeWorker(ctx, workerDomain, "mail"))
	if len(rt.live) != 2 || rt.live["mail/2"] == "" {
		t.Fatal(rt.live)
	}
}

func TestWorkerRecoveryRecordDigest(t *testing.T) {
	m, d, key, s := workerSource(t)
	ctx := t.Context()
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 4)))
	hash := func() string {
		_, manifest, _ := openBackup(t, m, key, workerDomain)
		return workerDigest(t, manifest, s.ID)
	}
	initial := hash()
	delete(d.live, "mail/2")
	must(t, m.Reconcile(ctx))
	if hash() != initial {
		t.Fatal("worker replacement changed records hash")
	}
	d.stuck["mail/4"] = true
	if m.ScaleWorkers(ctx, workerDomain, "mail", 2) == nil {
		t.Fatal("expected stuck worker")
	}
	scaled := hash()
	if initial == scaled {
		t.Fatal("count omitted")
	}
	delete(d.stuck, "mail/4")
	must(t, m.Reconcile(ctx))
	if hash() != scaled {
		t.Fatal("retiring a surplus worker changed records hash")
	}
}
func workerDigest(t *testing.T, b backup.Manifest, id string) string {
	for _, entry := range b.Entries {
		if entry.Name == "sites/"+id+"/records.json" {
			return entry.SHA256
		}
	}
	t.Fatal("missing records digest")
	return ""
}

func TestWorkerRecoveryIsolation(t *testing.T) {
	ctx := t.Context()
	m, _, key, _ := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 4)))
	must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
	b, e := m.CloneBaseline(workerDomain, stageTarget, 1, "")
	must(t, e)
	_, e = m.AllocateStaging(ctx, workerDomain, stageTarget, b.ID)
	must(t, e)
	must(t, m.Authorize(stageTarget, stageRepo))
	c, e := m.LaunchStaging(ctx, workerDomain, stageTarget, b.ID)
	must(t, e)
	must(t, m.Activate(ctx, stageTarget, c.ID, "local", 0))
	r, _, data := openBackup(t, m, key, workerDomain)
	target, d, _ := workerHost(t)
	must(t, target.UpgradeWorkers(ctx))
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	copySite := func(token string) (ImportPlan, error) {
		return target.RestoreSite(ctx, r.ID, path, "copy.test", token, bytes.NewReader(read(t, m.host.key())))
	}
	plan, e := copySite("")
	must(t, e)
	_, e = copySite(plan.Confirmation)
	must(t, e)
	if len(d.live) != 0 {
		t.Fatal("import started processes")
	}
	for domain, manager := range map[string]SiteManager{stageTarget: m, "copy.test": target} {
		must(t, manager.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			s, e := db.Site(domain)
			if e != nil {
				return e
			}
			records, e := db.BackupRecords(ctx, s)
			if len(records["processes"])+len(records["suspended_processes"]) != 0 {
				t.Fatal("inherited process definitions", domain)
			}
			return e
		}))
		if manager.ResumeWorker(ctx, domain, "mail") == nil {
			t.Fatal("unexpected resume", domain)
		}
	}
}

func TestWorkerRecoveryLegacy(t *testing.T) {
	ctx := t.Context()
	for _, scheduler := range []bool{false, true} {
		m, _, key, s := workerSource(t)
		must(t, m.SetProcess(ctx, workerDomain, worker()))
		want := 20
		if scheduler {
			must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
			want = 21
		}
		r, b, data := openBackup(t, m, key, "")
		if b.Schema != want {
			t.Fatal(b.Schema)
		}
		target, d, _ := restoreWorkers(t, m, r.ID, data)
		private := s.ID + ".restore.test"
		if _, e := target.SuspendedProcesses(ctx, private); !errors.Is(e, errUpgradeWorkers) {
			t.Fatal(e)
		}
		must(t, target.UpgradeWorkers(ctx))
		saved, e := target.SuspendedProcesses(ctx, private)
		must(t, e)
		if len(saved) != want-19 || saved[len(saved)-1].Group != "default" || saved[len(saved)-1].Replicas != 1 {
			t.Fatal(saved)
		}
		cutoverWorkers(t, target, private)
		must(t, target.ResumeWorker(ctx, workerDomain, "default"))
		if len(d.starts) != 1 || d.live["default/1"] == "" {
			t.Fatal(d.starts)
		}
	}
}

type killResume struct {
	*replicaDocker
	at string
}

func (d killResume) kill(point string) {
	if point == d.at {
		if e := syscall.Kill(os.Getpid(), syscall.SIGKILL); e != nil {
			panic(e)
		}
		select {}
	}
}
func (d killResume) CheckCapacity(ctx context.Context, server string, desired map[string]int64, n int64) error {
	d.kill("before")
	return d.replicaDocker.CheckCapacity(ctx, server, desired, n)
}
func (d killResume) StartProcess(ctx context.Context, s site.Site, p site.Process, env site.Environment) error {
	d.kill("after")
	return d.replicaDocker.StartProcess(ctx, s, p, env)
}

func TestWorkerRecoveryCrash(t *testing.T) {
	if point := os.Getenv("KS_RESUME_CRASH"); point != "" {
		var l [5]string
		must(t, json.Unmarshal([]byte(os.Getenv("KS_RESUME_DIRS")), &l))
		m, r, _ := workerHost(t)
		m.host = layout{l[0], l[1], l[2], l[3], l[4]}
		live, e := m.recorded(workerDomain)
		must(t, e)
		r.port = live.Active.Port
		m.connect = func() (candidateEngine, error) { return killResume{r, point}, nil }
		must(t, m.ResumeWorker(t.Context(), workerDomain, "mail"))
		t.Fatal("missed resume boundary")
	}
	ctx := t.Context()
	m, _, key, site := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 4)))
	r, _, data := openBackup(t, m, key, "")
	target, d, _ := restoreWorkers(t, m, r.ID, data)
	cutoverWorkers(t, target, site.ID+".restore.test")
	l := target.host
	dirs, err := json.Marshal([5]string{l.config, l.data, l.logs, l.run, l.sites})
	must(t, err)
	for _, point := range []string{"before", "after"} {
		deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
		cmd := exec.CommandContext(deadline, os.Args[0], "-test.run=^TestWorkerRecoveryCrash$")
		cmd.Env = append(os.Environ(), "KS_RESUME_CRASH="+point, "KS_RESUME_DIRS="+string(dirs))
		out, e := cmd.CombinedOutput()
		timedOut := deadline.Err() != nil
		cancel()
		if timedOut || e == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
			t.Fatalf("missed %s commit: %v %s", point, e, out)
		}
		saved, e := target.SuspendedProcesses(ctx, workerDomain)
		must(t, e)
		active := workerRecords(t, target, workerDomain)
		if point == "before" {
			if len(saved) != 1 || len(active) != 0 {
				t.Fatal("lost definition before commit", saved, active)
			}
		} else if len(saved) != 0 || len(active) != 4 {
			t.Fatal("lost group after commit", saved, active)
		}
	}
	if target.ResumeWorker(ctx, workerDomain, "mail") == nil {
		t.Fatal("repeat reactivated group")
	}
	must(t, target.Reconcile(ctx))
	must(t, target.Reconcile(ctx))
	if len(d.live) != 4 || len(d.starts) != 4 {
		t.Fatal("duplicate start", d.starts)
	}
}

func TestManagementRecoveryState(t *testing.T) {
	ctx := t.Context()
	m, _, key, src := workerSource(t)
	must(t, m.UpgradeWorkers(ctx))
	must(t, m.SetProcess(ctx, workerDomain, groupRequest("mail", 2)))
	must(t, m.SetProcess(ctx, workerDomain, schedulerProcess()))
	env, err := m.ManagementEnvironment(ctx, src.ID)
	must(t, err)
	if env.Recovery != nil {
		t.Fatal("ordinary site has recovery", env.Recovery)
	}
	r, _, data := openBackup(t, m, key, "")
	restored, _, _ := restoreWorkers(t, m, r.ID, data)
	private := src.ID + ".restore.test"
	state := func() *management.Recovery {
		t.Helper()
		env, err := restored.ManagementEnvironment(ctx, src.ID)
		must(t, err)
		return env.Recovery
	}
	saved := []management.SuspendedGroup{{Role: "scheduler", DrainSeconds: 30, State: "manual-enable"}, {Role: "worker", Group: "mail", Replicas: 2, DrainSeconds: groupRequest("mail", 2).GraceSeconds, State: "suspended"}}
	got := state()
	if got == nil || !got.Private || got.PublicName != workerDomain || got.Cutover != "stop_web" || !slices.Equal(got.Suspended, saved) {
		t.Fatal(got)
	}
	s, err := restored.recorded(private)
	must(t, err)
	must(t, restored.Lifecycle(ctx, private, "stop", s.Revision))
	if got = state(); got.Cutover != "check" {
		t.Fatal(got)
	}
	// Another site holding the public name blocks cutover until it is retired.
	other, err := restored.Create(site.Spec{Domain: workerDomain, Type: "static", Health: "/"})
	must(t, err)
	if got = state(); got.Cutover != "name_taken" {
		t.Fatal(got)
	}
	must(t, restored.Delete(ctx, workerDomain, Confirmation(other)))
	if got = state(); got.Cutover != "check" {
		t.Fatal(got)
	}
	// Records that cannot be read are unknown, not empty.
	db, err := sql.Open("sqlite", restored.host.database())
	must(t, err)
	defer db.Close()
	var argv string
	must(t, db.QueryRow("SELECT argv FROM suspended_processes WHERE role='worker' AND enabled=1").Scan(&argv))
	_, err = db.Exec("UPDATE suspended_processes SET argv='{' WHERE role='worker' AND enabled=1")
	must(t, err)
	if got = state(); got == nil || !got.Private || got.Suspended != nil {
		t.Fatal(got)
	}
	_, err = db.Exec("UPDATE suspended_processes SET argv=? WHERE role='worker' AND enabled=1", argv)
	must(t, err)

	cutoverWorkers(t, restored, private)
	if got = state(); got == nil || got.Private || got.PublicName != "" || got.Cutover != "" || !slices.Equal(got.Suspended, saved) {
		t.Fatal(got)
	}
	must(t, restored.ResumeWorker(ctx, workerDomain, "mail"))
	if got = state(); got == nil || !slices.Equal(got.Suspended, saved[:1]) {
		t.Fatal(got)
	}
	// A running scheduler leaves its saved command as history.
	must(t, restored.SetProcess(ctx, workerDomain, schedulerProcess()))
	if got = state(); got != nil {
		t.Fatal(got)
	}
}

func TestCutoverBlocker(t *testing.T) {
	ready := site.Site{Spec: site.Spec{Type: "docker"}, ApplicationID: "a", EnvironmentName: "production", Mode: "local", Revision: 3, Stopped: true}
	for want, edit := range map[string]func(*site.Site){
		"check":          func(*site.Site) {},
		"not_eligible":   func(s *site.Site) { s.EnvironmentName = "staging" },
		"pending_change": func(s *site.Site) { s.Config = 2 },
		"stop_web":       func(s *site.Site) { s.Stopped = false },
	} {
		s := ready
		edit(&s)
		if got := cutoverBlocker(s, false); got != want {
			t.Fatal(want, got)
		}
	}
	own := ready
	own.Private = true
	if got := cutoverBlocker(own, false); got != "not_eligible" {
		t.Fatalf("a private site can go public: %q", got)
	}
	if cutoverBlocker(ready, true) != "name_taken" || cutoverBlocker(site.Site{EnvironmentName: "production", Mode: "public", Revision: 3}, false) != "not_eligible" {
		t.Fatal("blocker order")
	}
}
