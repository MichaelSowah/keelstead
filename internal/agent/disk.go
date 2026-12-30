// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
)

type diskHost interface {
	ManagementDisk(ctx context.Context, site, verb string, in management.DiskInput) (management.DiskAnswer, error)
	ManagementDiskPiece(ctx context.Context, site, task string, number int64, data []byte) (management.DiskAnswer, error)
}

// diskNow works with the files of a site. It does not wait in the queue: files
// are the daily work of the site and of its operator at the same time.
func (a *authenticator) diskNow(ctx context.Context, r management.Request) (res management.Response, err error) {
	actor, _, err := a.authenticated(ctx, digest(r.Session), true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	piece := r.View == management.DiskPiece
	if !backup.ValidID(actor) || !backup.ValidID(r.Target) || r.Key != "" || len(r.Password) != 0 || len(r.Body) == 0 || len(r.Body) > management.PieceSize || piece != (r.Revision != nil) || piece != (r.Cursor != "") {
		return a.deny(ctx, "invalid"), nil
	}
	host, ok := a.queue.host.(diskHost)
	if !ok {
		return res, errors.New("files unavailable")
	}
	var out management.DiskAnswer
	if piece {
		if !backup.ValidID(r.Cursor) {
			return a.deny(ctx, "invalid"), nil
		}
		out, err = host.ManagementDiskPiece(ctx, r.Target, r.Cursor, *r.Revision, r.Body)
	} else {
		in, valid := management.ParseDisk(r.View, r.Body)
		if !valid {
			return a.deny(ctx, "invalid"), nil
		}
		out, err = host.ManagementDisk(ctx, r.Target, r.View, in)
	}
	if err != nil {
		return a.refusedFiles(ctx, err), nil
	}
	if out.Event != "" {
		// The action is done. A full disk must not hide its answer.
		_, _ = a.s.db.ExecContext(context.WithoutCancel(ctx), "INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,'accepted')", actor, out.Event, r.Target)
	}
	res.Code = management.Disk
	if out.Value == nil {
		data := append([]byte{}, out.Data...) // Never nil, also at the end of a file.
		res.DiskData = &data
		return res, nil
	}
	res.Disk, err = json.Marshal(out.Value)
	return res, err
}
