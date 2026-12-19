// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

func TestPurgeUpgrade(t *testing.T) {
	testutil.RequireInspector(t)
	ctx := t.Context()
	m, _, key := nodeHost(t)
	var err error
	m.host.data, err = filepath.EvalSymlinks(m.host.data)
	must(t, err)
	must(t, m.UpgradeWorkers(ctx))
	if _, err = m.UpgradeInventoryTo(ctx, 27, "", nil, nil); err == nil || !strings.Contains(err.Error(), "26") {
		t.Fatal(err)
	}
	upgradeForNode(t, m, key)
	registerNode(t, m, workerDomain)
	startNode(t, m, workerDomain, "public")
	a, stop := labAgent(t, m)
	r, _, _ := openBackup(t, m, key, "")
	if _, err = m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade); err == nil || !strings.Contains(err.Error(), "pause") {
		t.Fatal(err)
	}
	a.call("pause", "", nil)
	queue := read(t, m.host.data+"/queue.db")
	changed, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, acceptUpgrade)
	must(t, err)
	if !changed || !bytes.Equal(queue, read(t, m.host.data+"/queue.db")) {
		t.Fatal("missing upgrade or changed queue")
	}
	before := read(t, m.host.database())
	if changed, err = m.UpgradeInventoryTo(ctx, 27, "", nil, nil); err != nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
		t.Fatal(changed, err)
	}
	if _, err = m.UpgradeInventory(ctx, r.ID, nil, acceptUpgrade); err == nil {
		t.Fatal("implicit downgrade")
	}
	stop()
	var b bytes.Buffer
	must(t, m.ExportPurgeAudit(ctx, &b))
	if !strings.Contains(b.String(), r.ID) || strings.Contains(b.String(), "private-value") {
		t.Fatal(b.String())
	}
	checkInventoryVersion(t, m, 27)
}

func TestPurgeUpgradeRefusals(t *testing.T) {
	testutil.RequireInspector(t)
	for _, name := range []string{"cancel", "stale", "pending", "during prompt", "archive", "site", "expired", "future"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			m, _, key := nodeHost(t)
			var err error
			m.host.data, err = filepath.EvalSymlinks(m.host.data)
			must(t, err)
			upgradeForNode(t, m, key)
			registerNode(t, m, workerDomain)
			a, stop := labAgent(t, m)
			defer stop()
			a.call("pause", "", nil)
			queue := func() { a.call("submit", "", &agent.Request{Operation: "backup", ID: uuid.NewString()}) }
			scope := ""
			if name == "site" {
				scope = workerDomain
			}
			r, _, _ := openBackup(t, m, key, scope)
			switch name {
			case "expired", "future":
				r.Completed = time.Now().Add(-25 * time.Hour)
				if name == "future" {
					r.Completed = time.Now().Add(time.Hour)
				}
				b, e := json.Marshal(r)
				must(t, e)
				must(t, os.WriteFile(filepath.Join(m.host.backups(), r.ID, "receipt.json"), b, 0600))
			case "pending":
				queue()
			case "stale":
				_, err = m.Create(site.Spec{Type: "static", Domain: "later.test", Health: "/"})
				must(t, err)
			}
			before := read(t, m.host.database())
			changed, err := m.UpgradeInventoryTo(ctx, 27, r.ID, nil, func(Receipt) error {
				switch name {
				case "during prompt":
					queue()
				case "archive":
					must(t, os.WriteFile(filepath.Join(m.host.backups(), r.ID, "archive.tar.age"), nil, 0600))
				case "cancel":
					return errors.New("cancel")
				default:
					t.Fatal("unexpected prompt")
				}
				return nil
			})
			if err == nil || changed || !bytes.Equal(before, read(t, m.host.database())) {
				t.Fatal("unexpected change", err)
			}
			checkInventoryVersion(t, m, 26)
		})
	}
}
