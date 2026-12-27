// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

func TestCloneBaseline(t *testing.T) {
	for _, typ := range []string{"go", "php", "docker", "static", "proxy"} {
		t.Run(typ, func(t *testing.T) {
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			path := t.TempDir() + "/db"
			must(os.WriteFile(path, nil, 0600))
			db, e := Open(path, false)
			must(e)
			defer db.Close()
			must(createFirst(db, "ubuntu", "test", ""))
			h, e := db.Server()
			must(e)
			spec := site.Spec{Type: typ, Domain: "prod.test", Health: "/"}
			if !spec.Direct() {
				spec.Port = 8080
			}
			prod, e := db.Register(h.ID, spec)
			must(e)
			const target = "stage.test"
			if _, err := db.CloneBaseline(prod, target, 1, ""); err == nil {
				t.Fatal("undeployed source")
			}
			const repo = "ghcr.io/team/app"
			key := vault.Generate()
			if !spec.Direct() {
				must(db.Authorize(prod, repo))
				_, e = db.ChangeSettings(prod, key, map[string]site.Setting{"EXAMPLE": {Secret: true, Value: "private-test"}})
				must(e)
			}
			reload := func() { prod, e = db.Site(spec.Domain); must(e) }
			reload()
			digest := strings.Repeat("a", 64)
			publish := func() {
				switch typ {
				case "proxy":
					origin := site.Origin{URL: "http://127.0.0.1:18080", Address: "127.0.0.1:18080"}
					digest = origin.Digest(spec.Health)
					must(db.ApproveOrigin(prod, origin))
					_, e = db.StageArtifact(prod, site.Candidate{Origin: origin, Digest: digest})
					must(e)
				case "static":
					_, e = db.StageArtifact(prod, site.Candidate{Digest: digest, IndexHash: strings.Repeat("c", 64)})
					must(e)
				default:
					c, e := db.BeginCandidate(prod, repo+"@sha256:"+digest, "", prod.Revision)
					must(e)
					must(db.AdvanceCandidate(&c, "creating", "linux/amd64", "local-image"))
					c.ContainerID = "test"
					must(db.AdvanceCandidate(&c, "starting", "", ""))
					c.Port = 32100
					must(db.AdvanceCandidate(&c, "probing", "", ""))
					must(db.AdvanceCandidate(&c, "ready", "", ""))
				}
				reload()
				p, e := db.BeginRoute(prod, "local", "site.activate")
				must(e)
				must(db.CommitRoute(p))
				must(db.FinishRoute(p.ID, true))
				reload()
			}
			publish()
			if v, _ := db.schemaVersion(); v != 16 {
				t.Fatal("ordinary deployment changed compatibility", v)
			}
			_, e = db.Register(h.ID, site.Spec{Domain: "taken.test", Type: "static", Health: "/"})
			must(e)
			if _, e = db.CloneBaseline(prod, "taken.test", 1, ""); !errors.Is(e, site.ErrConflict) {
				t.Fatal(e)
			}
			_, e = db.db.Exec(`CREATE TRIGGER interrupt BEFORE INSERT ON jobs WHEN new.operation='site.clone.prepare' BEGIN SELECT RAISE(ABORT,'interrupt'); END`)
			must(e)
			if _, e = db.CloneBaseline(prod, target, 1, ""); e == nil {
				t.Fatal("ignored interrupted capture")
			}
			if v, _ := db.schemaVersion(); v != 16 {
				t.Fatal("failed capture migrated schema", v)
			}
			_, e = db.db.Exec("DROP TRIGGER interrupt")
			must(e)
			b, e := db.CloneBaseline(prod, target, 1, "")
			must(e)
			if b.ID == "" || b.SourceID != prod.ID || b.Target != target || b.DeploymentID != prod.Active.ID || b.ReleaseID != prod.Active.ReleaseID || b.Digest != digest || b.Config != prod.Config || b.Revision != 1 {
				t.Fatal(b)
			}
			must(db.Close())
			db, e = Open(path, false)
			must(e)
			defer db.Close()
			reload()
			if _, e = db.Site(target); !errors.Is(e, site.ErrMissing) {
				t.Fatal("staging exposed")
			}
			retry, e := db.CloneBaseline(prod, target, 1, "")
			must(e)
			checked, e := db.CloneBaseline(prod, target, 0, b.ID)
			must(e)
			if retry != b || checked != b {
				t.Fatal("retry changed source")
			}
			if _, e = db.CloneBaseline(prod, "other.test", 0, b.ID); e == nil {
				t.Fatal("accepted wrong target")
			}
			var jobs int
			must(db.db.QueryRow("SELECT count(*) FROM jobs WHERE operation='site.clone.prepare'").Scan(&jobs))
			if jobs != 1 {
				t.Fatal(jobs)
			}
			if _, e = db.AllocateStaging(prod, "taken.test", b.ID); !errors.Is(e, site.ErrConflict) {
				t.Fatal("adopted another site", e)
			}
			if v, _ := db.schemaVersion(); v != 17 {
				t.Fatal("failed allocation advanced schema")
			}
			if _, e = db.AllocateStaging(prod, "other.test", b.ID); e == nil {
				t.Fatal("accepted wrong target")
			}
			st, e := db.AllocateStaging(prod, target, b.ID)
			must(e)
			if st.ApplicationID != prod.ID || st.ID == prod.ID || st.BaselineID != b.ID || st.Config != 0 || st.Uploads || st.Database.ID != "" || st.Repository != "" || st.Revision != 0 || st.EnvironmentName != "staging" {
				t.Fatal("incorrect staging identity", st)
			}
			retryStage, e := db.AllocateStaging(prod, target, b.ID)
			must(e)
			if !retryStage.Equal(st) {
				t.Fatal("non-idempotent allocation")
			}
			if _, e = db.CloneBaseline(prod, target, 0, b.ID); e != nil {
				t.Fatal(e)
			}
			if _, e = db.BeginRetirement(prod); e == nil {
				t.Fatal("orphaned staging")
			}
			if _, e = db.CloneBaseline(st, "other.test", 1, ""); e == nil {
				t.Fatal("cloned staging")
			}
			other, e := db.CloneBaseline(prod, "other.test", 1, "")
			must(e)
			if _, e = db.AllocateStaging(prod, other.Target, other.ID); e == nil {
				t.Fatal("two staging environments")
			}
			retire := func(st site.Site) {
				p, e := db.BeginRetirement(st)
				must(e)
				must(db.Archive(p))
			}
			retire(st)
			if _, e = db.AllocateStaging(prod, target, b.ID); e == nil {
				t.Fatal("revived retired staging")
			}
			oldBase := b
			b, e = db.CloneBaseline(prod, target, 1, "")
			must(e)
			if b.ID == oldBase.ID {
				t.Fatal("reused retired baseline")
			}
			newStage, e := db.AllocateStaging(prod, target, b.ID)
			must(e)
			if newStage.ID == st.ID {
				t.Fatal("inherited archived resources")
			}
			// A route-only change must invalidate the baseline even for identical bits.
			old := prod
			publish()
			if _, e = db.CloneBaseline(old, target, 1, ""); e == nil {
				t.Fatal("stale source snapshot")
			}
			if _, e = db.CloneBaseline(prod, target, 0, b.ID); e == nil || !strings.Contains(e.Error(), "stale") {
				t.Fatal("missed production change", e)
			}
			if _, e = db.AllocateStaging(prod, target, b.ID); e == nil {
				t.Fatal("retried stale allocation")
			}
			if _, e = db.AllocateStaging(prod, other.Target, other.ID); e == nil {
				t.Fatal("allocated stale plan")
			}
			retire(newStage)
			fresh, e := db.CloneBaseline(prod, target, 2, "")
			must(e)
			if fresh.ID == b.ID || fresh.DeploymentID == b.DeploymentID || fresh.Digest != b.Digest {
				t.Fatal(fresh)
			}
			if !spec.Direct() {
				digest = strings.Repeat("b", 64)
				publish()
				if _, e = db.CloneBaseline(prod, target, 0, fresh.ID); e == nil {
					t.Fatal("missed hotfix")
				}
				fresh, e = db.CloneBaseline(prod, target, 3, "")
				must(e)
				if fresh.Digest != digest || fresh.ReleaseID == b.ReleaseID {
					t.Fatal("did not capture hotfix")
				}
				_, e = db.ChangeSettings(prod, key, map[string]site.Setting{"OTHER": {Value: "updated"}})
				must(e)
				reload()
				if _, e = db.CloneBaseline(prod, target, 0, fresh.ID); e == nil {
					t.Fatal("accepted pending config")
				}
				if _, e = db.CloneBaseline(prod, target, prod.Revision, ""); e == nil {
					t.Fatal("captured unapplied settings")
				}
			}
			// The same production hostname can be registered again under a new ID.
			retired, e := db.BeginRetirement(prod)
			must(e)
			must(db.Archive(retired))
			prod, e = db.Register(h.ID, spec)
			must(e)
			if !spec.Direct() {
				must(db.Authorize(prod, repo))
				reload()
			}
			publish()
			if _, e = db.CloneBaseline(prod, target, 0, b.ID); e == nil {
				t.Fatal("new production inherited baseline")
			}
			if _, e = db.CloneBaseline(prod, target, 1, ""); e != nil {
				t.Fatal(e)
			}
		})
	}
}
