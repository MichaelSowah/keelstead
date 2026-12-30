// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// A Node.js site from before the upgrade keeps its database address, also when
// it is restored from a backup, before or after the upgrade.
func TestNodeFilesInventoryUpgrade(t *testing.T) {
	ctx := t.Context()
	m, key := upgradeTo(t, 35)
	registerNode(t, m, stageSource)
	early, _, alone := openBackup(t, m, key, stageSource)
	r, _, data := openBackup(t, m, key, "")
	must(t, upgradeInventory(t, ctx, m, 36, r.ID))
	checkInventoryVersion(t, m, 36)
	before := read(t, m.host.database())
	if changed, err := m.UpgradeInventoryTo(ctx, 36, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err := m.UpgradeInventoryTo(ctx, 35, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatal(err)
	}
	var out bytes.Buffer
	must(t, m.RecoverInventory(ctx, &out))
	if !strings.Contains(out.String(), "Schema 36 unchanged") {
		t.Fatal(out.String())
	}
	clients := func(domain string) bool {
		t.Helper()
		s, err := m.recorded(domain)
		must(t, err)
		return s.NodeClients
	}
	_, err := m.Create(site.Spec{Domain: "next.test", Type: "node", Health: "/", Port: 3000})
	must(t, err)
	if clients(stageSource) || !clients("next.test") {
		t.Fatal("wrong sites get the addresses for Node.js")
	}
	restore := func(receipt, name string, archive []byte) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "site.tar")
		must(t, os.WriteFile(path, archive, 0600))
		plan := ImportPlan{}
		for range 2 {
			plan, err = m.RestoreSite(ctx, receipt, path, name, plan.Confirmation, bytes.NewReader(read(t, m.host.key())))
			must(t, err)
		}
	}
	restore(early.ID, "early.test", alone)
	late, _, archive := openBackup(t, m, key, stageSource)
	restore(late.ID, "late.test", archive)
	if clients("early.test") || clients("late.test") {
		t.Fatal("a restored site changed its database address")
	}
	registered, _, archive := openBackup(t, m, key, "next.test")
	restore(registered.ID, "again.test", archive)
	if !clients("again.test") {
		t.Fatal("a restored new site lost its database address")
	}

	target, run := restoreFixture(t, m, r.ID, data)
	checkInventoryVersion(t, target, inventory.NewestVersion)
	plan, err := run("")
	must(t, err)
	_, err = run(plan.Confirmation)
	must(t, err)
	checkInventoryVersion(t, target, 35)
}

// A repair has to notice every change in the new tables.
func TestNodeFilesRecoveryEvidence(t *testing.T) {
	m, _, _ := deploymentLabKey(t, 36)
	s := liveSite(t, m, "shop.test")
	labSQL(t, m, "INSERT INTO node_clients(site_id) VALUES('"+s.ID+"')")
	labSQL(t, m, `INSERT INTO release_start(job_id,command) VALUES('`+s.Active.ID+`','["node","server.js"]')`)
	f := recoveryFile{path: m.host.database(), check: inventory.CheckRecoveryLayout}
	for _, stmt := range []string{`UPDATE release_start SET command='["node","other.js"]'`, "DELETE FROM release_start", "DELETE FROM node_clients"} {
		func() {
			release, err := f.reserve(t.Context())
			must(t, err)
			defer release()
			q := inspect.Queries(f.tx)
			before, err := f.recoveryState(t.Context(), q, 36)
			must(t, err)
			_, err = f.tx.ExecContext(t.Context(), stmt)
			must(t, err)
			if after, err := f.recoveryState(t.Context(), q, 36); err != nil || before.records == after.records {
				t.Error("missed", stmt, err)
			}
		}()
	}
}

func nodeLab(t *testing.T, schema int) (SiteManager, age.Identity) {
	t.Helper()
	m, d, key := deploymentLabKey(t, schema)
	node := &nodeDocker{replicaDocker: &replicaDocker{processDocker: &processDocker{stageDocker: &stageDocker{testDocker: d}}, live: map[string]string{}, identities: map[string]site.Process{}}}
	m.connect = func() (candidateEngine, error) { return node, nil }
	m.tools.database = &setupPostgres{}
	return m, key
}

// The folders of a version belong to its start command too.
func TestMadeKeyHasTheStartCommand(t *testing.T) {
	m, _ := nodeLab(t, 36)
	key := func(start string) string {
		k, err := m.madeKey(site.Candidate{Tree: site.Tree{Files: "a", Start: start}}, nil)
		must(t, err)
		return k
	}
	if a := key(`["node","a.js"]`); a != key(`["node","a.js"]`) || a == key(`["node","b.js"]`) || a == key("") {
		t.Fatal("two start commands share their folders")
	}
}

// What a Node.js site had on schema 35 it has on 36, byte for byte.
func TestUpgradeKeepsNodeVariables(t *testing.T) {
	m, key := nodeLab(t, 35)
	domains := map[string]string{"pg.test": site.PostgreSQL, "my.test": site.MySQL}
	values := func() map[string][]string {
		t.Helper()
		out := map[string][]string{}
		for domain := range domains {
			must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
				env, e := m.environment(db, s, s.Active)
				out[domain] = env.Values
				return e
			}))
		}
		return out
	}
	for domain, engine := range domains {
		registerNode(t, m, domain)
		must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
			d, e := m.reserve(db, s, site.DatabaseChoice{Name: "shop_" + strings.TrimSuffix(domain, ".test"), Engine: engine})
			if e == nil {
				_, e = m.provision(t.Context(), db, s, d)
			}
			return e
		}))
		deployedImage(t, m, domain, sourceImage, 0)
	}
	before := values()
	if !strings.Contains(strings.Join(before["my.test"], " "), "?unix_socket=/var/run/mysqld/mysqld.sock") || len(before["pg.test"]) < 5 {
		t.Fatal(before)
	}
	a, stop := labAgent(t, m)
	a.call("pause", "", nil)
	stop()
	r, _, _ := openBackup(t, m, key, "")
	must(t, upgradeInventory(t, t.Context(), m, 36, r.ID))
	if after := values(); !reflect.DeepEqual(before, after) {
		t.Fatalf("the variables changed:\n%v\n%v", before, after)
	}
}

// The variables of a Node.js site from before the upgrade stay exactly what
// they were, on both database servers. A new one gets the usual names on both.
func TestNodeDatabaseVariables(t *testing.T) {
	m, _ := nodeLab(t, 36)
	given := func(domain, engine string, before bool) (names []string, address string) {
		t.Helper()
		s, err := m.Create(site.Spec{Domain: domain, Type: "node", Health: "/", Port: 3000})
		must(t, err)
		if before {
			labSQL(t, m, "DELETE FROM node_clients WHERE site_id='"+s.ID+"'")
		}
		must(t, m.Authorize(domain, stageRepo))
		must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
			d, e := m.reserve(db, s, site.DatabaseChoice{Name: strings.ReplaceAll(strings.TrimSuffix(domain, ".test"), "-", "_"), Engine: engine})
			if e == nil {
				_, e = m.provision(t.Context(), db, s, d)
			}
			return e
		}))
		s = deployedImage(t, m, domain, sourceImage, 0)
		must(t, m.writeSite(domain, func(db *inventory.Store, s site.Site) error {
			env, e := m.environment(db, s, s.Active)
			for _, v := range env.Values {
				name, value, _ := strings.Cut(v, "=")
				names = append(names, name)
				if name == "DATABASE_URL" {
					_, address, _ = strings.Cut(value, "?")
				}
			}
			return e
		}))
		return names, address
	}
	own := []string{"PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE"}
	usual := []string{"DATABASE_URL", "DB_URL", "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_DATABASE", "DB_USERNAME", "DB_PASSWORD"}
	mysql := append(slices.Clone(usual), "DB_SOCKET")
	for _, c := range []struct {
		domain, engine string
		before         bool
		want           []string
		address        string
	}{
		{"old-pg.test", site.PostgreSQL, true, slices.Clone(own), ""},
		{"new-pg.test", site.PostgreSQL, false, slices.Concat(own, usual), "host=%2Fvar%2Frun%2Fpostgresql"},
		{"old-my.test", site.MySQL, true, slices.Clone(mysql), "unix_socket=/var/run/mysqld/mysqld.sock"},
		{"new-my.test", site.MySQL, false, slices.Clone(mysql), "socketPath=/var/run/mysqld/mysqld.sock"},
	} {
		slices.Sort(c.want)
		if got, address := given(c.domain, c.engine, c.before); !slices.Equal(got, c.want) || address != c.address {
			t.Errorf("%s: %v %s", c.domain, got, address)
		}
	}
}

func TestNodeTakesFilesButNoRepository(t *testing.T) {
	for _, schema := range []int{35, 36} {
		m, _, _ := deploymentLabKey(t, schema)
		s, err := m.Create(site.Spec{Domain: "node.test", Type: "node", Health: "/", Port: 3000})
		must(t, err)
		files, repository := error(agent.Refusal(site.NodeUpgrade)), error(agent.Refusal(site.NodeUpgrade))
		if schema == 36 {
			files, repository = nil, agent.Refusal(site.FilesType)
		}
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			if got := takesFiles(db, s); !errors.Is(got, files) {
				t.Errorf("files on %d: %v", schema, got)
			}
			if got := takesRepository(db, s); !errors.Is(got, repository) {
				t.Errorf("repository on %d: %v", schema, got)
			}
			return nil
		}))
	}
}
