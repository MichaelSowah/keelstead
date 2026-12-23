// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

func settingChange(in management.Selection) map[string]site.Setting {
	x := site.Setting{Secret: in.Kind == "secret", Unset: in.Value == nil}
	if in.Value != nil {
		x.Value = *in.Value
	}
	return map[string]site.Setting{in.Name: x}
}

func (m SiteManager) configPlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() || s.Database.ID != "" && s.Database.State != "complete" {
		return p, agent.Refusal("unavailable")
	}
	if s.Candidate.Open() {
		return p, stagingBlocker(s)
	}
	p.Scope, p.Protected, p.Uploads = s.EnvironmentName, true, s.Uploads
	if p.Action == "uploads-enable" {
		if s.Uploads {
			return p, agent.Refusal("stale_plan")
		}
	} else {
		if _, managed := s.StagingControls()[strings.ToUpper(in.Name)]; managed || site.Reserved(in.Name) {
			return p, agent.Refusal("managed_setting")
		}
		if p.Action == "env-set" && in.Name == site.FolderVariable && s.Type == "php" && s.Active.Folder != "" {
			return p, folderRefusal(site.FolderSetting)
		}
		batch := settingChange(in)
		if site.ValidateChanges(batch) != nil || s.CheckIntegrations(batch) != nil {
			return p, agent.Refusal("managed_setting")
		}
		current, e := db.Settings(s, s.Config, nil)
		if e != nil {
			return p, e
		}
		old, exists := current[in.Name]
		if p.Action == "env-set" {
			if in.Value == nil || in.Draft == "" || (in.Mode == "replace") != exists || old.Secret && in.Kind != "secret" || !exists && len(current) >= 512 {
				return p, agent.Refusal("setting_conflict")
			}
			p.Draft = in.Draft
		} else if !exists {
			return p, agent.Refusal("setting_conflict")
		}
	}
	in.Value = nil
	b.Action = ""
	p.Plan = planHash("configuration/v1", b, p, in, s.Spec, s.Active, s.Candidate, s.Uploads, s.Stopped, s.BaselineID, s.Database.ID)
	return p, nil
}

func (m SiteManager) configRequest(ctx context.Context, db *inventory.Store, r agent.Request) agent.Result {
	err := m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		if r.Operation == "uploads-enable" {
			if e := db.UploadIntent(s); e != nil {
				return e
			}
			return m.ensureUploads(db, &s, 65532)
		}
		key, e := os.ReadFile(m.host.key())
		if e != nil {
			return e
		}
		_, e = db.ChangeSettings(s, key, settingChange(*r.Selection))
		return e
	})
	if err == nil {
		return agent.Result{State: agent.Success, Info: "complete"}
	}
	jobs, e := db.RequestJobs(r.ID)
	var refused *allocationRefused
	if e != nil || len(jobs) > 0 && !errors.As(err, &refused) {
		return interrupted
	}
	return agent.Result{State: agent.Failed, Info: settingFailure(err)}
}

func settingFailure(err error) string {
	// SQLite extended codes keep the primary result in the low byte.
	const sqliteFull = 13
	var sqlite interface{ Code() int }
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), errors.As(err, &sqlite) && sqlite.Code()&255 == sqliteFull:
		return "storage"
	case errors.Is(err, site.ErrSettingsLimit):
		return "settings_limit"
	default:
		return "unavailable"
	}
}

// Read metadata only. The two revisions are bound separately even if
// a value was replaced without changing either list of names.
func compareNames(db *inventory.Store, prod, stage site.Site, p *management.DeploymentPlan) error {
	a, e := db.Settings(prod, prod.Config, nil)
	if e != nil {
		return e
	}
	b, e := db.Settings(stage, stage.Config, nil)
	if e != nil {
		return e
	}
	exclusive := func(one, other map[string]site.Setting) []string {
		var names []string
		for k := range one {
			if _, exists := other[k]; !exists {
				names = append(names, k)
			}
		}
		slices.Sort(names)
		return names
	}
	p.OnlyStage, p.OnlyProduction = exclusive(b, a), exclusive(a, b)
	return nil
}
