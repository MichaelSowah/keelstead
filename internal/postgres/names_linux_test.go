// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// postgresLab needs a disposable, socket-only PostgreSQL 16 container.
func postgresLab(t *testing.T) context.Context {
	t.Helper()
	if os.Getenv("KEELSTEAD_TEST_BACKUP_LAB") != "1" {
		t.Skip("requires disposable PostgreSQL lab")
	}
	interfaces, err := net.Interfaces()
	if err != nil || len(interfaces) != 1 || interfaces[0].Flags&net.FlagLoopback == 0 || os.Geteuid() != 0 {
		t.Fatal("requires isolated container")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestChosenNamesOnServer(t *testing.T) {
	ctx := postgresLab(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := func(db, query string) string {
		t.Helper()
		out, err := sql(ctx, db, "postgres", "", query)
		must(err)
		return out
	}
	old := site.Database{ID: uuid.NewString(), Name: "shop", State: "complete", Config: 1}
	word := named("order")
	word.Owner, word.App = "table", "select"
	list := []site.Database{old, word, named("shop"), named("shop_two")}
	app, ddl := strings.Repeat("a", 64), strings.Repeat("d", 64)
	for i, d := range list {
		if d.Real != "" {
			must(Free(ctx, site.DatabaseChoice{Name: d.Real, Owner: d.Owner, App: d.App}))
		}
		must(InspectManaged(ctx, d, false))
		must(ProvisionManaged(ctx, d, app, ddl))
		// A repeated request continues the same database.
		must(ProvisionManaged(ctx, d, app, ddl))
		if empty, err := Empty(ctx, d); err != nil || !empty {
			t.Fatal(d.Physical(), empty, err)
		}
		_, err := sql(ctx, d.Physical(), d.Role(true), ddl, "CREATE TABLE facts(n int); INSERT INTO facts VALUES (42);")
		must(err)
		if out, e := sql(ctx, d.Physical(), d.Role(false), app, "SELECT n FROM facts"); e != nil || out != "42" {
			t.Fatal(d.Physical(), out, e)
		}
		if size, e := Size(ctx, d); e != nil || size <= 0 {
			t.Fatal(size, e)
		}
		// Every earlier one is still exactly as it should be.
		for _, before := range list[:i+1] {
			must(InspectManaged(ctx, before, true))
		}
	}
	for _, d := range list {
		for _, other := range list {
			if d.ID == other.ID {
				continue
			}
			for role, pw := range map[string]string{d.Role(false): app, d.Role(true): ddl} {
				if _, err := sql(ctx, other.Physical(), role, pw, "SELECT 1"); err == nil {
					t.Error(role + " reached " + other.Physical())
				}
			}
		}
	}

	// Names that somebody else made on this server are taken too.
	admin("postgres", `CREATE ROLE visitor`)
	admin("postgres", `CREATE DATABASE theirs`)
	for c, field := range map[site.DatabaseChoice]string{{Name: "shop"}: "name", {Name: "theirs"}: "name", {Name: "fine", Owner: "visitor"}: "owner", {Name: "fine", App: "select"}: "application"} {
		if err := Free(ctx, c); !errors.Is(err, site.ErrNameTaken) || site.RefusedField(err) != field {
			t.Error(c, err, site.RefusedField(err))
		}
	}
	theirs := named("theirs")
	if err := ProvisionManaged(ctx, theirs, app, ddl); err == nil {
		t.Error("took over a database of somebody else")
	}
	if out := admin("postgres", "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname='theirs'"); out != "postgres" {
		t.Error("changed its owner to " + out)
	}

	// Remove one after another. The rest must not notice.
	for i, d := range list {
		must(Disable(ctx, d))
		if _, err := sql(ctx, d.Physical(), d.Role(false), app, "SELECT 1"); err == nil {
			t.Error("still opens after Disable: " + d.Physical())
		}
		if _, err := InspectRetired(ctx, d); err != nil {
			t.Fatal(d.Physical(), err)
		}
		for range 3 {
			o, err := InspectRemoval(ctx, d)
			must(err)
			must(o.Apply(ctx, d))
		}
		must(ReloadAfterRemoval(ctx, d))
		for _, rest := range list[i+1:] {
			must(InspectManaged(ctx, rest, true))
			if out, e := sql(ctx, rest.Physical(), rest.Role(false), app, "SELECT n FROM facts"); e != nil || out != "42" {
				t.Fatal(rest.Physical(), out, e)
			}
		}
		if d.Real != "" {
			must(Free(ctx, site.DatabaseChoice{Name: d.Real, Owner: d.Owner, App: d.App}))
		}
	}
}
