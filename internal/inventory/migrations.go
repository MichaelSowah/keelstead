// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

var migrationName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)
var ErrApplied = errors.New("migration already applied")

func fingerprint(key []byte, args []string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("keelstead/migration/v1"))
	for _, a := range args {
		mac.Write(binary.BigEndian.AppendUint64(nil, uint64(len(a))))
		mac.Write([]byte(a))
	}
	return mac.Sum(nil)
}

// Reserve the logical name and create its job atomically, before Docker runs.
// A reused name can never launch another process, even after a lost exit.
func (s *Store) BeginMigration(item site.Site, name string, c site.Candidate, config int64, key []byte, args []string, reviewed bool) (string, error) {
	image, folder := c.Image, c.Folder
	if !migrationName.MatchString(name) || len(key) == 0 || len(args) == 0 || item.Allows(image) != nil || item.Database.State != "complete" || config < item.Database.Config {
		return "", errors.New("invalid migration identity or target")
	}
	if err := commandFolder(item, folder); err != nil {
		return "", err
	}
	if err := s.Upgrade(); err != nil {
		return "", err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	fp := fingerprint(key, args)
	var digest, step, id, review string
	var rev int64
	var prev []byte
	err = tx.QueryRow(`SELECT m.job_id,m.image,m.config,m.fingerprint,j.step,COALESCE(r.step,'') FROM migrations m JOIN jobs j ON j.id=m.job_id
 LEFT JOIN jobs r ON r.operation='site.migration.review' AND r.target=j.id
 WHERE m.environment_id=? AND m.database_id=? AND m.name=?`, item.ID, item.Database.ID, name).Scan(&id, &digest, &rev, &prev, &step, &review)
	if err == nil {
		started, e := migrationFolder(tx, id)
		if e != nil {
			return "", e
		}
		if started != folder {
			return "", fmt.Errorf("migration ID already reserved in %s; it cannot run in %s", item.FolderName(started), item.FolderName(folder))
		}
		code, e := migrationFiles(tx, id)
		if e != nil {
			return "", e
		}
		if digest != image || code != c.Tree.Files || rev != config || !hmac.Equal(fp, prev) {
			return "", errors.New("migration ID already reserved with different inputs; review history")
		}
		if step == "exit-0" || review == "applied" {
			return id, ErrApplied
		}
		return "", fmt.Errorf("migration job %s has outcome %s; verify application state before a new attempt", id, step)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if !reviewed {
		var unknown bool
		err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs j LEFT JOIN migrations m ON m.job_id=j.id LEFT JOIN jobs r ON r.operation='site.migration.review' AND r.target=j.id WHERE j.target=? AND j.operation='site.migrate' AND (j.finished_at IS NULL OR (r.id IS NULL AND (m.job_id IS NULL OR j.step!='exit-0'))))`, item.ID).Scan(&unknown)
		if err != nil {
			return "", err
		}
		if unknown {
			return "", errors.New("legacy or unsuccessful migration found; verify database history before using --history-reviewed")
		}
	}
	id = uuid.NewString()
	if _, err = tx.Exec("INSERT INTO jobs(id,operation,target,step) VALUES(?,'site.migrate',?,'running')", id, item.ID); err != nil {
		return "", err
	}
	if err = s.linkJob(tx, id); err != nil {
		return "", err
	}
	if err = change(tx, `INSERT INTO migrations(job_id,environment_id,database_id,name,image,config,fingerprint)
 SELECT ?,site_id,id,?,?,?,? FROM databases WHERE site_id=? AND id=?`, id, name, image, config, fp, item.ID, item.Database.ID); err != nil {
		return "", err
	}
	if err = saveMigrationFolder(tx, item, id, folder); err != nil {
		return "", err
	}
	if err = saveMigrationFiles(tx, id, c.Tree.Files); err != nil {
		return "", err
	}
	return id, s.commitOperation(tx, id)
}

func migrationFolder(tx *sql.Tx, id string) (folder string, err error) {
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < FolderSchemaVersion {
		return "", err
	}
	err = tx.QueryRow("SELECT folder FROM migration_folders WHERE job_id=?", id).Scan(&folder)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

type Migration struct {
	Job, Name, Image, Database, Step, Started, Finished, Review string
	command                                                     string
	Config                                                      int64
	// Folder is where the command started. Omit an empty value so existing
	// promotion confirmations keep their hash.
	Folder string `json:",omitzero"`
	// Files is the code of a version from files. Its image has none.
	Files string `json:",omitzero"`
}

func (s *Store) Migrations(id string) ([]Migration, error) {
	return s.migrationsContext(context.Background(), id)
}
func (s *Store) migrationsContext(ctx context.Context, id string) ([]Migration, error) {
	v, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	query := `SELECT j.id,j.step,j.started_at,COALESCE(j.finished_at,''),'legacy','','',0,'',COALESCE(r.step,''),'','' FROM jobs j`
	folder, join := "''", ""
	if v >= FolderSchemaVersion {
		folder, join = "COALESCE(f.folder,'')", " LEFT JOIN migration_folders f ON f.job_id=j.id"
	}
	files := "''"
	if v >= FilesSchemaVersion {
		files, join = "COALESCE(t.files,'')", join+" LEFT JOIN migration_files t ON t.job_id=j.id"
	}
	if v >= 15 {
		query = `SELECT j.id,j.step,j.started_at,COALESCE(j.finished_at,''),COALESCE(m.name,'legacy'),COALESCE(m.image,''),COALESCE(m.database_id,''),COALESCE(m.config,0),hex(m.fingerprint),COALESCE(r.step,''),` + folder + `,` + files + `
 FROM jobs j LEFT JOIN migrations m ON m.job_id=j.id` + join
	}
	query += " LEFT JOIN jobs r ON r.operation='site.migration.review' AND r.target=j.id"
	rows, err := s.db.QueryContext(ctx, query+" WHERE j.target=? AND j.operation='site.migrate' ORDER BY j.rowid DESC", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []Migration
	for rows.Next() {
		var r Migration
		if err := rows.Scan(&r.Job, &r.Step, &r.Started, &r.Finished, &r.Name, &r.Image, &r.Database, &r.Config, &r.command, &r.Review, &r.Folder, &r.Files); err != nil {
			return nil, err
		}
		history = append(history, r)
	}
	return history, rows.Err()
}

// MigrationFacts exposes opaque job IDs, never migration names, images,
// command fingerprints or arguments. Count and page share the same snapshot.
func (s *Store) MigrationFacts(ctx context.Context, id string, page, size int, visit func(string, bool)) (int, error) {
	if page < 1 || page > 1000000 || (size != 25 && size != 50 && size != 100) {
		return 0, site.ErrConflict
	}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	var total int
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM jobs WHERE operation='site.migrate' AND target=?", id).Scan(&total); e != nil {
		return 0, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT j.id, j.step='exit-0' OR EXISTS(SELECT 1 FROM jobs r WHERE r.operation='site.migration.review' AND r.target=j.id AND r.step='applied')
 FROM (SELECT id,step,rowid AS seq FROM jobs WHERE operation='site.migrate' AND target=? ORDER BY rowid DESC LIMIT ? OFFSET ?) j ORDER BY j.seq DESC`, id, size, (page-1)*size)
	if e != nil {
		return 0, e
	}
	defer rows.Close()
	for rows.Next() {
		var job string
		var ok bool
		if e = rows.Scan(&job, &ok); e != nil {
			return 0, e
		}
		visit(job, ok)
	}
	return total, rows.Err()
}
