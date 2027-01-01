// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Password failures are recorded with the throttle update. Other refusals
// never need the SQLite writer on the request path.
type bucket struct {
	minute int64
	reason string
}
type denialBuffer struct {
	mu      sync.Mutex
	counts  map[bucket]int64
	done    chan struct{}
	stopped chan error
}

func denialReason(reason string) string {
	if site.FolderCode(reason) || management.DiskRefusal(reason) || management.MessageRefusal(reason) || management.ToolRefusal(reason) || management.PanelRefusal(reason) || management.ImageResult(reason) {
		return reason
	}
	switch reason {
	case "access_exists", "token_refused", "pending_approval", "rate_limited", "github_unreachable", "no_repository", "no_php_image", "no_node_image", "packages_missing", "not_ready", "prepared_changed",
		"upload_limit", "piece_order", "wrong_size", "wrong_sum", "too_large", "disk_full", "check_limit", "check_running", "lock_missing", "helper_missing", "commit_not_on_branch":
		return reason
	case "setup_invalid", "setup_expired", "email_taken", "last_administrator", "account_incomplete":
		return reason
	case "credential_refused", "credential_exists", "backup_list_full":
		return reason
	case "draft_changed", "route_failed", "rule_health", "rule_overlap", "rule_loop", "not_connected", "https_required", "page_outdated", "routing_too_large", "import_too_large", "names_required", "password_missing", "cloudflare_current", "command_missing", "logs_slow", "export_incomplete", "export_too_large":
		return reason
	// Nothing sends these two since v0.4.7. The dashboard still has a text for them.
	case "two_factor_required", "credentials_stored":
		return reason
	case "two_factor_denied", "code_throttled", "two_factor_on", "two_factor_off", "code_required", "code_used", "code_wrong", "clock_wrong", "enrollment_expired", "upgrade_required", "reauth_expired", "reauth_throttled", "reauth_denied", "reauth_required", "drain_pending", "network_capacity", "definition_missing", "php_missing", "artisan_missing", "image_not_found", "image_private", "wrong_platform", "registry_unreachable", "dns_missing", "dns_unavailable", "setup_upgrade", "database_upgrade", "engine_missing", "mysql_driver_missing", "database_limit", "user_limit", "name_taken", "name_reserved", "setup_pending", "migration_target", "address_expired", "database_incomplete", "user_incomplete", "image_unverified", "managed_setting", "setting_conflict", "link_unavailable", "too_many_variables", "draft_expired", "port_reserved", "port_range_overlap", "stage_attached", "schedule_active", "candidate_pending", "removal_pending", "change_pending", "database_exists", "stage_candidate_pending", "production_candidate_pending", "site_stopped", "settings_pending", "production_changed", "deployment_required",
		"ledger_pending", "same_release", "checks_failed", "capacity", "repository_locked", "review_hold", "action_limit", "domain_taken", "dispatch_paused", "dispatch_blocked", "stale_plan", "origin", "csrf", "session", "login", "forbidden", "throttled", "invalid", "unavailable", "anonymous", "busy", "not_found", "backup_limit", "conflict", "stale_revision", "insufficient_storage",
		"needs_32", "commands_unapproved", "migration_untested", "migration_needs_deployment", "job_running", "cron_unapproved", "cron_limit", "not_online", "not_running", "domain_limit", "certificate_waiting", "key_mismatch", "not_covered", "expired", "chain_broken", "key_protected", "covers_other_site", "still_listed":
		return reason
	default:
		return "invalid"
	}
}
func (b *denialBuffer) merge(k bucket, n int64) {
	if b.counts == nil {
		b.counts = make(map[bucket]int64)
	}
	if len(b.counts) < 1440*20 || b.counts[k] != 0 {
		b.counts[k] += n
	}
}
func (b *denialBuffer) add(reason string) { b.addAt(reason, time.Now()) }
func (b *denialBuffer) addAt(reason string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.merge(bucket{now.Unix() / 60, denialReason(reason)}, 1)
}
func (b *denialBuffer) flush(db *sql.DB) error {
	b.mu.Lock()
	counts := b.counts
	b.counts = nil
	b.mu.Unlock()
	if len(counts) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		for k, n := range counts {
			_, err = tx.ExecContext(ctx, `INSERT INTO denials VALUES(?,?,?) ON CONFLICT(minute,reason) DO UPDATE SET total=total+excluded.total`, k.minute, k.reason, n)
			if err != nil {
				break
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		b.mu.Lock()
		cutoff := time.Now().Unix()/60 - 1440
		for k, n := range counts {
			if k.minute > cutoff {
				b.merge(k, n)
			}
		}
		b.mu.Unlock()
	}
	return err
}

func (b *denialBuffer) start(db *sql.DB) {
	b.done = make(chan struct{})
	b.stopped = make(chan error, 1)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				_ = b.flush(db)
			case <-b.done:
				b.stopped <- b.flush(db)
				return
			}
		}
	}()
}
func (b *denialBuffer) stop() error { close(b.done); return <-b.stopped }
