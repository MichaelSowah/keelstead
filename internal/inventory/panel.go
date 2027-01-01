// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
)

// Panel is the public address of the dashboard with what protects it beside the
// sign-in. Username is empty without basic authentication, and no networks means
// every network. The hash of the password is sealed at PanelScope.
type Panel struct {
	Domain   string
	Username string
	Networks []string
}

var (
	PanelUpgrade = errors.New("a public address for the dashboard needs inventory 40")
	ErrPanelOn   = errors.New("the dashboard has a public address already")
)

// Panel has no domain while only the tunnel leads to the dashboard.
func (s *Store) Panel(ctx context.Context) (p Panel, err error) {
	err = s.serverTable(ctx, "SELECT domain,username,networks FROM panel_address", func(r *sql.Rows) error {
		var networks []byte
		if err := r.Scan(&p.Domain, &p.Username, &networks); err != nil {
			return err
		}
		return json.Unmarshal(networks, &p.Networks)
	})
	return
}

func (s *Store) changePanel(ctx context.Context, run func(*sql.Tx) error) error {
	err := s.changeServerTable(ctx, run)
	if errors.Is(err, AlertsUpgrade) {
		return s.TooOld(PanelUpgrade)
	}
	return err
}

// OpenPanel keeps a name for the dashboard. From then on no site gets it.
func (s *Store) OpenPanel(ctx context.Context, domain string) error {
	return s.changePanel(ctx, func(tx *sql.Tx) error {
		taken, err := domainTaken(tx, domain, "")
		if err == nil && !taken {
			taken, err = panelClashes(tx, domain)
		}
		if err != nil {
			return err
		}
		if taken {
			return site.ErrConflict
		}
		done, err := tx.Exec(`INSERT INTO panel_address(singleton,domain) VALUES(1,?)
 ON CONFLICT(singleton) DO UPDATE SET domain=excluded.domain,changed_at=CURRENT_TIMESTAMP WHERE domain=''`, domain)
		if err != nil {
			return err
		}
		if n, err := done.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrPanelOn, err)
		}
		return nil
	})
}

// panelClashes looks for a private site that is going online under this name,
// and for names of sites where the previews of the dashboard would be.
func panelClashes(tx *sql.Tx, domain string) (clash bool, err error) {
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM address_changes a JOIN jobs j ON j.id=a.job_id
 WHERE a.domain=? AND j.finished_at IS NULL)`, domain).Scan(&clash); err != nil || clash {
		return clash, err
	}
	rows, err := tx.Query(`SELECT domain FROM sites UNION SELECT name FROM site_names
 UNION SELECT n.value FROM certificates c,json_each(c.covers) n WHERE c.state='active'
 UNION SELECT n.value FROM route_edits e,json_each(e.names) n WHERE e.finished=0`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return false, err
		}
		clash = clash || previewBelow(name, domain)
	}
	return clash, rows.Err()
}

func previewBelow(name, domain string) bool {
	label, ok := strings.CutSuffix(strings.ToLower(name), "."+domain)
	return ok && site.GuardedHost(label+".localhost")
}

// panelTakes reports whether the dashboard has this name, or one of its previews
// could have it.
func panelTakes(q rowReader, name string) (bool, error) {
	var version int
	if err := q.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version < ServerSchemaVersion {
		return false, err
	}
	var domain string
	err := q.QueryRow("SELECT domain FROM panel_address").Scan(&domain)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && domain != "" && (strings.EqualFold(name, domain) || previewBelow(name, domain)), err
}

// SavePanel changes the protection, also before there is an address. Without a new
// hash the saved password stays, and without a name both go.
func (s *Store) SavePanel(ctx context.Context, key []byte, p Panel, hash []byte) error {
	networks, err := json.Marshal(append([]string{}, p.Networks...))
	if err != nil {
		return err
	}
	return s.changePanel(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO panel_address(singleton,username,networks) VALUES(1,?,?)
 ON CONFLICT(singleton) DO UPDATE SET username=excluded.username,networks=excluded.networks,changed_at=CURRENT_TIMESTAMP`, p.Username, string(networks)); err != nil {
			return err
		}
		at := PanelScope()
		if p.Username == "" {
			_, err := tx.Exec("DELETE FROM secrets WHERE site=? AND environment=? AND name=?", at.Site, at.Environment, at.Name)
			return err
		}
		if len(hash) > 0 {
			r, err := seal(tx, key, at, hash)
			if err != nil {
				return err
			}
			return put(tx, at, r)
		}
		var saved bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM secrets WHERE site=? AND environment=? AND name=?)", at.Site, at.Environment, at.Name).Scan(&saved); err != nil {
			return err
		}
		if !saved {
			return errors.New("basic authentication needs a password")
		}
		return nil
	})
}

// ClosePanel frees the name. The protection stays for the next time.
func (s *Store) ClosePanel(ctx context.Context) error {
	return s.changePanel(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE panel_address SET domain='',changed_at=CURRENT_TIMESTAMP WHERE domain<>''")
		return err
	})
}
