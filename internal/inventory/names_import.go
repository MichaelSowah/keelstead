// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// ErrNamesSchema refuses to lose the names or certificates of a backup.
var ErrNamesSchema = errors.New("this backup has further names or certificates; run keelstead inventory upgrade --to=32 first")

// nameRecords are the further names and imported certificates in a backup.
type nameRecords struct {
	Names []struct {
		Site   string `json:"site_id"`
		Name   string
		Serves int
	} `json:"site_names"`
	Certificates []struct {
		ID, Fingerprint, State string
		Site                   string `json:"site_id"`
	}
	Used []struct {
		Site        string `json:"site_id"`
		Name        string
		Certificate string `json:"certificate_id"`
	} `json:"certificate_names"`
	Routing []struct {
		Site string `json:"site_id"`
		Code int    `json:"redirect_code"`
	} `json:"site_routing"`
	Secrets []struct {
		Site, Environment, Name string
		Version                 int `json:"key_version"`
		Nonce, Ciphertext       []byte
	}
}

// ImportNames adds the names and certificates of a backup to a restored site
// after MarkRecovered. They wait until the site has its real name again. Every
// certificate gets a new ID and is encrypted for the new site, because the old
// one can still be on this server.
func (s *Store) ImportNames(item, source site.Site, raw, oldKey, newKey []byte) error {
	var records nameRecords
	if err := json.Unmarshal(raw, &records); err != nil {
		return err
	}
	if len(records.Names)+len(records.Certificates) == 0 {
		return nil
	}
	v, err := s.schemaVersion()
	if err != nil {
		return err
	}
	if v < RoutingSchemaVersion {
		return ErrNamesSchema
	}
	if len(records.Names) > site.MaxNames {
		return errors.New("too many names in the backup")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	names := []string{source.Domain}
	for _, n := range records.Names {
		name, err := site.Domain(n.Name)
		if err != nil || name != n.Name || n.Site != source.ID || site.CheckCustomerDomain(name) != nil || slices.Contains(names, name) {
			return errors.New("foreign or invalid name in the backup")
		}
		names = append(names, name)
		if _, err = tx.Exec("INSERT INTO site_names(site_id,name,serves,enabled) VALUES(?,?,?,0)", item.ID, name, n.Serves); err != nil {
			return err
		}
	}
	for _, r := range records.Routing {
		if r.Site != source.ID {
			return errors.New("foreign routing in the backup")
		}
		if _, err = tx.Exec(`INSERT INTO site_routing(site_id,redirect_code) VALUES(?,?)
 ON CONFLICT(site_id) DO UPDATE SET redirect_code=excluded.redirect_code`, item.ID, r.Code); err != nil {
			return err
		}
	}
	var job string
	if err = tx.QueryRow("SELECT id FROM jobs WHERE target=? AND operation='site.restore'", item.ID).Scan(&job); err != nil {
		return err
	}
	for _, c := range records.Certificates {
		if c.Site != source.ID {
			return errors.New("foreign certificate in the backup")
		}
		var used []string
		for _, u := range records.Used {
			if u.Certificate != c.ID {
				continue
			}
			if u.Site != source.ID || !slices.Contains(names, u.Name) {
				return errors.New("foreign certificate in the backup")
			}
			used = append(used, u.Name)
		}
		if c.State == "retired" || len(used) == 0 {
			continue
		}
		pair, err := records.open(source, c.ID, oldKey)
		if err != nil {
			return err
		}
		id := uuid.NewString()
		if err = errors.Join(checkSaved(pair, c.Fingerprint, used), saveCertificate(tx, job, item, id, newKey, pair)); err != nil {
			pair.Clear()
			return err
		}
		pair.Clear()
		for _, name := range used {
			if _, err = tx.Exec("INSERT INTO certificate_names(site_id,name,certificate_id) VALUES(?,?,?)", item.ID, name, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (r nameRecords) open(source site.Site, id string, key []byte) (*certificate.Pair, error) {
	sc := certificateScope(source, id)
	for _, v := range r.Secrets {
		if (vault.Scope{Site: v.Site, Environment: v.Environment, Name: v.Name}) != sc {
			continue
		}
		value, err := vault.Open(key, sc, vault.Record{Version: v.Version, Nonce: v.Nonce, Ciphertext: v.Ciphertext})
		if err != nil {
			return nil, errors.New("cannot recover a certificate using the supplied source key")
		}
		defer clear(value)
		return parseSaved(value)
	}
	return nil, errors.New("missing certificate in the backup")
}

// checkSaved compares the opened certificate with its record. An expired one is
// fine here. Turning the names on again leaves it out.
func checkSaved(p *certificate.Pair, fingerprint string, names []string) error {
	if p.Fingerprint != fingerprint || slices.ContainsFunc(names, func(n string) bool { return !p.Fits(strings.ToLower(n)) }) {
		return errors.New("the saved certificate is damaged")
	}
	return nil
}
