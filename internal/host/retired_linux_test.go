// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/postgres"
	"github.com/keelstead/keelstead/internal/site"
)

// Run only in the disposable PostgreSQL lab, never against an installed host.
func TestRetirementPostgres(t *testing.T) {
	requireBackupLab(t)
	m, r := previewLab(t)
	r.uploadUID = 65532
	ctx := t.Context()
	s, err := m.Create(site.Spec{Domain: "db.test", Type: "docker", Port: 8080, Health: "/"})
	must(t, err)
	must(t, m.EnableUploads(s.Domain))
	d, err := m.CreateDatabase(ctx, s.Domain, site.DatabaseChoice{Name: "orders"})
	must(t, err)
	s, err = m.recorded(s.Domain)
	must(t, err)
	must(t, m.Delete(ctx, s.Domain, Confirmation(s)))
	run := func(query string) string {
		t.Helper()
		cmd := exec.Command("/usr/sbin/runuser", "-u", "postgres", "--", "/usr/bin/psql", "-XqAtw", "-v", "ON_ERROR_STOP=1", "-d", "postgres")
		cmd.Stdin = strings.NewReader(query)
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(e, string(out))
		}
		return string(out)
	}
	state := func() string {
		return run(`BEGIN READ ONLY; SHOW transaction_read_only;
 SELECT oid,datname,datdba,datacl FROM pg_database ORDER BY oid;
 SELECT oid,rolname,rolcanlogin,rolsuper,shobj_description(oid,'pg_authid') FROM pg_roles ORDER BY oid;
 SELECT * FROM pg_auth_members ORDER BY oid;
 SELECT pg_conf_load_time(); ROLLBACK;`)
	}
	check := func(block string) {
		before, hba := state(), read(t, postgres.HBAPath)
		p := unchangedPreview(t, m, r, s.ID, block)
		if !strings.HasPrefix(before, "on\n") || before != state() || !bytes.Equal(hba, read(t, postgres.HBAPath)) {
			t.Fatal("catalog or HBA changed")
		}
		if block == "" && (p.Bytes <= 0 || !strings.Contains(strings.Join(p.Resources, " "), d.Physical())) {
			t.Fatal(p)
		}
	}
	check("")
	run("GRANT pg_monitor TO " + d.Role(false))
	check("PostgreSQL")
	run("REVOKE pg_monitor FROM " + d.Role(false))
	run("COMMENT ON ROLE " + d.Role(false) + " IS 'other'")
	check("PostgreSQL")
	run("COMMENT ON ROLE " + d.Role(false) + " IS 'Keelstead " + d.ID + "'")
	check("")
	must(t, os.WriteFile(postgres.HBAPath, append(read(t, postgres.HBAPath), []byte("# "+d.Role(true)+"\n")...), 0600))
	check("HBA")
}

func TestRetirementMounts(t *testing.T) {
	requireBackupLab(t)
	m, _ := previewLab(t)
	// The lab's /dev/shm is a separate tmpfs. Both roots may have
	// different devices, but neither can contain another mount.
	dir, err := os.MkdirTemp("/dev/shm", "preview-")
	must(t, err)
	t.Cleanup(func() { os.Remove(dir + "/.purge"); os.Remove(dir) })
	must(t, os.Chmod(dir, 0755))
	must(t, os.Mkdir(dir+"/.purge", 0700))
	p := PurgePreview{}
	p.ID = "951948b2-bb85-4077-aad2-6ede633925fd"
	p.Application = p.ID
	must(t, p.inspectStatic(t.Context(), dir))
	must(t, p.inspectUploads(t.Context(), m.host.sites, 65532, true))
	dev, err := inspect.Open("/dev")
	must(t, err)
	defer dev.Close()
	if f, e := inspect.Child(dev, "shm"); e == nil {
		f.Close()
		t.Fatal("crossed nested mount")
	} else if !strings.Contains(e.Error(), "filesystem boundary") {
		t.Fatal(e)
	}
}
