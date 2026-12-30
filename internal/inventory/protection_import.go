// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/vault"
)

// ErrProtectionSchema refuses what an older inventory cannot keep.
var ErrProtectionSchema = errors.New("site protection and SFTP accounts need inventory schema 35")

// protectionRecords are the visitors' names and SFTP accounts in a backup.
type protectionRecords struct {
	Visitors []struct {
		Site string `json:"site_id"`
		Name string
	} `json:"visitor_names"`
	Accounts []struct {
		Site        string `json:"site_id"`
		Name, Label string
		Key         string `json:"public_key"`
		Home        string
	} `json:"sftp_accounts"`
	Secrets []savedSecret
}

type savedSecret struct {
	Site, Environment, Name string
	Version                 int `json:"key_version"`
	Nonce, Ciphertext       []byte
}

func (r savedSecret) scope() vault.Scope {
	return vault.Scope{Site: r.Site, Environment: r.Environment, Name: r.Name}
}

// ImportProtection gives a restored site the visitors' names of its backup as
// they were, and its SFTP accounts turned off and without a user number. A name
// that another site of this server has is left out and returned, because the
// first site can still be here.
func (s *Store) ImportProtection(item, source site.Site, raw, oldKey, newKey []byte) (left []string, err error) {
	var records protectionRecords
	if err = json.Unmarshal(raw, &records); err != nil {
		return nil, err
	}
	if len(records.Visitors)+len(records.Accounts) == 0 {
		return nil, nil
	}
	v, err := s.schemaVersion()
	if err != nil {
		return nil, err
	}
	if v < ProtectionSchemaVersion {
		return nil, tooOld(v, ErrProtectionSchema)
	}
	if len(records.Visitors) > MaxVisitors || len(records.Accounts) > MaxSFTPAccounts {
		return nil, errors.New("too many visitors or SFTP accounts in the backup")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, r := range records.Visitors {
		if r.Site != source.ID {
			return nil, errors.New("foreign visitor in the backup")
		}
		hash, err := records.hash(source, r.Name, oldKey)
		if err != nil {
			return nil, err
		}
		err = SaveVisitor(tx, item, newKey, r.Name, hash)
		clear(hash)
		if err != nil {
			return nil, err
		}
	}
	for _, r := range records.Accounts {
		if r.Site != source.ID || !accountName.MatchString(r.Name) {
			return nil, errors.New("foreign or invalid SFTP account in the backup")
		}
		var taken bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sftp_accounts WHERE name=?)", r.Name).Scan(&taken); err != nil {
			return nil, err
		}
		if taken {
			left = append(left, r.Name)
			continue
		}
		if _, err = tx.Exec("INSERT INTO sftp_accounts(name,site_id,label,public_key,home,enabled) VALUES(?,?,?,?,?,0)", r.Name, item.ID, r.Label, r.Key, r.Home); err != nil {
			return nil, err
		}
	}
	if err = s.leaveOutSFTP(tx, item.ID, left); err != nil {
		return nil, err
	}
	return left, tx.Commit()
}

func (r protectionRecords) hash(source site.Site, name string, key []byte) ([]byte, error) {
	scope := VisitorScope(source, name)
	for _, v := range r.Secrets {
		if v.scope() != scope {
			continue
		}
		hash, err := vault.Open(key, scope, vault.Record{Version: v.Version, Nonce: v.Nonce, Ciphertext: v.Ciphertext})
		if err != nil {
			return nil, errors.New("cannot recover a visitor's password using the supplied source key")
		}
		return hash, nil
	}
	return nil, errors.New("missing password of a visitor in the backup")
}
