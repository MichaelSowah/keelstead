// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/inspect"
)

// A policy describes ownership, never executable SQL for removal. The live
// schema supplies the table set and edges. Selection expressions are trusted
// constants only; unknown or missing relationships invalidate the snapshot.
type retirementRule struct {
	since                    int
	action, edges, selection string
}

func retirementRules(version int) map[string]retirementRule {
	const candidate = "job_id IN (SELECT job_id FROM candidates WHERE site_id=?1)"
	const site = "site_id=?1"
	const env = "environment_id=?1"
	rules := map[string]retirementRule{
		"restored_from":         {40, "delete", "site_id=sites.id", site},
		"site_checks":           {40, "delete", "site_id=sites.id", site},
		"disk_limits":           {40, "delete", "site_id=sites.id", site},
		"schedule_destinations": {40, "delete", "schedule_id=backup_schedules.id:CASCADE destination_id=destinations.id", "schedule_id IN (SELECT id FROM backup_schedules WHERE site_id=?1)"},
		"server_details":        {40, "keep", "", ""},
		"destinations":          {40, "keep", "", ""},
		"remote_copies":         {40, "keep", "destination_id=destinations.id", ""},
		"message_services":      {40, "keep", "", ""},
		"muted_events":          {40, "keep", "", ""},
		"metric_alerts":         {40, "keep", "", ""},
		"panel_address":         {40, "keep", "", ""},
		"wordpress":             {39, "delete", "site_id=sites.id", site},
		"release_wordpress":     {39, "delete", "job_id=candidates.job_id", candidate},
		"image_sites":           {39, "delete", "site_id=sites.id", site},
		"release_image":         {39, "delete", "job_id=candidates.job_id", candidate},
		"proxy_sites":           {39, "delete", "site_id=sites.id", site},
		"release_proxy":         {39, "delete", "job_id=candidates.job_id", candidate},
		"site_news":             {39, "delete", "site_id=sites.id", site},
		"go_clients":            {38, "delete", "site_id=sites.id", site},
		"package_groups":        {38, "delete", "site_id=sites.id", site},
		"release_static":        {37, "delete", "job_id=candidates.job_id", candidate},
		"removed_files":         {37, "delete", "site_id=sites.id", site},
		"release_start":         {36, "delete", "job_id=candidates.job_id", candidate},
		"node_clients":          {36, "delete", "site_id=sites.id", site},
		"visitor_names":         {35, "delete", "site_id=sites.id", site},
		"sftp_accounts":         {35, "delete", "site_id=sites.id", site},
		"backup_schedules":      {35, "delete", "site_id=sites.id", site},
		"trash":                 {35, "delete", "site_id=sites.id", site},
		"cloudflare_networks":   {35, "keep", "", ""},
		"purge_extras":          {35, "block", "operation_id=purge_intents.id", ""},
		"ci_keys":               {34, "delete", "site_id=sites.id", site},
		"ci_commands":           {34, "delete", "site_id=sites.id", site},
		"ci_files":              {34, "delete", "site_id=sites.id job_id=candidates.job_id", site},
		"ci_address":            {34, "keep", "", ""},
		"release_php":           {34, "delete", "job_id=candidates.job_id", candidate},
		"access_secrets":        {33, "keep", "", ""},
		"file_command_runs":     {33, "delete", "job_id=jobs.id site_id=sites.id", site},
		"access_uses":           {33, "delete", "site_id=sites.id access_id=access_secrets.id", site},
		"file_command_sets":     {33, "delete", "site_id=sites.id job_id=jobs.id", site},
		"site_folders":          {33, "delete", "site_id=sites.id", site},
		"prepared_files":        {33, "delete", "site_id=sites.id", site},
		"migration_files":       {33, "delete", "job_id=migrations.job_id", "job_id IN (SELECT job_id FROM migrations WHERE environment_id=?1)"},
		"release_files":         {33, "delete", "job_id=candidates.job_id", candidate},
		"file_sources":          {33, "delete", "site_id=sites.id", site},
		"shown_commands":        {32, "delete", "environment_id=environments.id", env},
		"cron_pauses":           {32, "delete", "site_id=sites.id", site},
		"cron_jobs":             {32, "delete", "site_id=sites.id", site},
		"command_steps":         {32, "delete", "site_id+set_number=command_sets.site_id+number job_id=jobs.id", site},
		"release_commands":      {32, "delete", "job_id=candidates.job_id site_id+set_number=command_sets.site_id+number", site},
		"command_sets":          {32, "delete", "site_id=sites.id job_id=jobs.id", site},
		"site_routing":          {32, "delete", "site_id=sites.id site_id+active=routing_versions.site_id+number", site},
		"routing_versions":      {32, "delete", "site_id=sites.id job_id=jobs.id", site},
		"certificate_names":     {32, "delete", "site_id=sites.id certificate_id=certificates.id", site},
		"certificates":          {32, "delete", "site_id=sites.id job_id=jobs.id", site},
		"route_edits":           {32, "delete", "job_id=jobs.id site_id=sites.id", site},
		"site_names":            {32, "delete", "site_id=sites.id", site},
		"credentials":           {31, "keep", "", ""},
		"release_serving":       {31, "delete", "job_id=candidates.job_id", candidate},
		"site_limits":           {31, "delete", "site_id=sites.id", site},
		"visible_settings":      {30, "delete", "site_id+name+revision=settings.site_id+name+revision", site},
		"database_accounts":     {30, "delete", "database_id=jobs.id site_id=sites.id job_id=jobs.id", site},
		"database_names":        {30, "delete", "database_id=jobs.id site_id=sites.id", site},
		"further_databases":     {30, "delete", "id=jobs.id site_id=sites.id removal=jobs.id", site},
		"release_details":       {29, "delete", "job_id=candidates.job_id", candidate},
		"private_sites":         {29, "delete", "site_id=sites.id", site},
		"address_changes":       {29, "delete", "site_id=sites.id job_id=jobs.id", site},
		"planned_changes":       {29, "delete", "site_id=sites.id", site},
		"planned_stages":        {29, "delete", "change_id=planned_changes.id", "change_id IN (SELECT id FROM planned_changes WHERE site_id=?1)"},
		"release_folders":       {28, "delete", "job_id=candidates.job_id", candidate},
		"migration_folders":     {28, "delete", "job_id=migrations.job_id", "job_id IN (SELECT job_id FROM migrations WHERE environment_id=?1)"},
		"purge_coverage":        {27, "keep", "", env},
		"purge_intents":         {27, "block", "inventory_id+archive_id+environment_id=purge_coverage.inventory_id+archive_id+environment_id", ""},
		"purge_resources":       {27, "block", "operation_id=purge_intents.id", ""},
		"purge_completions":     {27, "keep", "", env},
		"purge_audit":           {27, "keep", "", env},
		"server":                {1, "keep", "init_job=jobs.id", ""},
		"jobs":                  {1, "keep", "", "target=?1"},
		"secrets":               {1, "delete", "", "site=?1"},
		"sites":                 {2, "delete", "server_id=server.id", "id=?1"},
		"site_policies":         {3, "delete", "site_id=sites.id latest_job=jobs.id", site},
		"candidates":            {3, "delete", "job_id=jobs.id site_id=sites.id release_id=releases.id", site},
		"releases":              {3, "delete", "", "id IN (SELECT release_id FROM candidates WHERE site_id=?1)"},
		"route_changes":         {4, "delete", "job_id=jobs.id site_id=sites.id candidate_id=candidates.job_id", site},
		"settings":              {7, "delete", "site_id=sites.id", site},
		"databases":             {8, "delete", "id=jobs.id site_id=sites.id", site},
		"archived_sites":        {9, "delete", "site_id=sites.id job_id=jobs.id", site},
		"origins":               {10, "delete", "site_id=sites.id", site},
		"route_artifacts":       {10, "delete", "job_id=candidates.job_id", candidate},
		"ci_requests":           {11, "delete", "job_id=candidates.job_id", candidate},
		"environments":          {12, "delete", "id=sites.id application_id=sites.id", "id=?1"},
		"migrations":            {15, "delete", "job_id=jobs.id environment_id=environments.id database_id=databases.id", env},
		"local_images":          {16, "delete", "job_id=candidates.job_id", candidate},
		"clone_baselines":       {17, "delete", "job_id=jobs.id production_id=environments.id deployment_id=candidates.job_id", "production_id=?1 OR job_id IN (SELECT baseline_id FROM environments WHERE id=?1)"},
		"promotions":            {19, "delete", "candidate_id=candidates.job_id baseline_id=clone_baselines.job_id stage_id=environments.id stage_deployment=candidates.job_id", "candidate_id IN (SELECT job_id FROM candidates WHERE site_id=?1)"},
		"processes":             {20, "delete", "environment_id=environments.id", env},
		"restored_sites":        {22, "delete", "site_id=sites.id", site},
		"suspended_processes":   {22, "delete", "", env},
		"request_journal":       {23, "keep", "", "target=?1 OR id IN (SELECT request_id FROM jobs WHERE target=?1)"},
		"worker_groups":         {25, "delete", "environment_id=environments.id", env},
		"worker_replicas":       {25, "delete", "group_id=worker_groups.id:CASCADE deployment_id=candidates.job_id", "group_id IN (SELECT id FROM worker_groups WHERE environment_id=?1)"},
		"schedulers":            {25, "delete", "environment_id=environments.id", env},
	}
	if version >= 18 {
		rules["environments"] = retirementRule{18, "delete", "id=sites.id application_id=sites.id baseline_id=clone_baselines.job_id", "id=?1"}
	}
	if version >= 23 {
		rules["jobs"] = retirementRule{23, "keep", "request_id=request_journal.id", "target=?1"}
	}
	if version >= 25 {
		delete(rules, "processes")
	}
	for name, rule := range rules {
		if rule.since > version {
			delete(rules, name)
		}
	}
	return rules
}

func retirementSchema(ctx context.Context, r inspect.Reader, version int) ([]string, error) {
	if version < 1 || version > NewestVersion {
		return nil, fmt.Errorf("unsupported inventory schema %d", version)
	}
	if version >= PurgeSchemaVersion {
		if err := checkPurgeLayout(ctx, r, version); err != nil {
			return nil, err
		}
	}
	rules := retirementRules(version)
	policies := make(map[string]inspect.Rule, len(rules))
	for name, rule := range rules {
		policies[name] = inspect.Rule{Disposition: rule.action, Edges: rule.edges}
	}
	tables, err := inspect.Relationships(ctx, r, policies)
	if err != nil {
		return nil, err
	}
	if len(tables) != len(rules) {
		return nil, errors.New("incomplete retirement schema")
	}
	if version >= 25 {
		var view bool
		if err = r.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='processes' AND type='view')`).Scan(&view); err != nil || !view {
			return nil, errors.New("missing processes view")
		}
	}
	var broken bool
	if err = r.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil || broken {
		return nil, errors.New("inventory foreign key check failed")
	}
	if err = CheckVisitors(ctx, r, version); err != nil {
		return nil, err
	}
	return tables, nil
}
