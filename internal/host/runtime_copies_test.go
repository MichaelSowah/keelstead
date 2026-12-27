// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// twoPorts has a first version on 8080 and the one online on 3000.
func twoPorts(t *testing.T, m SiteManager) site.Site {
	t.Helper()
	s := onlineSite(t, m, stageSource)
	s = applyDeployment(t, m, s, "update", management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"})
	return applyDeployment(t, m, s, "runtime", management.Selection{Memory: 512, Grace: 40, Restart: true})
}

func versions(t *testing.T, m SiteManager, domain string) (out []site.Serving) {
	t.Helper()
	must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(domain)
		if err != nil {
			return err
		}
		for rev := int64(1); rev <= s.Revision; rev++ {
			c, _, err := db.Deployment(s, rev)
			if err != nil {
				return err
			}
			out = append(out, c.Serving)
		}
		return nil
	}))
	return
}

func TestRestoreTwoPorts(t *testing.T) {
	m, d, key := runtimeLabKey(t, 31)
	s := twoPorts(t, m)
	now := site.Serving{Port: 3000, Health: "/up", MemoryMiB: 512, GraceSeconds: 40}
	want := []site.Serving{{Port: 8080, Health: "/", MemoryMiB: 256, GraceSeconds: 15}, {Port: 3000, Health: "/up", MemoryMiB: 256, GraceSeconds: 15}, now}
	if got := versions(t, m, s.Domain); !slices.Equal(got, want) {
		t.Fatal(got)
	}

	// The whole server.
	r, _, data := openBackup(t, m, key, "")
	target, restore := restoreFixture(t, m, r.ID, data)
	plan, err := restore("")
	must(t, err)
	_, err = restore(plan.Confirmation)
	must(t, err)
	again := recordedSite(t, target, s.Domain)
	if got := versions(t, target, s.Domain); !slices.Equal(got, want) || again.Port != 3000 || again.Health != "/up" || again.MemoryMiB != 512 || again.GraceSeconds != 40 {
		t.Fatal(got, again)
	}
	if last := d.created[len(d.created)-1]; last != now {
		t.Fatal("started with other values", last)
	}

	// One site, on another server, as its first version there.
	r, _, data = openBackup(t, m, key, s.Domain)
	other, _ := newServer(t)
	other.services, other.connect = m.services, m.connect
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	source := read(t, m.host.key())
	copyTo := func(confirm string) (ImportPlan, error) {
		return other.RestoreSite(t.Context(), r.ID, path, "copy.test", confirm, bytes.NewReader(source))
	}
	draft, err := copyTo("")
	must(t, err)
	_, err = copyTo(draft.Confirmation)
	must(t, err)
	copied := recordedSite(t, other, "copy.test")
	if got := versions(t, other, "copy.test"); !slices.Equal(got, []site.Serving{now}) || copied.Port != 3000 || copied.GraceSeconds != 40 || copied.MemoryMiB != 512 {
		t.Fatal(got, copied)
	}

	// Both servers can go on from there, and repair their inventory offline.
	must(t, m.RecoverInventory(t.Context(), io.Discard))
	must(t, m.Rollback(t.Context(), s.Domain, 3))
	if s = recordedSite(t, m, s.Domain); s.Port != 8080 || s.Health != "/" || s.MemoryMiB != 512 {
		t.Fatal(s)
	}
}

// servingStage is a site with its own grace period, and a copy that runs the
// same version.
func servingStage(t *testing.T) (SiteManager, *portDocker, site.Site, site.Site) {
	t.Helper()
	return servingStageAt(t, 31)
}

func servingStageAt(t *testing.T, schema int) (SiteManager, *portDocker, site.Site, site.Site) {
	t.Helper()
	base, d := runtimeLab(t, schema)
	base.connect = func() (candidateEngine, error) {
		return &stagePorts{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: d.testDocker, runtime: "test"}}, ports: d}, nil
	}
	prod := onlineSite(t, base, stageSource)
	prod = applyDeployment(t, base, prod, "runtime", management.Selection{Memory: 512, Grace: 45})
	b, err := base.CloneBaseline(prod.Domain, stageTarget, 1, "")
	must(t, err)
	st, err := base.AllocateStaging(t.Context(), prod.Domain, stageTarget, b.ID)
	must(t, err)
	if st.GraceSeconds != 45 {
		t.Fatal("lost the grace period", st)
	}
	must(t, base.Authorize(st.Domain, stageRepo))
	st = recordedSite(t, base, st.Domain)
	first := management.Selection{Digest: releaseDigest(prod.Active)}
	moved := first
	moved.Port = 3000
	// The first version of a copy repeats production.
	folderReviews{t, base}.refused(st, "stage-launch", moved, "invalid")
	st = applyDeployment(t, base, st, "stage-launch", first)
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	return base, d, prod, st
}

func TestStagingServing(t *testing.T) {
	base, _, prod, st := servingStage(t)
	m := folderReviews{t, base}
	st = applyDeployment(t, base, st, "stage-launch", management.Selection{Digest: updateDigest, Port: 3000, Health: "/up"})
	st = applyDeployment(t, base, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	st = applyDeployment(t, base, st, "stage-runtime", management.Selection{Grace: 20, Restart: true})
	if st.Port != 3000 || st.Active.Grace() != 20 {
		t.Fatal(st)
	}
	if prod = recordedSite(t, base, prod.Domain); prod.Port != 8080 {
		t.Fatal("staging changed production", prod)
	}

	p := m.review(prod, "stage-promote", management.Selection{})
	if *p.Running != (management.Serving{Port: 8080, Health: "/", Memory: 256, Grace: 15}) || *p.Next != (management.Serving{Port: 3000, Health: "/up", Memory: 512, Grace: 45}) || *p.RanWith != (management.Limits{Memory: 256, Grace: 20}) {
		t.Fatalf("%+v %+v %+v", p.Running, p.Next, p.RanWith)
	}
	prod = applyDeployment(t, base, prod, "stage-promote", management.Selection{})
	if prod.Port != 3000 || prod.Health != "/up" || prod.MemoryMiB != 512 || prod.GraceSeconds != 45 || prod.Active.Image != otherImage {
		t.Fatal(prod)
	}
}

// The same image on another port is still something to promote.
func TestPromotePortOnly(t *testing.T) {
	m, d, prod, st := servingStage(t)
	folderReviews{t, m}.refused(prod, "stage-promote", management.Selection{}, "same_release")
	d.also = site.Serving{Port: 3000, Health: "/up"}
	applyDeployment(t, m, st, "stage-runtime", management.Selection{Port: 3000, Health: "/up", Restart: true})
	prod = applyDeployment(t, m, prod, "stage-promote", management.Selection{})
	if prod.Port != 3000 || prod.Health != "/up" || prod.Revision != 2 || prod.Active.Image != sourceImage {
		t.Fatal(prod)
	}
}

// Workers start after the switch, when it is too late to say no.
func TestRoomForWorkers(t *testing.T) {
	m, d := runtimeLab(t, 31)
	d.images[sourceImage] = site.Serving{Port: 8080, Health: "/"}
	s := onlineSite(t, m, stageSource)
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "meminfo"), []byte("MemTotal: 4194304 kB\nMemAvailable: 1048576 kB\n"), 0600))
	old := procDir
	procDir = dir
	t.Cleanup(func() { procDir = old })
	must(t, m.withInventory(true, func(db *inventory.Store, _ inventory.Server) error {
		if err := roomForWorkers(db, s, site.Serving{MemoryMiB: 700}); err != nil {
			t.Fatal("no workers", err)
		}
		if err := db.EnableProcess(s, schedulerProcess()); err != nil {
			return err
		}
		if err := roomForWorkers(db, s, site.Serving{MemoryMiB: 256, GraceSeconds: 5}); err != nil {
			t.Fatal("no change", err)
		}
		err := roomForWorkers(db, s, site.Serving{MemoryMiB: 700})
		want := engine.MemoryError{Needed: 700 + 444 + 256, Free: 1024}
		if e, ok := err.(*engine.MemoryError); !ok || *e != want {
			t.Fatal(err)
		}
		return nil
	}))
	in := management.Selection{Memory: 700, Restart: true}
	p, _, err := m.ManagementDeployment(t.Context(), s.ID, "runtime", in)
	must(t, err)
	if !p.Scheduler || p.MemorySum != 1400 || p.FreeMemory == nil || *p.FreeMemory != 1024 {
		t.Fatal(p.MemorySum, p.FreeMemory)
	}
	j, r := reviewDeployment(t, m, s, "runtime", in)
	out := m.Execute(t.Context(), j, r, func() bool { return true })
	if out != (agent.Result{State: agent.Failed, Info: "capacity: 1400 MiB needed, 1024 MiB free"}) {
		t.Fatal(out)
	}
	if now := recordedSite(t, m, s.Domain); now.MemoryMiB != 0 || now.Active.ID != s.Active.ID {
		t.Fatal(now)
	}
}

// stagePorts answers as a real image would, for a site with a staging copy.
type stagePorts struct {
	*processDocker
	ports *portDocker
}

func (d *stagePorts) Create(ctx context.Context, s site.Site, e site.Environment) (string, error) {
	return d.ports.Create(ctx, s, e)
}
func (d *stagePorts) Binding(ctx context.Context, s site.Site) (uint16, error) {
	return d.ports.Binding(ctx, s)
}
func (d *stagePorts) Remove(ctx context.Context, s site.Site) error { return d.ports.Remove(ctx, s) }
func (d *stagePorts) Stop(ctx context.Context, s site.Site) error   { return d.ports.Stop(ctx, s) }
