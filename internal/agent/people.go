// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

// people names everybody who has an account, and everybody who had one. The ID of
// somebody from before a restored queue has no name.
type people map[string]management.PersonRef

func readPeople(ctx context.Context, q querier) (people, error) {
	rows, err := q.QueryContext(ctx, `SELECT id,coalesce(nullif(name,''),email),0 FROM accounts
 UNION ALL SELECT id,name,1 FROM former_accounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := people{}
	for rows.Next() {
		var p management.PersonRef
		if err = rows.Scan(&p.ID, &p.Name, &p.Removed); err != nil {
			return nil, err
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}

func (s *store) people(ctx context.Context) (people, error) { return readPeople(ctx, s.db) }

// ref is the person behind the actor of an entry, or nil for the terminal, CI and
// Keelstead itself.
func (p people) ref(actor string) *management.PersonRef {
	if !backup.ValidID(actor) || actor == CIActor || actor == OwnActor {
		return nil
	}
	who := p[actor]
	who.ID = actor
	return &who
}

// label is the name as a line of text has it.
func (p people) label(actor string) string {
	who := p[actor]
	if who.Removed {
		return who.Name + " (removed)"
	}
	return who.Name
}

// nameReleases adds who published each version. The inventory knows only the job.
func (s *store) nameReleases(ctx context.Context, releases []*management.Release) error {
	var ids []string
	for _, r := range releases {
		if r.Request != "" {
			ids = append(ids, r.Request)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	who, err := s.people(ctx)
	if err != nil {
		return err
	}
	list, _ := json.Marshal(ids)
	rows, err := s.db.QueryContext(ctx, "SELECT id,actor FROM requests WHERE id IN (SELECT value FROM json_each(?))", string(list))
	if err != nil {
		return err
	}
	defer rows.Close()
	actors := map[string]string{}
	for rows.Next() {
		var id, actor string
		if err = rows.Scan(&id, &actor); err != nil {
			return err
		}
		actors[id] = actor
	}
	for _, r := range releases {
		switch actor := actors[r.Request]; actor {
		case localActor:
			r.Source = "terminal"
		case OwnActor:
			r.Source = "keelstead"
		default:
			r.Person = who.ref(actor)
		}
	}
	return rows.Err()
}

func pointers[T any](items []T, of func(*T) *management.Release) []*management.Release {
	out := make([]*management.Release, len(items))
	for i := range items {
		out[i] = of(&items[i])
	}
	return out
}
