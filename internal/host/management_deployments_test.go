// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

type memoryObservation struct {
	candidateEngine
	id    string
	state string
}

func (d *memoryObservation) Inspect(_ context.Context, s site.Site) (site.Runtime, error) {
	d.id = s.Candidate.ID
	return site.Runtime{State: d.state, MemoryMiB: 512}, nil
}

func TestPrivateCandidateAlongsideActive(t *testing.T) {
	ctx := t.Context()
	m, d, _ := stagingFixture(t, "php", "FrankenPHP v1.9.0 PHP 8.4.12 extensions Core,json,pdo_pgsql")
	prod, err := m.Status(stageSource)
	must(t, err)
	d.runtime = "FrankenPHP v1.9.0 PHP 8.5.1 extensions Core,json"
	other := stageRepo + "@sha256:" + strings.Repeat("b", 64)
	c, err := m.Launch(ctx, stageSource, other, 1)
	must(t, err)
	held, err := m.ManagementCandidate(ctx, prod.ID)
	must(t, err)
	if held.Candidate == nil || held.Candidate.ID != c.ID || held.Candidate.Step != "ready" || held.Candidate.Runtime != "PHP 8.5.1" || held.Candidate.Digest != "sha256:"+strings.Repeat("b", 64) {
		t.Fatal(held)
	}
	live, err := m.ManagementRelease(ctx, prod.ID, 1)
	must(t, err)
	if live.Source != "operator" || !live.Live || live.Runtime != "PHP 8.4.12" || live.Digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatal(live)
	}
	if _, err = m.ManagementRelease(ctx, prod.ID, 2); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]any{live, held})
	for _, forbidden := range []string{stageRepo, "extensions", "LIVE_ONLY", "production-test", "containerId", "imageId"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal(string(raw))
		}
	}
	observe := &memoryObservation{candidateEngine: d, state: "running"}
	m.connect = func() (candidateEngine, error) { return observe, nil }
	settings, err := m.ManagementSettings(ctx, prod.ID)
	must(t, err)
	if observe.id != prod.Active.ID || settings.MemoryMiB != 256 || settings.LiveMemoryMiB == nil || *settings.LiveMemoryMiB != 512 {
		t.Fatal(settings, observe.id)
	}
	observe.state = "missing"
	settings, err = m.ManagementSettings(ctx, prod.ID)
	must(t, err)
	if settings.LiveMemoryMiB != nil || settings.MemoryMiB != 256 {
		t.Fatal(settings)
	}
	must(t, m.Activate(ctx, stageSource, c.ID, "local", 1))
	after, err := m.ManagementCandidate(ctx, prod.ID)
	must(t, err)
	if after.Candidate != nil {
		t.Fatal("published candidate still shown")
	}
	prev, err := m.ManagementRelease(ctx, prod.ID, 1)
	must(t, err)
	if prev.Live || !reflect.DeepEqual(prev.Artifact, live.Artifact) {
		t.Fatal(prev)
	}
}

func TestCIReadBoundToEnvironment(t *testing.T) {
	ctx := t.Context()
	m, _, _ := stagingFixture(t, "go", "go1.26.12")
	g, err := m.BindCI(stageSource, "local", "private-key-fingerprint")
	must(t, err)
	_, err = m.DeployCI(ctx, g, stageRepo+"@sha256:"+strings.Repeat("c", 64), 1)
	must(t, err)
	h, err := m.ManagementCI(ctx, g.SiteID)
	must(t, err)
	if len(h.Items) != 1 || h.Items[0].CommittedRevision != 2 || h.Items[0].RouteStep != "complete" || h.Items[0].CandidateStep != "ready" || h.Items[0].ExpectedRevision != 1 {
		t.Fatal(h)
	}
	raw, _ := json.Marshal(h)
	if strings.Contains(string(raw), g.Actor) || strings.Contains(string(raw), stageRepo) {
		t.Fatal(string(raw))
	}
	stage, err := m.Status(stageTarget)
	must(t, err)
	empty, err := m.ManagementCI(ctx, stage.ID)
	must(t, err)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal(empty)
	}
	if _, err = m.ManagementRelease(ctx, stage.ID, 1); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
}

// Use a private lab inventory. Give each published revision a separate CI
// attempt so the detail lookup cannot accidentally use the newest candidate.
func TestDeploymentReadMeasurement(t *testing.T) {
	if os.Getenv("KS_MEASURE_HISTORY") != "1" {
		t.Skip("set KS_MEASURE_HISTORY=1")
	}
	m, _, _ := stagingFixture(t, "go", "go1.26.12")
	prod, err := m.recorded(stageSource)
	must(t, err)
	quiet, err := m.Create(site.Spec{Domain: "quiet.test", Type: "go", Port: 8080, Health: "/"})
	must(t, err)
	db, err := sql.Open("sqlite", m.host.database())
	must(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec("PRAGMA foreign_keys=ON")
	must(t, err)
	tx, err := db.Begin()
	must(t, err)
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TEMP TABLE seq AS WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i+1 FROM n WHERE i<100000)
		 SELECT i,printf('11111111-1111-4111-8111-%012d',i) cid, printf('22222222-2222-4222-8222-%012d',i) rid FROM n`,
		`INSERT INTO jobs(id,operation,target,step,finished_at) SELECT cid,'site.private',?,'ready',CURRENT_TIMESTAMP FROM seq`,
		`INSERT INTO jobs(id,operation,target,step,finished_at) SELECT rid,'site.activate',?,'complete',CURRENT_TIMESTAMP FROM seq`,
		`INSERT INTO candidates(job_id,site_id,expected_revision,image,release_id,container_id,port,config,runtime)
		SELECT cid,site_id,i-1,image,release_id,container_id,port,config,runtime FROM seq CROSS JOIN candidates WHERE site_id=?`,
		`INSERT INTO local_images(job_id,image_id) SELECT cid,image_id FROM seq CROSS JOIN local_images`,
		`INSERT INTO ci_requests SELECT cid,'private-key','local' FROM seq`,
		`INSERT INTO route_changes SELECT rid,?,i,cid,'local',1 FROM seq`,
		`UPDATE site_policies SET active_revision=100000 WHERE site_id=?`,
	} {
		var args []any
		if strings.Contains(q, "?") {
			args = append(args, prod.ID)
		}
		_, err = tx.Exec(q, args...)
		must(t, err)
	}
	must(t, tx.Commit())
	measure := func(name string, read func(context.Context) bool) {
		t.Helper()
		start := time.Now()
		for range 5 {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			ok := read(ctx)
			cancel()
			if !ok {
				t.Fatal(name)
			}
		}
		t.Logf("%s mean over 5 reads: %v", name, time.Since(start)/5)
	}
	measure("site list", func(ctx context.Context) bool {
		v, e := m.ManagementReleases(ctx, prod.ID, 25)
		return e == nil && len(v) == 25 && v[0].Revision == 100000
	})
	measure("server list", func(ctx context.Context) bool {
		v, e := m.ManagementRecentReleases(ctx, 25)
		return e == nil && len(v) == 25 && v[0].Revision == 100000
	})
	measure("detail r50000", func(ctx context.Context) bool {
		v, e := m.ManagementRelease(ctx, prod.ID, 50000)
		return e == nil && v.Revision == 50000 && !v.Live
	})
	measure("CI quiet sibling", func(ctx context.Context) bool {
		v, e := m.ManagementCI(ctx, quiet.ID)
		return e == nil && len(v.Items) == 0
	})
	measure("CI", func(ctx context.Context) bool {
		v, e := m.ManagementCI(ctx, prod.ID)
		if e != nil || len(v.Items) != 25 || v.Items[0].CommittedRevision != 100000 {
			t.Logf("CI read: %v, rows %d, context %v", e, len(v.Items), ctx.Err())
			if len(v.Items) > 0 {
				t.Logf("first row: %+v", v.Items[0])
			}
			return false
		}
		return true
	})
}

func TestDeploymentArtifactDisplay(t *testing.T) {
	for _, tc := range []struct{ kind, runtime, display string }{
		{"go", "go1.26.12", "Go 1.26.12"},
		{"node", "Node.js v26.15.1", "Node.js v26.15.1"},
		{"node", "Node.js v24.24.0", "Node.js v24.24.0"},
		{"php", "FrankenPHP v1.9.0 PHP 8.5.1 extensions Core,json", "PHP 8.5.1"},
		{"php", "unknown version with private details", ""},
		{"docker", "arbitrary container output", ""},
		{"proxy", "", ""}, {"static", "", ""},
	} {
		s := site.Site{Spec: site.Spec{Type: tc.kind}, Repository: stageRepo}
		c := site.Candidate{Runtime: tc.runtime, Image: sourceImage, Digest: strings.Repeat("a", 64)}
		kind := "image"
		if s.Direct() {
			c.Image = ""
			kind = tc.kind
		}
		got, err := deploymentArtifact(s, c)
		must(t, err)
		if got.Kind != kind || got.Runtime != tc.display || got.Digest != "sha256:"+c.Digest {
			t.Fatal(tc, got)
		}
	}
}

func TestSourceDisclosure(t *testing.T) {
	ctx := t.Context()
	m, _, _ := stagingFixture(t, "docker", "")
	prod, e := m.recorded(stageSource)
	must(t, e)
	stage, e := m.recorded(stageTarget)
	must(t, e)
	p, e := m.ManagementSources(ctx, prod.ID)
	must(t, e)
	if p.Repository != stageRepo || len(p.Origins) != 0 || p.Truncated {
		t.Fatal(p)
	}
	q, e := m.ManagementSources(ctx, stage.ID)
	must(t, e)
	if q.Repository != "" || len(q.Origins) != 0 {
		t.Fatal("production approval leaked to sibling")
	}
	proxy, e := m.Create(site.Spec{Domain: "sources.test", Type: "proxy", Health: "/"})
	must(t, e)
	for i := 25; i >= 0; i-- {
		_, e = m.AuthorizeOrigin(ctx, proxy.Domain, fmt.Sprintf("http://127.0.0.1:%d", 12000+i), false)
		must(t, e)
	}
	p, e = m.ManagementSources(ctx, proxy.ID)
	must(t, e)
	if p.Repository != "" || !p.Truncated || len(p.Origins) != 25 || p.Origins[0].Address != "127.0.0.1:12000" || p.Origins[24].Address != "127.0.0.1:12024" {
		t.Fatal(p)
	}
	for _, read := range []func() (any, error){
		func() (any, error) { return m.ManagementList(ctx, "", 25) },
		func() (any, error) { return m.ManagementEnvironment(ctx, proxy.ID) },
		func() (any, error) { return m.ManagementRecentReleases(ctx, 25) },
		func() (any, error) { return m.ManagementRelease(ctx, prod.ID, 1) },
		func() (any, error) { return m.ManagementSettings(ctx, prod.ID) },
	} {
		v, err := read()
		must(t, err)
		b, err := json.Marshal(v)
		must(t, err)
		if strings.Contains(string(b), stageRepo) || strings.Contains(string(b), "127.0.0.1:") {
			t.Fatal("unexpected disclosure", string(b))
		}
	}
	db, e := sql.Open("sqlite", m.host.database())
	must(t, e)
	defer db.Close()
	_, e = db.Exec("UPDATE origins SET address='private' WHERE site_id=? AND address='127.0.0.1:12001'", proxy.ID)
	must(t, e)
	if v, e := m.ManagementSources(ctx, proxy.ID); e == nil || len(v.Origins) != 0 {
		t.Fatal("partial list after invalid pin", v)
	}
}
