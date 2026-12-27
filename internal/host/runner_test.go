// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/activity"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

type leftDocker struct {
	*processDocker
	left  []engine.LeftCommand
	ended []string
}

func (d *leftDocker) LeftCommands(context.Context, string) ([]engine.LeftCommand, error) {
	return d.left, nil
}

func (d *leftDocker) EndCommand(_ context.Context, l engine.LeftCommand) error {
	d.ended = append(d.ended, l.Use)
	return nil
}

func TestSweepCommands(t *testing.T) {
	m, d := deploymentLabAt(t, 32)
	docker := &leftDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: d}, owners: map[string]string{}}}
	m.connect = func() (candidateEngine, error) { return docker, nil }
	s := liveSite(t, m, "shop.test")
	add := func(use, id string) {
		docker.left = append(docker.left, engine.LeftCommand{Container: use, ID: id, SiteID: s.ID, Use: use})
	}
	cron, step := uuid.NewString(), uuid.NewString()
	must(t, m.host.withActivity(func(a *activity.Store) error {
		return a.BeginRun(activity.Run{ID: cron, Job: uuid.NewString(), Site: s.ID, Due: time.Now(), Started: time.Now()})
	}))
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	for _, q := range []string{
		"INSERT INTO jobs(id,operation,target,step,finished_at) VALUES(?1,'test',?2,'x','t')",
		"INSERT INTO command_sets(site_id,number,job_id,commands,approved) VALUES(?2,1,?1,'{}',1)",
		"INSERT INTO command_steps(version,site_id,set_number,command,database_id,job_id,state,started_at) VALUES(?1,?2,1,1,'',?1,'started','t')",
	} {
		if _, err = db.Exec(q, step, s.ID); err != nil {
			t.Fatal(q, err)
		}
	}
	add("cron", cron)
	add("deploy", step)
	add("nobody", uuid.NewString())
	sweep := func(busy bool) {
		t.Helper()
		must(t, m.withInventory(true, func(db *inventory.Store, h inventory.Server) error {
			return m.sweepCommands(t.Context(), db, h, docker, func(id string) bool { return busy && id == s.ID })
		}))
	}
	sweep(true)
	if len(docker.ended) != 0 {
		t.Fatal("ended a command of a busy site", docker.ended)
	}
	must(t, m.Reconcile(t.Context()))
	if !slices.Equal(docker.ended, []string{"nobody"}) {
		t.Fatal(docker.ended)
	}
	docker.ended = nil
	must(t, m.host.withActivity(func(a *activity.Store) error { return a.Forget(s.ID) }))
	if _, err = db.Exec("UPDATE command_steps SET state='failed',finished_at='t'"); err != nil {
		t.Fatal(err)
	}
	sweep(false)
	if !slices.Equal(docker.ended, []string{"cron", "deploy", "nobody"}) {
		t.Fatal(docker.ended)
	}
}

// A migration that reaches its limit is stopped and finished. It no longer
// blocks every later change.
func TestMigrationLimit(t *testing.T) {
	h, s := migrationLab(t)
	h.docker.migrated = func() error { return engine.ErrCommandLimit }
	if _, out := h.update(t, s, migrating()); out != (agent.Result{State: agent.Failed, Info: "migration_failed"}) {
		t.Fatal(out)
	}
	h.closed(t, 1)
	must(t, h.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return requireSettled(db) }))
	list, err := h.Migrations(s.Domain)
	must(t, err)
	if len(list) == 0 || !slices.ContainsFunc(list, func(m inventory.Migration) bool { return m.Step == "exit-143" }) {
		t.Fatalf("%+v", list)
	}
}

// The limit ends the command, and the caller gets the reason with the status.
func TestRunLimit(t *testing.T) {
	m, d := deploymentLabAt(t, 30)
	s := liveSite(t, m, "shop.test")
	docker := &limitDocker{testDocker: d}
	m.connect = func() (candidateEngine, error) { return docker, nil }
	code, err := m.Run(t.Context(), s.Domain, RunOptions{Args: []string{"php"}}, &reply{})
	if code != 124 || !errors.Is(err, engine.ErrCommandLimit) {
		t.Fatal(code, err)
	}
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error { return requireSettled(db) }))
}

type limitDocker struct{ *testDocker }

func (d *limitDocker) Command(ctx context.Context, s site.Site, _ site.Environment, _ []string, _ io.Writer) (int, error) {
	if _, bounded := ctx.Deadline(); bounded {
		return -1, errors.New("the wait for the image shortens the command")
	}
	return 124, engine.ErrCommandLimit
}
