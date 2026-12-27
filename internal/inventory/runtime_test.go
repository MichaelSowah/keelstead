// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

func image(c string) string { return "ghcr.io/example/shop@sha256:" + digestOf(c) }

// online puts the private version of a site online.
func online(t *testing.T, s *Store, item site.Site, op string) site.Site {
	t.Helper()
	item = readied(t, s, item)
	mode := item.Mode
	if mode == "" {
		mode = "local"
	}
	p, err := s.BeginRoute(item, mode, op)
	workerCheck(t, err)
	workerCheck(t, s.CommitRoute(p))
	workerCheck(t, s.FinishRoute(p.ID, true))
	return reload(t, s, item.Domain)
}

func deployedAs(t *testing.T, s *Store, item site.Site, r site.Release) site.Site {
	t.Helper()
	c, err := s.BeginRelease(item, r, item.Revision)
	workerCheck(t, err)
	item.Candidate = c
	if got := reload(t, s, item.Domain).Candidate; got.Serving != c.Serving {
		t.Fatal("the record differs", got.Serving, c.Serving)
	}
	return online(t, s, item, "site.activate")
}

// oldSite has two versions from before inventory 31 and was then upgraded.
func oldSite(t *testing.T) (*Store, site.Site) {
	t.Helper()
	s, _, old := setupFixture(t, 30)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	item.Repository = "ghcr.io/example/shop"
	_, err := s.db.Exec("UPDATE site_policies SET repository=? WHERE site_id=?", item.Repository, item.ID)
	workerCheck(t, err)
	item = reload(t, s, item.Domain)
	item = deployedAs(t, s, item, site.Release{Image: image("a")})
	item = deployedAs(t, s, item, site.Release{Image: image("b")})
	if item.Active.Serving != (site.Serving{}) {
		t.Fatal("a record on inventory 30", item.Active)
	}
	workerCheck(t, s.UpgradeServingSchema(t.Context(), uuid.NewString()))
	return s, reload(t, s, item.Domain)
}

func version(t *testing.T, s *Store, item site.Site, rev int64) site.Serving {
	t.Helper()
	c, _, err := s.Deployment(item, rev)
	workerCheck(t, err)
	return c.Serving
}

func TestPortChangeAcrossUpgrade(t *testing.T) {
	s, item := oldSite(t)
	port, health := item.Port, item.Health
	if port == 3000 || health == "/ready" {
		t.Fatal("wrong fixture", item.Spec)
	}
	// A version that names nothing gets the values of the site.
	item = deployedAs(t, s, item, site.Release{Image: image("c")})
	if item.Active.Serving != (site.Serving{Port: port, Health: health, MemoryMiB: 256, GraceSeconds: 15}) || version(t, s, item, 1) != (site.Serving{}) {
		t.Fatal(item.Active.Serving, version(t, s, item, 1))
	}

	c, err := s.BeginRuntime(item, site.Serving{Port: 3000, Health: "/ready", MemoryMiB: 512, GraceSeconds: 40})
	workerCheck(t, err)
	if got := reload(t, s, item.Domain); got.Spec != item.Spec || got.MemoryMiB != 0 || got.GraceSeconds != 0 || version(t, s, got, 1) != (site.Serving{}) {
		t.Fatal("saved before the switch", got)
	}
	item.Candidate = c
	item = online(t, s, item, RuntimeOp)
	if item.Port != 3000 || item.Health != "/ready" || item.MemoryMiB != 512 || item.GraceSeconds != 40 || item.Active.Image != image("c") {
		t.Fatal(item)
	}
	for _, rev := range []int64{1, 2} {
		if version(t, s, item, rev) != (site.Serving{Port: port, Health: health}) {
			t.Fatal("no old values for version", rev, version(t, s, item, rev))
		}
	}
	if version(t, s, item, 3).MemoryMiB != 256 {
		t.Fatal("changed a recorded version")
	}

	// A rollback brings the port back with the image, never old limits.
	prior, _, err := s.Deployment(item, 1)
	workerCheck(t, err)
	item = deployedAs(t, s, item, prior.Release())
	if item.Port != port || item.Health != health || item.MemoryMiB != 512 || item.GraceSeconds != 40 ||
		item.Active.Serving != (site.Serving{Port: port, Health: health, MemoryMiB: 512, GraceSeconds: 40}) {
		t.Fatal(item)
	}
	var n int
	workerCheck(t, s.db.QueryRow("SELECT count(*) FROM candidates c LEFT JOIN release_serving r ON r.job_id=c.job_id WHERE c.site_id=? AND r.job_id IS NULL", item.ID).Scan(&n))
	if n != 0 {
		t.Fatal(n, "versions without values")
	}
}

// A change of limits alone leaves older versions as they are.
func TestLimitsForLater(t *testing.T) {
	s, item := oldSite(t)
	for _, v := range []site.Serving{{}, {Port: 3000}, {Health: "/up"}, {Port: 3000, MemoryMiB: 512}, {MemoryMiB: 64}, {GraceSeconds: 61}} {
		if s.SaveLimits(item, v) == nil {
			t.Error("saved", v)
		}
	}
	workerCheck(t, s.SaveLimits(item, site.Serving{MemoryMiB: 512}))
	workerCheck(t, s.SaveLimits(item, site.Serving{GraceSeconds: 30}))
	item = reload(t, s, item.Domain)
	if item.MemoryMiB != 512 || item.GraceSeconds != 30 || item.Active.Grace() != 15 || item.Active.Serving != (site.Serving{}) {
		t.Fatal(item)
	}
	// The next start of any kind uses them.
	c, err := s.BeginRuntime(item, site.Serving{GraceSeconds: 20})
	workerCheck(t, err)
	if c.Serving.MemoryMiB != 512 || c.Serving.GraceSeconds != 20 {
		t.Fatal(c.Serving)
	}
	item.Candidate = c
	if s.SaveLimits(item, site.Serving{GraceSeconds: 5}) == nil {
		t.Fatal("saved during a deployment")
	}
	item = online(t, s, item, RuntimeOp)
	if item.MemoryMiB != 512 || item.GraceSeconds != 20 || version(t, s, item, 1) != (site.Serving{}) {
		t.Fatal(item, version(t, s, item, 1))
	}
	workerCheck(t, s.SaveLimits(item, site.Serving{MemoryMiB: 256, GraceSeconds: 15}))
	if item = reload(t, s, item.Domain); item.MemoryLimit() != 256 || item.GraceLimit() != 15 {
		t.Fatal(item)
	}
}

// A version made for this change has no other use.
func TestRuntimeReleaseHasOneUse(t *testing.T) {
	s, item := oldSite(t)
	c, err := s.BeginRuntime(item, site.Serving{Port: 3000})
	workerCheck(t, err)
	if single, renamed, err := s.OneSwitch(c.ID); err != nil || !single || renamed {
		t.Fatal(single, renamed, err)
	}
	item.Candidate = c
	item = readied(t, s, item)
	for _, op := range []string{"site.activate", "site.restart", cutoverOp} {
		if _, err := s.BeginRoute(item, "local", op); err == nil {
			t.Fatal("switched by", op)
		}
	}
	p, err := s.BeginRoute(item, "local", RuntimeOp)
	workerCheck(t, err)
	workerCheck(t, s.FinishRoute(p.ID, false))
	if got := reload(t, s, item.Domain); got.Port != item.Port || got.Revision != item.Revision {
		t.Fatal("a failed switch changed the site", got)
	}
	other := deployedCandidate(t)
	if _, err := other.store.BeginRoute(other.item, "local", RuntimeOp); err == nil {
		t.Fatal("an ordinary version changed the settings")
	}
}

type waiting struct {
	store *Store
	item  site.Site
}

func deployedCandidate(t *testing.T) waiting {
	t.Helper()
	s, item := oldSite(t)
	var err error
	item.Candidate, err = s.BeginRelease(item, site.Release{Image: image("d")}, item.Revision)
	workerCheck(t, err)
	return waiting{s, readied(t, s, item)}
}

func TestServingBeforeUpgrade(t *testing.T) {
	s, _, old := setupFixture(t, 30)
	item := approvedSite(t, s, old.ServerID, "shop.test")
	before := inventoryRows(t, s.db)
	for _, v := range []site.Serving{{Port: 3000}, {Health: "/other"}, {GraceSeconds: 20}, {MemoryMiB: 512}} {
		if _, err := s.BeginRelease(item, site.Release{Image: item.Repository + "@sha256:" + digestOf("a"), Serving: v}, 0); !errors.Is(err, site.ServingUpgrade) {
			t.Error(v, err)
		}
	}
	if err := s.SaveLimits(item, site.Serving{GraceSeconds: 20}); !errors.Is(err, site.ServingUpgrade) {
		t.Error(err)
	}
	if _, err := s.BeginRuntime(item, site.Serving{Port: 3000}); !errors.Is(err, site.ServingUpgrade) {
		t.Error(err)
	}
	if !reflect.DeepEqual(before, inventoryRows(t, s.db)) {
		t.Fatal("a refusal wrote something")
	}
	// The values the site already has are not a change.
	_, err := s.BeginRelease(item, site.Release{Image: item.Repository + "@sha256:" + digestOf("a"), Serving: site.Serving{Port: item.Port, Health: item.Health}}, 0)
	workerCheck(t, err)
}

func TestProxyHealthPerVersion(t *testing.T) {
	s, _, old := setupFixture(t, 31)
	_, err := s.Register(old.ServerID, site.Spec{Type: "proxy", Domain: "api.test", Health: "/"})
	workerCheck(t, err)
	item := reload(t, s, "api.test")
	o := site.Origin{URL: "http://127.0.0.1:10080", Address: "127.0.0.1:10080"}
	workerCheck(t, s.ApproveOrigin(item, o))
	publish := func(op string) {
		t.Helper()
		p, err := s.BeginRoute(item, "local", op)
		workerCheck(t, err)
		workerCheck(t, s.CommitRoute(p))
		workerCheck(t, s.FinishRoute(p.ID, true))
		item = reload(t, s, "api.test")
	}
	item.Candidate, err = s.StageArtifact(item, site.Candidate{Origin: o, Digest: o.Digest("/")})
	workerCheck(t, err)
	publish("site.activate")
	if item.Active.Serving != (site.Serving{Health: "/"}) {
		t.Fatal(item.Active)
	}
	for _, v := range []site.Serving{{Port: 80}, {MemoryMiB: 512}, {GraceSeconds: 5}} {
		if _, err = s.BeginRuntime(item, v); err == nil {
			t.Error("a proxy has no", v)
		}
	}
	item.Candidate, err = s.BeginRuntime(item, site.Serving{Health: "/up"})
	workerCheck(t, err)
	if waiting := reload(t, s, "api.test"); waiting.Health != "/" || waiting.Candidate.Digest != o.Digest("/up") {
		t.Fatal(waiting)
	}
	publish(RuntimeOp)
	if item.Health != "/up" || item.Active.Digest != o.Digest("/up") || item.Port != 0 || item.MemoryMiB != 0 {
		t.Fatal(item)
	}
	prior, _, err := s.Deployment(item, 1)
	workerCheck(t, err)
	item.Candidate, err = s.StageArtifact(item, prior)
	workerCheck(t, err)
	publish("site.rollback")
	if item.Health != "/" || item.Active.Digest != o.Digest("/") {
		t.Fatal(item)
	}
}

// The archive of a site and its active version have to agree. Values of
// another version stay in the archive.
func TestImportServing(t *testing.T) {
	s, item := oldSite(t)
	key := hostKey(t, s)
	c, err := s.BeginRuntime(item, site.Serving{Port: 3000, Health: "/up", GraceSeconds: 40})
	workerCheck(t, err)
	item.Candidate = c
	item = online(t, s, item, RuntimeOp)
	records, err := s.BackupRecords(t.Context(), item)
	workerCheck(t, err)
	if len(records["release_serving"]) != 3 {
		t.Fatal(records["release_serving"])
	}
	n := 0
	try := func(source site.Site, edit func([]map[string]any) []map[string]any) error {
		t.Helper()
		n++
		spec := source.Spec
		spec.Domain = strings.Repeat("x", n) + ".test"
		_, err := s.Register(item.ServerID, spec)
		workerCheck(t, err)
		target := reload(t, s, spec.Domain)
		raw, err := json.Marshal(map[string]any{"release_serving": edit(cloneRows(records["release_serving"])), "site_limits": records["site_limits"]})
		workerCheck(t, err)
		if err = s.ImportRecords(target, source, raw, key, key); err != nil {
			return err
		}
		if target = reload(t, s, spec.Domain); target.GraceSeconds != 40 || target.Port != 3000 {
			t.Fatal(target)
		}
		return nil
	}
	same := func(v []map[string]any) []map[string]any { return v }
	workerCheck(t, try(item, same))
	active := func(name string, value any) func([]map[string]any) []map[string]any {
		return func(rows []map[string]any) []map[string]any {
			for _, r := range rows {
				if r["job_id"] == item.Active.ID {
					r[name] = value
				}
			}
			return rows
		}
	}
	for name, edit := range map[string]func([]map[string]any) []map[string]any{
		"another port": active("port", 4000), "another path": active("health", "/"), "a bad path": active("health", "up"), "a bad port": active("port", 70000),
		"other limits": active("grace_seconds", 5), "no release": active("job_id", "x"),
		"nothing": func([]map[string]any) []map[string]any { return nil },
	} {
		if try(item, edit) == nil {
			t.Error("imported", name)
		}
	}
	wrong := item
	wrong.Port = 8080
	if try(wrong, same) == nil {
		t.Error("imported a site that is not where its release is")
	}
}

func cloneRows(rows []map[string]any) (out []map[string]any) {
	for _, r := range rows {
		c := map[string]any{}
		for k, v := range r {
			c[k] = v
		}
		out = append(out, c)
	}
	return
}

func TestStagingKeepsGrace(t *testing.T) {
	s, item := oldSite(t)
	workerCheck(t, s.SaveLimits(item, site.Serving{MemoryMiB: 512, GraceSeconds: 45}))
	item = reload(t, s, item.Domain)
	b, err := s.CloneBaseline(item, "stage.test", item.Revision, "")
	workerCheck(t, err)
	stage, err := s.AllocateStaging(item, "stage.test", b.ID)
	workerCheck(t, err)
	if stage.GraceSeconds != 45 || stage.Port != item.Port || stage.Health != item.Health {
		t.Fatal(stage)
	}
	again, err := s.AllocateStaging(item, "stage.test", b.ID)
	workerCheck(t, err)
	if again.GraceSeconds != 45 {
		t.Fatal(again)
	}
}
