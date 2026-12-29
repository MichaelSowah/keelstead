// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/sshkeys"
)

type ciHost interface {
	ManagementCIAccess(context.Context, string) (management.CIAccess, error)
	ManagementCIKeys(context.Context) (management.CIKeyList, error)
	ManagementCIChange(ctx context.Context, site, action string, in management.CIInput) error
}

// ciEvents are the names of the direct changes in the audit log.
var ciEvents = map[string]string{
	management.CIAddKey: "ci.key_add", management.CIDiscardKey: "ci.key_discard", management.CIStopKey: "ci.key_stop",
	management.CISetAddress: "ci.address", management.CICommandsOff: "ci.commands_off",
}

func (a *authenticator) ciHost() (ciHost, error) {
	host, ok := a.queue.host.(ciHost)
	if !ok {
		return nil, errors.New("CI access unavailable")
	}
	return host, nil
}

// ciRead reads the page of a site or the keys of all. The caller has checked
// the session and checks it again after.
func (a *authenticator) ciRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, err := a.ciHost()
	if err != nil {
		return res, err
	}
	if r.Action == management.CIKeysRead {
		var list management.CIKeyList
		list, err = host.ManagementCIKeys(ctx)
		res.CIKeys = &list
		return res, err
	}
	var page management.CIAccess
	page, err = host.ManagementCIAccess(ctx, r.Target)
	res.CIAccess = &page
	return res, err
}

// ciNow makes one change without the queue, so that a stolen key can be stopped
// while a deployment runs. The audit log gets the site and the fingerprint of the
// key, never the key.
func (a *authenticator) ciNow(ctx context.Context, r management.Request) (management.Response, error) {
	var empty management.Response
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return empty, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	in, ok := management.ParseCI(r.Action, r.Body)
	if !ok || !backup.ValidID(actor) || !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.ciHost()
	if err != nil {
		return empty, err
	}
	if err = host.ManagementCIChange(ctx, r.Target, r.Action, in); err != nil {
		res := a.deny(ctx, planError(err))
		res.Field = site.RefusedField(err)
		return res, nil
	}
	// The change is saved. What follows does not end with the request.
	fingerprint := in.ID
	if r.Action == management.CIAddKey {
		k, _ := sshkeys.Parse([]byte(in.PublicKey))
		fingerprint = k.Fingerprint
	}
	ctx = context.WithoutCancel(ctx)
	_, err = a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,?,?,?,'accepted')", actor, ciEvents[r.Action], r.Target, fingerprint)
	if err != nil && r.Action == management.CIAddKey {
		// Nobody gets a new key without an entry. Every other change is done, and
		// a full disk must not hide its answer.
		e := host.ManagementCIChange(ctx, r.Target, management.CIDiscardKey, management.CIInput{ID: fingerprint})
		return empty, errors.Join(err, e)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	page, err := host.ManagementCIAccess(ctx, r.Target)
	return management.Response{Code: management.CIAccessRead, CIAccess: &page}, err
}
