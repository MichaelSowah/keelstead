// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

func TestDashboardStageData(t *testing.T) {
	requireBackupLab(t)
	for _, op := range []string{"stage-create", "stage-seed"} {
		t.Run(op, func(t *testing.T) {
			m, d := deploymentLab(t)
			ctx := t.Context()
			m.connect = func() (candidateEngine, error) { return &processDocker{stageDocker: &stageDocker{testDocker: d}}, nil }
			s, err := m.Create(site.Spec{Domain: stageSource, Type: "docker", Health: "/", Port: 8080})
			must(t, err)
			must(t, m.EnableUploads(s.Domain))
			s.Database, err = m.Database(ctx, s.Domain, "orders", true)
			must(t, err)
			_, err = probeSQL(ctx, s, "SET ROLE "+s.Database.Role(true)+";CREATE TABLE customers(email text);INSERT INTO customers VALUES('original')")
			must(t, err)
			must(t, m.Authorize(s.Domain, stageRepo))
			c, err := m.Launch(ctx, s.Domain, sourceImage, 0)
			must(t, err)
			must(t, m.Activate(ctx, s.Domain, c.ID, "local", 0))
			s, err = m.recorded(s.Domain)
			must(t, err)
			dir, e := m.host.uploadDir(s, false, 65532)
			must(t, e)
			must(t, os.WriteFile(dir+"/private", []byte("production only"), 0600))
			in := management.Selection{StageDomain: stageTarget}
			s = applyDeployment(t, m, s, "stage-prepare", in)
			facts, e := m.ManagementStaging(ctx, s.ID)
			must(t, e)
			in.Baseline = facts.BaselineID
			if op == "stage-seed" {
				root := m.host.config + "/staging-masks"
				must(t, os.Mkdir(root, 0700))
				path := root + "/" + s.ID + ".json"
				policy := []byte(`[{"table":"customers","column":"email","action":"null"}]`)
				must(t, os.WriteFile(path, policy, 0600))
				facts, e = m.ManagementStaging(ctx, s.ID)
				must(t, e)
				in.Policy = facts.PolicyID
				if in.Policy == "" {
					t.Fatal("missing mask")
				}
				j, r := reviewDeployment(t, m, s, op, in)
				must(t, os.WriteFile(path, append(policy, ' '), 0600))
				if got := m.Execute(ctx, j, r, func() bool { t.Fatal("started changed policy"); return true }); got.State != agent.Failed {
					t.Fatal(got)
				}
				must(t, os.WriteFile(path, policy, 0600))
			}
			if phase := os.Getenv("KS_TEST_SEED_KILL"); phase != "" {
				j, r := reviewDeployment(t, m, s, op, in)
				b, e := json.Marshal(seedCrash{filepath.Dir(m.host.data), j})
				must(t, e)
				must(t, os.WriteFile(filepath.Join(os.TempDir(), "crash.json"), b, 0600))
				if phase == "before" {
					ctx = seedBoundary{ctx}
				}
				if got := m.Execute(ctx, j, r, func() bool { return true }); got.State == agent.Success && phase == "after" {
					_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				} else {
					t.Fatal("missed boundary", got)
				}
			}
			s = applyDeployment(t, m, s, op, in)
			st, e := m.recorded(stageTarget)
			must(t, e)
			if st.Database.ID == s.Database.ID || st.Database.State != "complete" || !st.Uploads || st.MemoryLimit() != 256 {
				t.Fatal(st)
			}
			dir, e = m.host.uploadDir(st, false, 65532)
			must(t, e)
			if _, e = os.Stat(dir + "/private"); !os.IsNotExist(e) {
				t.Fatal("copied uploads")
			}
			row := "SELECT to_regclass('public.customers') IS NULL"
			if op == "stage-seed" {
				row = "SELECT email IS NULL FROM customers"
			}
			value, e := probeSQL(ctx, st, row)
			must(t, e)
			if value != "t" {
				t.Fatal(value)
			}
			value, e = probeSQL(ctx, s, "SELECT email FROM customers")
			must(t, e)
			if value != "original" {
				t.Fatal(value)
			}
			if op == "stage-seed" {
				_, e = probeSQL(ctx, s, "SET ROLE "+s.Database.Role(true)+"; INSERT INTO customers VALUES ('new-write')")
				must(t, e)
				st = applyDeployment(t, m, st, "stage-approve-repository", management.Selection{Repository: stageRepo})
				for _, image := range []string{sourceImage, nextNodeImage} {
					st = applyDeployment(t, m, st, "stage-launch", management.Selection{Digest: strings.TrimPrefix(image, stageRepo+"@")})
					st = applyDeployment(t, m, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
				}
				prod := applyDeployment(t, m, s, "stage-promote", management.Selection{})
				value, e = probeSQL(ctx, prod, "SELECT string_agg(email,',' ORDER BY email) FROM customers")
				must(t, e)
				if prod.Database.ID != s.Database.ID || value != "new-write,original" {
					t.Fatal("production rows changed", value)
				}
			}
		})
	}
}

// Intercept the last context check before the atomic rename in a child
// process only. There are no runtime crash switches in the product.
type seedBoundary struct{ context.Context }

func (c seedBoundary) Err() error {
	var pcs [8]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.Function, ".publishInventory") {
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		if !more {
			break
		}
	}
	return c.Context.Err()
}

type seedCrash struct {
	Root string
	Job  agent.Job
}

func TestDashboardSeedPublication(t *testing.T) {
	requireBackupLab(t)
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			tmp := t.TempDir()
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDashboardStageData$/^stage-seed$", "-test.v")
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "KS_TEST_SEED_KILL="+phase)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("%v %s", err, out)
			}
			var crash seedCrash
			must(t, json.Unmarshal(read(t, tmp+"/crash.json"), &crash))
			root := crash.Root
			if !strings.HasPrefix(root, tmp+"/") {
				t.Fatal("not a lab inventory")
			}
			m := SiteManager{host: layout{root + "/etc", root + "/state", root + "/log", root + "/run", root + "/srv/sites"}, supported: func() error { return nil }}
			got := m.Recover(crash.Job)
			if m.Recover(crash.Job) != got {
				t.Fatal("recovery changed outcome")
			}
			dumps, e := filepath.Glob(m.host.data + "/.seed-*/seed.dump")
			must(t, e)
			if len(dumps) != 0 {
				t.Fatal("raw dump retained")
			}
			prod, e := m.recorded(stageSource)
			must(t, e)
			value, e := probeSQL(t.Context(), prod, "SELECT email FROM customers")
			must(t, e)
			if value != "original" {
				t.Fatal(value)
			}
			st, e := m.recorded(stageTarget)
			if phase == "before" {
				if got.State != agent.Review || !errors.Is(e, site.ErrMissing) {
					t.Fatal(got, e)
				}
				// Exercise the documented manual quarantine on the unpublished ID only.
				db, e := sql.Open("sqlite", "file:"+m.host.database()+"?mode=ro")
				must(t, e)
				defer db.Close()
				d := site.Database{Name: "orders"}
				must(t, db.QueryRow("SELECT target FROM jobs WHERE request_id=? AND operation='site.seed' AND step='intent' AND target NOT IN (SELECT id FROM databases)", crash.Job.ID).Scan(&d.ID))
				if d.ID == prod.Database.ID {
					t.Fatal("unsafe quarantine")
				}
				must(t, postgres.Disable(t.Context(), d))
				return
			}
			must(t, e)
			if got.State != agent.Success || st.Database.ID == prod.Database.ID {
				t.Fatal(got)
			}
			value, e = probeSQL(t.Context(), st, "SELECT email IS NULL FROM customers")
			must(t, e)
			if value != "t" {
				t.Fatal("unmasked stage")
			}
		})
	}
}
