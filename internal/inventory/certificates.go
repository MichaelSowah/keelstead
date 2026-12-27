// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// certificateSecret is the scope of a certificate with its key. The names of
// variables start with env/, so this can never become one.
const certificateSecret = "certificate/"

func certificateScope(item site.Site, id string) vault.Scope {
	return vault.Scope{Site: item.ID, Environment: item.EnvironmentName, Name: certificateSecret + id}
}

// SavedCertificate is what the inventory knows about an imported certificate
// without its key.
type SavedCertificate struct {
	site.Certificate
	Issuer              string
	NotBefore, NotAfter time.Time
}

// AddCertificate saves a checked certificate with its key, encrypted, as a part
// of the change that puts it in use.
func AddCertificate(tx *sql.Tx, job string, item site.Site, id string, key []byte, p *certificate.Pair) error {
	if other, err := coversOther(tx, item, p.Covers); err != nil {
		return err
	} else if other {
		return site.ErrConflict
	}
	return saveCertificate(tx, job, item, id, key, p)
}

func saveCertificate(tx *sql.Tx, job string, item site.Site, id string, key []byte, p *certificate.Pair) error {
	covers, err := json.Marshal(p.Covers)
	if err != nil {
		return err
	}
	chain, private := p.Files()
	if len(chain) == 0 || len(private) == 0 {
		return errors.New("a certificate needs its key")
	}
	// The key first, so nobody has to look for where the chain ends.
	value := slices.Concat(private, chain)
	defer clear(value)
	sc := certificateScope(item, id)
	record, err := seal(tx, key, sc, value)
	if err != nil {
		return err
	}
	if err = put(tx, sc, record); err != nil {
		return err
	}
	return change(tx, "INSERT INTO certificates(id,site_id,job_id,fingerprint,issuer,covers,not_before,not_after,state) VALUES(?,?,?,?,?,?,?,?,'new')",
		id, item.ID, job, p.Fingerprint, p.Issuer, string(covers), p.NotBefore.Format(time.RFC3339), p.NotAfter.Format(time.RFC3339))
}

// CoversOther reports whether a certificate lists the exact name of another
// site. Nothing in Caddy could keep that name on its own certificate.
func (s *Store) CoversOther(item site.Site, covers []string) (bool, error) {
	return coversOther(s.db, item, covers)
}

func coversOther(q rowReader, item site.Site, covers []string) (bool, error) {
	own := allNames(RouteState{item.Domain, item.Route})
	for _, name := range covers {
		name = strings.TrimSuffix(strings.ToLower(name), ".")
		if strings.HasPrefix(name, "*.") || slices.Contains(own, name) {
			continue
		}
		if taken, err := domainTaken(q, name, item.ID); err != nil || taken {
			return taken, err
		}
	}
	return false, nil
}

// OpenCertificate decrypts a saved certificate with its key. The caller clears
// it.
func (s *Store) OpenCertificate(item site.Site, c site.Certificate, key []byte) (*certificate.Pair, error) {
	value, err := s.Secret(key, certificateScope(item, c.ID))
	if err != nil {
		return nil, errors.New("cannot read the saved certificate")
	}
	defer clear(value)
	p, err := parseSaved(value)
	if err != nil || p.Fingerprint != c.Fingerprint {
		p.Clear()
		return nil, errors.New("the saved certificate is damaged")
	}
	return p, nil
}

func parseSaved(value []byte) (*certificate.Pair, error) {
	end := []byte("-----END PRIVATE KEY-----\n")
	at := bytes.Index(value, end)
	if at < 0 {
		return nil, errors.New("the saved certificate is damaged")
	}
	at += len(end)
	return certificate.Saved(value[at:], value[:at])
}

// Certificates lists the imported certificates a site uses.
func (s *Store) Certificates(id string) (out []SavedCertificate, err error) {
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return nil, err
	}
	used, err := s.certificatesIn(id, "active")
	if err != nil {
		return nil, err
	}
	for _, c := range used {
		saved := SavedCertificate{Certificate: c}
		var before, after string
		if err = s.db.QueryRow("SELECT issuer,not_before,not_after FROM certificates WHERE id=?", c.ID).Scan(&saved.Issuer, &before, &after); err != nil {
			return nil, err
		}
		var e error
		saved.NotBefore, e = time.Parse(time.RFC3339, before)
		saved.NotAfter, err = time.Parse(time.RFC3339, after)
		if err = errors.Join(e, err); err != nil {
			return nil, err
		}
		out = append(out, saved)
	}
	return out, nil
}

// certificatesIn reads the certificates of a site in one state, with the names
// that use them.
func (s *Store) certificatesIn(id, state string) (out []site.Certificate, err error) {
	err = s.eachOf(`SELECT c.id,c.fingerprint,c.covers,n.name FROM certificates c JOIN certificate_names n ON n.certificate_id=c.id AND n.site_id=c.site_id
 WHERE c.site_id=? AND c.state=? ORDER BY c.id,n.name`, []any{id, state}, func(rows *sql.Rows) error {
		var c site.Certificate
		var covers, name string
		if err := rows.Scan(&c.ID, &c.Fingerprint, &covers, &name); err != nil {
			return err
		}
		if last := len(out) - 1; last >= 0 && out[last].ID == c.ID {
			out[last].Names = append(out[last].Names, name)
			return nil
		}
		c.Names = []string{name}
		out = append(out, c)
		return json.Unmarshal([]byte(covers), &out[len(out)-1].Covers)
	})
	return out, err
}

// LoadedCertificates are the IDs of all certificates that Caddy may need: the
// active ones and those of an open change.
func (s *Store) LoadedCertificates() (map[string]bool, error) {
	used := map[string]bool{}
	v, err := s.schemaVersion()
	if err != nil || v < RoutingSchemaVersion {
		return used, err
	}
	err = s.eachOf(`SELECT c.id FROM certificates c JOIN jobs j ON j.id=c.job_id
 WHERE c.state='active' OR c.state='new' AND j.finished_at IS NULL OR EXISTS(SELECT 1 FROM route_edits e,json_each(e.after,'$.route.Certificates') n
 WHERE e.finished=0 AND json_extract(n.value,'$.ID')=c.id)`, nil, func(rows *sql.Rows) error {
		var id string
		err := rows.Scan(&id)
		used[id] = true
		return err
	})
	return used, err
}

// DropRetired deletes the certificates that a change replaced, with their keys.
func DropRetired(tx *sql.Tx, id string) error {
	return dropCertificates(tx, "site_id=? AND state='retired'", id)
}

func dropCertificates(tx *sql.Tx, where, id string) error {
	in := "(SELECT id FROM certificates WHERE " + where + ")"
	for _, query := range []string{
		"DELETE FROM secrets WHERE name IN (SELECT '" + certificateSecret + "'||id FROM certificates WHERE " + where + ")",
		"DELETE FROM certificate_names WHERE certificate_id IN " + in,
		"DELETE FROM certificates WHERE id IN " + in,
	} {
		if _, err := tx.Exec(query, id); err != nil {
			return err
		}
	}
	return nil
}
