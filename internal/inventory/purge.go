// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inspect"
)

// The journal persists only typed fingerprints. A resumed plan must
// reproduce the exact suffix, including the final inventory projection.
type PurgeStep struct{ Kind, Digest string }
type PurgeState struct {
	ID, Server, Lineage, Target, Retirement, Archive string
	Waived                                           bool
	Sequence                                         int64
	Steps                                            []PurgeStep
	Next                                             int
	Started                                          bool
	Finished                                         string
	Count                                            int
	// Kept names the kept folders with data that go, or went, with the site.
	Kept      []string `json:",omitempty"`
	FromFiles bool     `json:",omitempty"`
}

// Shown names a kind of step for the owner. The journal has no kind of its own
// for the folders of a site from files.
func (p PurgeState) Shown(kind string) string {
	switch {
	case kind == "uploads" && p.FromFiles:
		return "site folders"
	case kind == "sftp_user":
		return "SFTP user"
	}
	return kind
}

func (s *Store) PurgeStatus(ctx context.Context, target string) (p PurgeState, err error) {
	if !canonicalID(target) {
		return p, errors.New("invalid retired UUID")
	}
	version, e := s.schemaVersion()
	if e != nil || version < PurgeSchemaVersion {
		return p, errors.New("requires keelstead inventory upgrade --to=27")
	}
	p.Target = target
	p.Lineage, err = s.InventoryID()
	if err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, "SELECT id FROM server").Scan(&p.Server)
	if err != nil {
		return
	}
	if ready, e := s.FilesReady(); e != nil {
		return p, e
	} else if ready {
		if p.Kept, err = s.texts(ctx, purgedFolders, target); err != nil {
			return
		}
		if err = s.db.QueryRowContext(ctx, fromFiles, target).Scan(&p.FromFiles); err != nil {
			return
		}
	}
	err = s.db.QueryRowContext(ctx, "SELECT operation_id,finished,resource_count FROM purge_completions WHERE environment_id=?", target).Scan(&p.ID, &p.Finished, &p.Count)
	if !errors.Is(err, sql.ErrNoRows) {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT i.id,i.retirement_job,coalesce(i.archive_id,''),i.waived OR EXISTS(SELECT 1 FROM purge_audit a WHERE a.operation_id=i.id AND a.waived=1),
 (SELECT max(sequence) FROM purge_audit WHERE operation_id=i.id)
 FROM purge_intents i WHERE i.environment_id=? AND i.server_id=? AND i.inventory_id=?`, target, p.Server, p.Lineage).Scan(&p.ID, &p.Retirement, &p.Archive, &p.Waived, &p.Sequence)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, "SELECT job_id FROM archived_sites WHERE site_id=?", target).Scan(&p.Retirement)
		if errors.Is(err, sql.ErrNoRows) {
			err = errors.New("no retirement or completion for that UUID")
		}
		return
	}
	if err != nil {
		return
	}
	rows, err := s.db.QueryContext(ctx, "SELECT ordinal,kind,identity_sha256,state FROM "+purgeSteps(version)+" WHERE operation_id=? ORDER BY ordinal", p.ID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var index int
		var step PurgeStep
		var state string
		if err = rows.Scan(&index, &step.Kind, &step.Digest, &state); err != nil {
			return
		}
		if index != len(p.Steps) || !sha.MatchString(step.Digest) || state != "planned" && (p.Started || p.Next != index) {
			return p, errors.New("inconsistent purge journal")
		}
		p.Steps = append(p.Steps, step)
		switch state {
		case "verified":
			p.Next++
		case "started":
			p.Started = true
		case "planned":
		default:
			return p, errors.New("unknown purge state")
		}
	}
	if err = rows.Err(); err != nil {
		return
	}
	p.Count = len(p.Steps)
	if !canonicalID(p.ID) || p.Next >= p.Count || p.Steps[p.Count-1].Kind != "inventory" {
		return p, errors.New("invalid purge journal")
	}
	return
}

func (s *Store) PendingPurge() (target string, archive string, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < PurgeSchemaVersion {
		return
	}
	err = s.db.QueryRow("SELECT environment_id,coalesce(archive_id,'') FROM purge_intents WHERE id IN ("+outstandingPurge+")").Scan(&target, &archive)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func (s *Store) PurgeProof(ctx context.Context, key []byte, id, archive string) (p CoverageProof, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT server_id,inventory_id,archive_id,environment_id,retirement_job,completed,key_version,archive_size,archive_sha256,coverage_sha256,fingerprint
 FROM purge_coverage WHERE archive_id=? AND environment_id=? AND inventory_id=(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)`, archive, id).Scan(
		&p.Server, &p.Inventory, &p.Archive, &p.Environment, &p.Retirement, &p.Completed, &p.KeyVersion, &p.Size, &p.Ciphertext, &p.Coverage, &p.Fingerprint)
	if err != nil {
		return p, errors.New("no matching coverage proof for this retirement")
	}
	return p, s.VerifyCoverage(ctx, key, p)
}

// purgedFolderOp is the finished job that names a kept folder which went with
// its site. The records of a removal have no room for names, and jobs stay.
const purgedFolderOp = "site.purge-folder"

const purgedFolders = "SELECT path FROM site_folders WHERE site_id=?1 AND kept=1 AND made_at IS NOT NULL UNION SELECT step FROM jobs WHERE target=?1 AND operation='" + purgedFolderOp + "' ORDER BY 1"

// nameFolders records them with the decision to remove the site.
func nameFolders(tx *sql.Tx, id string) error {
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < FilesSchemaVersion {
		return err
	}
	rows, err := tx.Query(keptWithData, id)
	if err != nil {
		return err
	}
	list, err := scanFolders(rows)
	rows.Close()
	for _, f := range list {
		if err == nil {
			_, err = tx.Exec(`INSERT INTO jobs(id,operation,target,step,finished_at) SELECT ?1,?2,?3,?4,CURRENT_TIMESTAMP
 WHERE NOT EXISTS(SELECT 1 FROM jobs WHERE operation=?2 AND target=?3 AND step=?4)`, uuid.NewString(), purgedFolderOp, id, f.Path)
		}
	}
	return err
}

func (s *Store) PurgeDigest(ctx context.Context, id string) (string, error) {
	return payloadDigest(ctx, inspect.Queries(s.db), id)
}

// Include the exact typed values and row boundaries, even for encrypted
// settings. No values leave this process.
func payloadDigest(ctx context.Context, q inspect.Reader, id string) (string, error) {
	version, err := purgeVersion(ctx, q)
	if err != nil {
		return "", err
	}
	rules := retirementRules(version)
	tables, err := retirementSchema(ctx, q, version)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, name := range tables {
		rule := rules[name]
		if rule.action != "delete" {
			continue
		}
		if err = enc.Encode(name); err != nil {
			return "", err
		}
		rows, e := q.QueryContext(ctx, "SELECT * FROM "+name+" WHERE "+rule.selection+" ORDER BY rowid", id)
		if e != nil {
			return "", e
		}
		cols, e := rows.Columns()
		if e != nil {
			rows.Close()
			return "", e
		}
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		for rows.Next() {
			if e = rows.Scan(ptr...); e == nil {
				e = enc.Encode(vals)
			}
			if e != nil {
				rows.Close()
				return "", e
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return "", e
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (p PurgeState) record() purgeRecord {
	return purgeRecord{p.ID, p.Server, p.Lineage, p.Target, p.Archive, p.Waived}
}
func (p *PurgeState) current(tx *sql.Tx) error {
	var ok bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM purge_intents i WHERE i.id=? AND i.environment_id=? AND i.server_id=(SELECT id FROM server)
 AND i.inventory_id=(SELECT id FROM jobs WHERE operation IN ('init','host.restore') ORDER BY rowid DESC LIMIT 1)
 AND i.retirement_job=? AND (SELECT max(sequence) FROM purge_audit WHERE operation_id=i.id)=?
 AND NOT EXISTS(SELECT 1 FROM purge_completions WHERE operation_id=i.id))`, p.ID, p.Target, p.Retirement, p.Sequence).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("purge changed, repeat preview")
	}
	return nil
}
func (p *PurgeState) commit(tx *sql.Tx) error {
	var seq int64
	if err := tx.QueryRow("SELECT max(sequence) FROM purge_audit WHERE operation_id=?", p.ID).Scan(&seq); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	p.Sequence = seq
	return nil
}

// StartPurge records the decision or consumes a fresh resume approval by
// advancing the audit sequence. No external action precedes this commit.
func (s *Store) StartPurge(ctx context.Context, p *PurgeState, plan string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.validate(ctx, tx); err != nil {
		return err
	}
	// Exercise the actual deletion order with FKs enabled before admitting
	// any external work. A failure rolls back the entire transaction.
	if _, err = tx.ExecContext(ctx, "SAVEPOINT payload_check"); err != nil {
		return err
	}
	if err = retirePayload(ctx, tx, p.Target); err != nil {
		return fmt.Errorf("purge inventory preflight: %w", err)
	}
	if _, err = tx.ExecContext(ctx, "ROLLBACK TO payload_check; RELEASE payload_check"); err != nil {
		return err
	}
	if p.Sequence == 0 {
		if !p.Waived {
			var database bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM databases WHERE site_id=?)", p.Target).Scan(&database); err != nil {
				return err
			}
			if database {
				return errors.New("database-backed target requires explicit waiver")
			}
		}
		var steps []resourceRecord
		for _, a := range p.Steps {
			steps = append(steps, resourceRecord{a.Kind, a.Digest})
		}
		if _, err = recordIntent(tx, p.ID, p.Target, p.Retirement, plan, p.Archive, p.Waived, steps); err != nil {
			return err
		}
		if err = nameFolders(tx, p.Target); err != nil {
			return err
		}
	} else {
		if err = p.current(tx); err != nil {
			return err
		}
		if err = p.record().event(tx, "intent", "recorded", nil); err != nil {
			return err
		}
	}
	return p.commit(tx)
}

// CheckBlockers allows only the reservation of the current resume.
func (p PurgeState) CheckBlockers(blockers []string) error {
	for _, b := range blockers {
		if p.Sequence == 0 || b != "pending purge record "+p.ID {
			return errors.New(b)
		}
	}
	return nil
}

func (p PurgeState) validate(ctx context.Context, tx *sql.Tx) error {
	q := inspect.Queries(tx)
	host, err := recordHost(tx)
	if err != nil {
		return err
	}
	if host.server != p.Server || host.lineage != p.Lineage || len(p.Steps) == 0 {
		return errors.New("foreign or empty purge")
	}
	version, err := purgeVersion(ctx, q)
	if err != nil {
		return err
	}
	rows, err := retiredRows(ctx, q, version, p.Target)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Job != p.Retirement {
		return errors.New("retirement changed")
	}
	x := RetirementPreview{RetiredSite: rows[0], Schema: version}
	if err = x.dependencies(ctx, q); err != nil {
		return err
	}
	if err = p.CheckBlockers(x.Blockers); err != nil {
		return err
	}
	digest, err := payloadDigest(ctx, q, p.Target)
	if err != nil {
		return err
	}
	if p.Steps[len(p.Steps)-1] != (PurgeStep{"inventory", digest}) {
		return errors.New("target payload changed")
	}
	return nil
}

// An external step has a durable start and an independently verified end.
// The final SQL effect, audit and completion share the same transaction.
func (s *Store) PurgeProgress(ctx context.Context, p *PurgeState, phase string) error {
	return s.progressPurge(ctx, p, phase, 0, PurgeStep{})
}

// Seal the cleanup resource with the newly created holding directory's
// identity in the same transaction as the successful move.
func (s *Store) VerifyPurgeMove(ctx context.Context, p *PurgeState, ordinal int, sealed PurgeStep) error {
	if ordinal <= p.Next || ordinal >= len(p.Steps) || !sha.MatchString(sealed.Digest) || !slices.Contains([]string{"uploads", "static", "trash"}, sealed.Kind) || p.Steps[p.Next].Kind != sealed.Kind {
		return errors.New("invalid holding directory checkpoint")
	}
	if e := s.progressPurge(ctx, p, "verified", ordinal, sealed); e != nil {
		return e
	}
	p.Steps[ordinal] = sealed
	return nil
}
func (s *Store) progressPurge(ctx context.Context, p *PurgeState, phase string, ordinal int, sealed PurgeStep) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.current(tx); err != nil {
		return err
	}
	r := p.record()
	if phase == "blocked" {
		if err = r.event(tx, "blocked", "external", &p.Next); err != nil {
			return err
		}
		return p.commit(tx)
	}
	if p.Next >= len(p.Steps) {
		return errors.New("invalid purge ordinal")
	}
	step := p.Steps[p.Next]
	if step.Kind == "inventory" && phase == "verified" {
		if p.Next != len(p.Steps)-1 {
			return errors.New("inventory must be last")
		}
		if err = p.validate(ctx, tx); err != nil {
			return err
		}
		if err = retirePayload(ctx, tx, p.Target); err != nil {
			return err
		}
	}
	if err = change(tx, "UPDATE "+purgeTable(step.Kind)+" SET state=state WHERE operation_id=? AND ordinal=? AND kind=? AND identity_sha256=?", p.ID, p.Next, step.Kind, step.Digest); err != nil {
		return err
	}
	if ordinal != 0 {
		if err = change(tx, "UPDATE "+purgeTable(sealed.Kind)+" SET identity_sha256=? WHERE operation_id=? AND ordinal=? AND kind=? AND identity_sha256=? AND state='planned'", sealed.Digest, p.ID, ordinal, sealed.Kind, p.Steps[ordinal].Digest); err != nil {
			return err
		}
	}
	if err = r.progress(tx, p.Next, phase); err != nil {
		return err
	}
	if step.Kind == "inventory" && phase == "verified" {
		if err = r.completion(tx); err != nil {
			return err
		}
		v, err := purgeVersion(ctx, inspect.Queries(tx))
		if err != nil {
			return err
		}
		if err = dropPurgeSteps(tx, v, p.ID); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM purge_intents WHERE id=?", p.ID); err != nil {
			return err
		}
		if err = validateUpgrade(ctx, inspect.Queries(tx), v); err != nil {
			return err
		}
	}
	if err = p.commit(tx); err != nil {
		return err
	}
	p.Started = phase == "started"
	if !p.Started {
		p.Next++
	}
	return nil
}

func retirePayload(ctx context.Context, tx *sql.Tx, id string) error {
	q := inspect.Queries(tx)
	var fk int
	if err := q.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		return errors.New("foreign keys required")
	}
	var x RetirementPreview
	x.ID = id
	if err := x.resources(ctx, q); err != nil {
		return err
	}
	var baseline string
	if err := tx.QueryRow("SELECT coalesce(baseline_id,'') FROM environments WHERE id=?", id).Scan(&baseline); err != nil {
		return err
	}
	version, err := purgeVersion(ctx, q)
	if err != nil {
		return err
	}
	rules := retirementRules(version)
	order := []string{"restored_from", "site_checks", "disk_limits", "schedule_destinations", "wordpress", "release_wordpress", "image_sites", "release_image", "proxy_sites", "release_proxy", "site_news", "go_clients", "package_groups", "release_static", "removed_files", "release_start", "node_clients", "visitor_names", "sftp_accounts", "backup_schedules", "trash", "ci_files", "release_php", "ci_commands", "ci_keys", "access_uses", "file_command_runs", "file_command_sets", "site_folders", "prepared_files", "migration_files", "release_files", "file_sources", "shown_commands", "cron_pauses", "cron_jobs", "command_steps", "release_commands", "command_sets", "site_routing", "routing_versions", "certificate_names", "certificates", "route_edits", "site_names", "release_serving", "site_limits", "visible_settings", "database_accounts", "database_names", "further_databases", "planned_stages", "planned_changes", "address_changes", "private_sites", "release_details", "worker_replicas", "worker_groups", "schedulers", "suspended_processes", "migration_folders", "migrations", "databases", "promotions", "ci_requests", "release_folders", "route_artifacts", "local_images", "route_changes", "site_policies", "secrets", "settings", "origins", "restored_sites", "environments", "clone_baselines", "candidates", "releases", "archived_sites", "sites"}
	for name, rule := range rules {
		if rule.action == "delete" && !slices.Contains(order, name) {
			return fmt.Errorf("unhandled payload table %s", name)
		}
	}
	for _, name := range order {
		if _, ok := rules[name]; !ok {
			continue // Not part of this schema.
		}
		switch name {
		case "releases":
			for _, rid := range x.Releases {
				// Another site from files can have the same PHP image. Any other
				// release that two sites share was refused, see dependencies.
				if _, err := tx.Exec("DELETE FROM releases WHERE id=?1 AND NOT EXISTS(SELECT 1 FROM candidates WHERE release_id=?1) AND NOT EXISTS(SELECT 1 FROM clone_baselines WHERE release_id=?1)", rid); err != nil {
					return err
				}
			}
		case "environments":
			// A prepared, unbound baseline references its production
			// environment. A stage itself references its own baseline.
			if _, err := tx.Exec("DELETE FROM clone_baselines WHERE production_id=?", id); err != nil {
				return err
			}
			if err := change(tx, "DELETE FROM environments WHERE id=?", id); err != nil {
				return err
			}
		case "clone_baselines":
			if baseline != "" {
				if err := change(tx, "DELETE FROM clone_baselines WHERE job_id=?", baseline); err != nil {
					return err
				}
			}
		default:
			if _, err := tx.Exec("DELETE FROM "+name+" WHERE "+rules[name].selection, id); err != nil {
				return err
			}
		}
	}
	var broken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil {
		return err
	}
	if broken {
		return errors.New("purge inventory foreign_key_check failed")
	}
	return nil
}

// Do not let a deployment deduplicate against a release reserved for
// removal while the purge yields the writer between filesystem batches.
func availableForCandidate(tx *sql.Tx, id, image string) error {
	var version int
	if e := tx.QueryRow("PRAGMA user_version").Scan(&version); e != nil || version < PurgeSchemaVersion {
		return e
	}
	only := ""
	if version >= FilesSchemaVersion {
		only = " AND c." + finishedImage // A PHP image is never reserved.
	}
	var conflict bool
	if e := tx.QueryRow("SELECT EXISTS("+outstandingPurge+` AND (i.environment_id=? OR EXISTS(
 SELECT 1 FROM candidates c JOIN releases r ON r.id=c.release_id WHERE c.site_id=i.environment_id AND r.image=?`+only+")))", id, image).Scan(&conflict); e != nil {
		return e
	}
	if conflict {
		return errors.New("release reserved by pending removal")
	}
	return nil
}

// AbandonPurge deliberately does not require the original payload to
// match. A mismatch before the first start is exactly when this is useful.
func (s *Store) AbandonPurge(ctx context.Context, p PurgeState, cleanup func() error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = p.current(tx); err != nil {
		return err
	}
	q := inspect.Queries(tx)
	version, err := purgeVersion(ctx, q)
	if err != nil {
		return err
	}
	var count, untouched int
	if err = tx.QueryRowContext(ctx, "SELECT count(*),count(*) FILTER (WHERE state='planned') FROM "+purgeSteps(version)+" WHERE operation_id=?", p.ID).Scan(&count, &untouched); err != nil {
		return err
	}
	if count == 0 || count != p.Count || untouched != count {
		return errors.New("cannot abandon after any step has started")
	}
	if err = checkPurgeLayout(ctx, q, version); err != nil {
		return err
	}
	if err = p.record().event(tx, "abandoned", "recorded", nil); err != nil {
		return err
	}
	if err = dropPurgeSteps(tx, version, p.ID); err != nil {
		return err
	}
	if err = change(tx, "DELETE FROM purge_intents WHERE id=?", p.ID); err != nil {
		return err
	}
	// Removing only empty operation directories is safe to repeat if
	// SQLite rolls back. No payload or shared parent is ever removed.
	if err = cleanup(); err != nil {
		return err
	}
	return tx.Commit()
}
