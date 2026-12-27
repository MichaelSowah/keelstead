// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func cronJob(name string, on bool) CronJob {
	return CronJob{Name: name, Schedule: "*/5 * * * *", Command: site.Command{Text: "php artisan report:send", Limit: 60}, Enabled: on}
}

func TestCronJobs(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	if jobs, err := s.CronJobs(""); err != nil || jobs != nil {
		t.Fatal(jobs, err)
	}
	if _, err := s.SaveCron(item, cronJob("report", true)); !errors.Is(err, site.CommandsUpgrade) {
		t.Fatal(err)
	}
	// Every switch asks for a pause, also on an older inventory.
	workerCheck(t, s.PauseCron(item.ID))
	workerCheck(t, s.ResumeCron(item.ID))
	workerCheck(t, s.ReleaseCron(true))

	s, _, old = setupFixture(t, 32)
	item = approvedSite(t, s, old.ServerID, "shop.test")
	other := approvedSite(t, s, old.ServerID, "other.test")
	request := setupRequest(t, s, "cron-save", item.ID)
	id, err := s.SaveCron(item, cronJob("report", true))
	workerCheck(t, err)
	if jobs, err := s.RequestJobs(request); err != nil || len(jobs) != 1 || jobs[0].Operation != CronOperation || jobs[0].Step != "complete" {
		t.Fatal(jobs, err)
	}
	j, err := s.CronJob(item.ID, id)
	if err != nil || !j.Enabled || !j.Approved || j.Limit != 60 || j.Name != "report" || j.Schedule != "*/5 * * * *" {
		t.Fatal(j, err)
	}
	// Nobody reaches the job of another site.
	if _, err = s.CronJob(other.ID, id); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if s.EnableCron(other, id, false) == nil || s.RemoveCron(other, id) == nil {
		t.Fatal("changed the job of another site")
	}
	stolen := j
	if _, err = s.SaveCron(other, stolen); err == nil {
		t.Fatal("changed the job of another site")
	}
	j.Name, j.Schedule, j.Text, j.Enabled = "nightly report", " 0 3 * *  MON ", "php report.php", false
	if same, err := s.SaveCron(item, j); err != nil || same != id {
		t.Fatal(same, err)
	}
	if j, err = s.CronJob(item.ID, id); err != nil || j.Schedule != "0 3 * * mon" || j.Name != "nightly report" || j.Enabled {
		t.Fatal(j, err)
	}
	if _, err = s.SaveCron(item, cronJob("nightly report", true)); !errors.Is(err, ErrCronName) {
		t.Fatal(err)
	}
	_, err = s.SaveCron(other, cronJob("nightly report", true))
	workerCheck(t, err)
	workerCheck(t, s.EnableCron(item, id, true))
	workerCheck(t, s.EnableCron(item, id, true))
	for n := 1; n < MaxCronJobs; n++ {
		_, err = s.SaveCron(item, cronJob(fmt.Sprint("job ", n), true))
		workerCheck(t, err)
	}
	if _, err = s.SaveCron(item, cronJob("one more", true)); !errors.Is(err, ErrCronLimit) {
		t.Fatal(err)
	}
	// A full list can still change.
	_, err = s.SaveCron(item, j)
	workerCheck(t, err)
	workerCheck(t, s.RemoveCron(item, id))
	if s.RemoveCron(item, id) == nil {
		t.Fatal("removed a job twice")
	}
	if all, err := s.CronJobs(""); err != nil || len(all) != MaxCronJobs {
		t.Fatal(len(all), err)
	}
	if p, err := s.PendingCommand(); err != nil || p.ID != "" {
		t.Fatal(p, err)
	}
}

func TestCronRefusals(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	static, err := s.Register(old.ServerID, site.Spec{Type: "static", Domain: "files.test", Health: "/"})
	workerCheck(t, err)
	if _, err = s.SaveCron(static, cronJob("x", true)); err == nil {
		t.Fatal("a static site runs commands")
	}
	for name, change := range map[string]func(*CronJob){
		"no name":       func(j *CronJob) { j.Name = "" },
		"space":         func(j *CronJob) { j.Name = " x" },
		"long name":     func(j *CronJob) { j.Name = strings.Repeat("ä", 65) },
		"control":       func(j *CronJob) { j.Name = "a\nb" },
		"turned around": func(j *CronJob) { j.Name = "a\u202eb" },
		"invisible":     func(j *CronJob) { j.Name = "a\u200bb" },
		"other space":   func(j *CronJob) { j.Name = "a\u00a0b" },
		"schedule":      func(j *CronJob) { j.Schedule = "61 * * * *" },
		"no command":    func(j *CronJob) { j.Text = " " },
		"open quote":    func(j *CronJob) { j.Text = "php 'x" },
		"no limit":      func(j *CronJob) { j.Limit = 0 },
		"over 24 hours": func(j *CronJob) { j.Limit = 1441 },
	} {
		j := cronJob("x", true)
		change(&j)
		if _, err := s.SaveCron(item, j); err == nil {
			t.Error("saved", name)
		}
	}
	j := cronJob(strings.Repeat("ä", 64), true)
	j.Limit = MaxCronMinutes
	_, err = s.SaveCron(item, j)
	workerCheck(t, err)
}

func TestCronPause(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop, other := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "other.test")
	paused := func(want bool, id string) {
		t.Helper()
		if got, err := s.CronPaused(id); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	paused(false, "")
	workerCheck(t, s.PauseCron(shop.ID))
	workerCheck(t, s.PauseCron(shop.ID))
	paused(true, shop.ID)
	paused(true, "")
	paused(false, other.ID)
	// Another program does not end it unless it may take over everything.
	mine := s.holder
	s.holder = ""
	workerCheck(t, s.ReleaseCron(false))
	workerCheck(t, s.PauseCron(other.ID))
	workerCheck(t, s.ReleaseCron(false))
	paused(true, shop.ID)
	paused(false, other.ID)
	s.holder = mine
	workerCheck(t, s.ReleaseCron(false))
	paused(false, "")
	workerCheck(t, s.PauseCron(shop.ID))
	s.holder = ""
	workerCheck(t, s.ReleaseCron(true))
	paused(false, "")
	workerCheck(t, s.PauseCron(shop.ID))
	workerCheck(t, s.ResumeCron(shop.ID))
	paused(false, "")
}

func TestStagingCopiesCronOff(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	shop := approvedSite(t, s, old.ServerID, "shop.test")
	item, version := func() (site.Site, string) {
		_, err := s.SaveCommands(shop, site.CommandSet{Commands: []site.Command{{Text: "x", Limit: 1}}}, 0)
		workerCheck(t, err)
		return deployed(t, s, "shop.test", "a")
	}()
	runStep(t, s, version, 1, StepOK, 0)
	shop = switchedTo(t, s, item)
	for _, name := range []string{"one", "two"} {
		_, err := s.SaveCron(shop, cronJob(name, true))
		workerCheck(t, err)
	}
	b, err := s.CloneBaseline(shop, "copy.test", shop.Revision, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(shop, "copy.test", b.ID)
	workerCheck(t, err)
	jobs, err := s.CronJobs(stage.ID)
	if err != nil || len(jobs) != 2 || jobs[0].ID == jobs[1].ID {
		t.Fatal(jobs, err)
	}
	for _, j := range jobs {
		if id, err := uuid.Parse(j.ID); j.Enabled || !j.Approved || err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 {
			t.Error(j, err)
		}
	}
	workerCheck(t, s.EnableCron(stage, jobs[0].ID, true))
}

func TestImportCron(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	shop, target := approvedSite(t, s, old.ServerID, "shop.test"), approvedSite(t, s, old.ServerID, "new.test")
	id, err := s.SaveCron(shop, cronJob("report", true))
	workerCheck(t, err)
	export := func(change func(map[string]any)) []byte {
		records, err := s.BackupRecords(t.Context(), shop)
		workerCheck(t, err)
		change(records["cron_jobs"][0])
		raw, err := json.Marshal(records)
		workerCheck(t, err)
		return raw
	}
	workerCheck(t, s.ImportRecords(target, shop, export(func(map[string]any) {}), key, key))
	jobs, err := s.CronJobs(target.ID)
	if err != nil || len(jobs) != 1 || jobs[0].ID == id || jobs[0].Enabled || jobs[0].Approved || jobs[0].Text != "php artisan report:send" {
		t.Fatal(jobs, err)
	}
	if err = s.EnableCron(target, jobs[0].ID, true); !errors.Is(err, ErrCronUnapproved) {
		t.Fatal("a restored job started without the password", err)
	}
	again := jobs[0]
	again.Enabled = true
	_, err = s.SaveCron(target, again)
	workerCheck(t, err)
	third := approvedSite(t, s, old.ServerID, "third.test")
	for name, change := range map[string]func(map[string]any){
		"another site": func(r map[string]any) { r["site_id"] = target.ID },
		"name":         func(r map[string]any) { r["name"] = "a\u202eb" },
		"schedule":     func(r map[string]any) { r["schedule"] = "* * * * 9" },
		"command":      func(r map[string]any) { r["command"] = "'" },
		"no limit":     func(r map[string]any) { r["seconds"] = 0 },
	} {
		if s.ImportRecords(third, shop, export(change), key, key) == nil {
			t.Error("imported", name)
		}
	}
	older, _, o := setupFixture(t, 30)
	if err := older.ImportRecords(approvedSite(t, older, o.ServerID, "shop.test"), shop, export(func(map[string]any) {}), hostKey(t, older), hostKey(t, older)); !errors.Is(err, site.CommandsUpgrade) && !errors.Is(err, ErrRoutingSchema) {
		t.Fatal("lost the jobs of a backup", err)
	}
}

// A backup of the whole server can come from somebody else's server too.
func TestRestoreChecksCron(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	key := hostKey(t, s)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	id, err := s.SaveCron(item, cronJob("report", true))
	workerCheck(t, err)
	target, err := s.Server()
	workerCheck(t, err)
	target.ID, target.Job = uuid.NewString(), uuid.NewString()
	restore := func(name string) error {
		_, e := s.db.Exec("UPDATE cron_jobs SET name=? WHERE id=?", name, id)
		workerCheck(t, e)
		return s.Rebind(target, 1, key, vault.Generate(), uuid.NewString())
	}
	if err = restore("a\u202eb"); err == nil || !strings.Contains(err.Error(), "invalid cron job in the backup") {
		t.Fatal("restored a name that nobody can read", err)
	}
	workerCheck(t, restore("report"))
}

// The command of a deployment outlives its agent. Nothing starts beside it.
func TestCronWaitsForCommand(t *testing.T) {
	s, _, old := setupFixture(t, 32)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	set, err := s.SaveCommands(item, testSet("one"), 0)
	workerCheck(t, err)
	workerCheck(t, s.PauseCron(item.ID))
	_, err = s.db.Exec("INSERT INTO command_steps(version,site_id,set_number,command,database_id,state) VALUES(?,?,?,1,'','planned')", uuid.NewString(), item.ID, set)
	workerCheck(t, err)
	state := func(to string) {
		_, e := s.db.Exec(to)
		workerCheck(t, e)
	}
	job := uuid.NewString()
	state("INSERT INTO jobs(id,operation,target,step) VALUES('" + job + "','site.command','" + item.ID + "','started')")
	state("UPDATE command_steps SET state='started',started_at='2026-12-27 10:00:00',job_id='" + job + "'")
	for _, end := range []func() error{func() error { return s.ReleaseCron(true) }, func() error { return s.ResumeCron(item.ID) }} {
		workerCheck(t, end())
		if paused, e := s.CronPaused(item.ID); e != nil || !paused {
			t.Fatal("jobs start beside a command", e)
		}
	}
}
