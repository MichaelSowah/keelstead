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
)

type sftpHost interface {
	ManagementSFTP(ctx context.Context, site string) (management.SFTPAccess, error)
	ManagementSFTPChange(ctx context.Context, site, action string, in management.SFTPInput) error
}

// sftpEvents are the names of the direct changes in the audit log.
var sftpEvents = map[string]string{management.EditSFTP: "sftp.edit", management.StopSFTP: "sftp.off", management.RemoveSFTP: "sftp.remove"}

func (a *authenticator) sftpHost() (sftpHost, error) {
	host, ok := a.queue.host.(sftpHost)
	if !ok {
		return nil, errors.New("SFTP accounts unavailable")
	}
	return host, nil
}

// sftpRead reads the accounts of a site. The caller has checked the session and
// checks it again after.
func (a *authenticator) sftpRead(ctx context.Context, id string) (res management.Response, err error) {
	host, err := a.sftpHost()
	if err != nil {
		return res, err
	}
	page, err := host.ManagementSFTP(ctx, id)
	return management.Response{Code: management.SFTPRead, SFTP: &page}, err
}

// sftpNow makes one change without the queue, so that an account can be turned
// off while a deployment runs.
func (a *authenticator) sftpNow(ctx context.Context, r management.Request) (management.Response, error) {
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
	in, ok := management.ParseSFTP(r.Action, r.Body)
	if !ok || !backup.ValidID(actor) || !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || r.Revision != nil || len(r.Password) != 0 {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.sftpHost()
	if err != nil {
		return empty, err
	}
	// What takes a right away does not stop halfway when the page is closed.
	ctx = context.WithoutCancel(ctx)
	if err = host.ManagementSFTPChange(ctx, r.Target, r.Action, in); err != nil {
		res := a.deny(ctx, planError(err))
		res.Field = site.RefusedField(err)
		return res, nil
	}
	if _, err = a.s.db.ExecContext(ctx, "INSERT INTO audit(actor,event,target,request,outcome) VALUES(?,?,?,?,'accepted')", actor, sftpEvents[r.Action], r.Target, sftpEntry+in.Username); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return a.sftpRead(ctx, r.Target)
}
