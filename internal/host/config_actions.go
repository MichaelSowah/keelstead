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
	if in.Variables != nil {
		batch := map[string]site.Setting{}
		for _, v := range in.Variables {
			batch[v.Name] = v.Setting()
		}
		return batch
	}
	x := site.Setting{Secret: in.Kind == "secret", Unset: in.Value == nil, Visible: in.Kind != "secret"}
	if in.Value != nil {
		x.Value = *in.Value
	}
	return map[string]site.Setting{in.Name: x}
}

func (m SiteManager) configPlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if !s.Container() {
		return p, agent.Refusal("unavailable")
	}
	if e := wholeDatabases(s); e != nil {
		return p, e
	}
	variable := management.VariableAction(p.Action)
	// A variable waits for a deployment to end. See Execute.
	if !variable && s.Candidate.Open() {
		return p, stagingBlocker(s)
	}
	if in.Restart {
		switch {
		case s.Revision == 0:
			return p, agent.Refusal("deployment_required")
		case s.Stopped:
			return p, agent.Refusal("site_stopped")
		case s.Allows(s.Active.Image) != nil:
			return p, agent.Refusal("stale_plan")
		}
	}
	p.Scope, p.Uploads = s.EnvironmentName, s.Uploads
	var old site.Setting
	var exists bool
	if p.Action == "uploads-enable" {
		if s.Uploads {
			return p, agent.Refusal("stale_plan")
		}
	} else if in.Variables != nil {
		return m.variablesPlan(db, s, b, p, in)
	} else {
		if _, managed := s.StagingControls()[strings.ToUpper(in.Name)]; managed || site.Reserved(in.Name) {
			return p, agent.Refusal("managed_setting")
		}
		if p.Action == "env-set" && s.Reserves(s.Active, in.Name) {
			return p, folderRefusal(site.SettingTaken(in.Name))
		}
		batch := settingChange(in)
		if site.ValidateChanges(batch) != nil || s.CheckIntegrations(batch) != nil {
			return p, agent.Refusal("managed_setting")
		}
		current, e := db.Settings(s, s.Config, nil)
		if e != nil {
			return p, e
		}
		old, exists = current[in.Name]
		if p.Action == "env-set" {
			if in.Value == nil || in.Draft == "" || (in.Mode == "replace") != exists || old.Secret && in.Kind != "secret" || !exists && len(current) >= 512 {
				return p, agent.Refusal("setting_conflict")
			}
			if e = s.TakesVariables(s.Active, []string{in.Name + "=" + *in.Value}); e != nil {
				return p, folderRefusal(e)
			}
			p.Draft = in.Draft
		} else if !exists {
			return p, agent.Refusal("setting_conflict")
		}
	}
	in.Value = nil
	b.Action = ""
	if variable {
		// Leave out what a deployment changes, or the saved review would be
		// stale by the time that deployment ends. Other variables may change
		// too, but this one has to be as it was.
		last, e := db.SettingChange(s, in.Name)
		if e != nil {
			return p, e
		}
		p.Plan = planHash("variable/v2", b.Server, b.Inventory, p.Action, s.ID, s.Domain, s.EnvironmentName, in, last, exists, old.Secret, s.BaselineID, s.Database.ID)
		return p, nil
	}
	p.Plan = planHash("configuration/v1", b, p, in, s.Spec, s.Active, s.Candidate, s.Uploads, s.Stopped, s.BaselineID, s.Database.ID)
	return p, nil
}

// variablesPlan reviews several variables that are saved together. Like that of
// one variable, the review leaves out what a deployment changes.
func (m SiteManager) variablesPlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, in management.Selection) (management.DeploymentPlan, error) {
	if in.Draft == "" || management.ValidVariables(in.Variables).Code != "" {
		return p, agent.Refusal("setting_conflict")
	}
	current, e := db.Settings(s, s.Config, nil)
	if e != nil {
		return p, e
	}
	controls, total := s.StagingControls(), len(current)
	type reviewed struct {
		management.NewVariable
		Last   int64
		Secret bool
	}
	var list []reviewed
	for _, v := range in.Variables {
		refuse := func(code string) (management.DeploymentPlan, error) {
			return p, site.InField(v.Name, agent.Refusal(code))
		}
		if _, managed := controls[strings.ToUpper(v.Name)]; managed || site.Reserved(v.Name) {
			return refuse("managed_setting")
		}
		if s.Reserves(s.Active, v.Name) {
			return p, site.InField(v.Name, folderRefusal(site.SettingTaken(v.Name)))
		}
		if e := s.TakesVariables(s.Active, []string{v.Name + "=" + v.Setting().Value}); e != nil {
			return p, site.InField(v.Name, folderRefusal(e))
		}
		if v.Link != "" && (!s.Database.Links(v.Link) || s.Database.State != "complete") {
			return refuse("link_unavailable")
		}
		if s.CheckIntegrations(map[string]site.Setting{v.Name: v.Setting()}) != nil {
			return refuse("managed_setting")
		}
		old, exists := current[v.Name]
		if (v.Mode == "replace") != exists || old.Secret && v.Kind != "secret" {
			return refuse("setting_conflict")
		}
		if !exists {
			total++
		}
		last, e := db.SettingChange(s, v.Name)
		if e != nil {
			return p, e
		}
		v.Value = nil
		list = append(list, reviewed{v, last, old.Secret})
	}
	if total > 512 {
		return p, agent.Refusal("too_many_variables")
	}
	p.Draft, in.Variables, in.Count = in.Draft, nil, 0
	b.Action = ""
	p.Plan = planHash("variables/v1", b.Server, b.Inventory, p.Action, s.ID, s.Domain, s.EnvironmentName, in, list, s.BaselineID, s.Database.ID)
	return p, nil
}

// configRequest returns an error only when a change was saved and the site
// then did not restart with it.
func (m SiteManager) configRequest(ctx context.Context, db *inventory.Store, r agent.Request) (agent.Result, error) {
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
		defer clear(key)
		if r.Selection.Restart {
			return db.SaveForRestart(s, key, settingChange(*r.Selection))
		}
		_, e = db.ChangeSettings(s, key, settingChange(*r.Selection))
		return e
	})
	if err == nil {
		if r.Selection != nil && r.Selection.Restart {
			// The change stays saved whatever happens now. The running copy
			// keeps its values until the new one has passed its checks.
			err = m.Lifecycle(ctx, r.Domain, "restart", 0)
			if err != nil {
				return agent.Result{}, errors.Join(err, m.dropRestart(ctx, db, r.Domain))
			}
		}
		return agent.Result{State: agent.Success, Info: "complete"}, nil
	}
	jobs, e := db.RequestJobs(r.ID)
	var refused *allocationRefused
	if e != nil || len(jobs) > 0 && !errors.As(err, &refused) {
		return interrupted, nil
	}
	return agent.Result{State: agent.Failed, Info: settingFailure(err)}, nil
}

// dropRestart removes the copy a failed restart made, once it is certain that
// visitors were not switched to it. Otherwise it would hold up the next change.
func (m SiteManager) dropRestart(ctx context.Context, db *inventory.Store, domain string) error {
	s, err := db.Site(domain)
	if err != nil || !s.Candidate.Open() || s.Candidate.Step != "ready" {
		return err
	}
	if only, err := db.RestartOnly(s.Candidate.ID); err != nil || !only {
		return err
	}
	return m.discard(context.WithoutCancel(ctx), domain, s.Candidate.ID)
}

// restarting reports whether an interrupted request was to restart as well.
func (m SiteManager) restarting(id string) (restart bool) {
	_ = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		v, err := db.SaveSteps(id)
		restart = v.Restart
		return err
	})
	return
}

// ManagementSave reads the stages of a request that saves a variable and
// restarts, and the revision it put online. Restart comes from the sealed
// request, which is erased when the job ends. The journal answers from then on.
func (m SiteManager) ManagementSave(ctx context.Context, id string, restart bool, state, code string) ([]management.Stage, int64, error) {
	var v inventory.SaveSteps
	err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (e error) {
		v, e = db.SaveSteps(id)
		return
	})
	if err != nil || !restart && !v.Restart {
		return nil, 0, err
	}
	stages := []management.Stage{{ID: "save"}, {ID: "restart"}}
	stageStates(stages, []bool{v.Saved, v.Revision > 0}, state, code)
	return stages, v.Revision, nil
}

// OpenReleases returns which of these sites have an unfinished private
// release. Variable changes wait for it.
func (m SiteManager) OpenReleases(ids []string) (map[string]bool, error) {
	open := map[string]bool{}
	err := m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		items, err := db.Sites()
		for _, s := range items {
			if s.Candidate.Open() && slices.Contains(ids, s.ID) {
				open[s.ID] = true
			}
		}
		return err
	})
	return open, err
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
