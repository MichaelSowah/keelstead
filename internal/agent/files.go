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
)

// filesHost gets files ready for a site.
type filesHost interface {
	UploadBegin(context.Context, management.UploadInput) (management.Upload, error)
	UploadPiece(ctx context.Context, id string, number int64, data []byte) (management.Upload, error)
	UploadFinish(context.Context, string, management.UploadInput) (management.Upload, error)
	UploadCancel(context.Context, string) error
	Upload(context.Context, string) (management.Upload, error)
	ManagementCheckBegin(ctx context.Context, site string, in management.CheckInput) (management.FileCheck, error)
	ManagementCheckStop(context.Context, string) (management.FileCheck, error)
	ManagementCheck(context.Context, string) (management.FileCheck, error)
	ManagementCommits(ctx context.Context, site string, now bool) (management.CommitList, error)
	ManagementPHPInstall(ctx context.Context, version string) (management.PHPImage, error)
	ManagementFiles(context.Context, string) (management.SiteFiles, error)
	ManagementAccess(context.Context) (management.AccessList, error)
	ManagementWordPress(ctx context.Context, site string) (management.WordPressState, error)
	ManagementWordPressLook(ctx context.Context, site string) (management.WordPressState, error)
	ManagementPackages(ctx context.Context, site string, in management.PackageSearch) (management.WordPressPackages, error)
}

func (a *authenticator) filesHost() (filesHost, error) {
	host, ok := a.queue.host.(filesHost)
	if !ok {
		return nil, errors.New("files unavailable")
	}
	return host, nil
}

// filesRead reads an upload, a check, the files of a site or the access
// secrets. The caller has checked the session and checks it again after.
func (a *authenticator) filesRead(ctx context.Context, r management.Request) (res management.Response, err error) {
	host, err := a.filesHost()
	if err != nil {
		return res, err
	}
	switch r.Action {
	case "upload":
		var u management.Upload
		u, err = host.Upload(ctx, r.Target)
		res.Upload = &u
	case "check":
		var c management.FileCheck
		c, err = host.ManagementCheck(ctx, r.Target)
		res.Check = &c
	case "files":
		var f management.SiteFiles
		f, err = host.ManagementFiles(ctx, r.Target)
		res.Files = &f
	case management.WordPressRead:
		var w management.WordPressState
		w, err = host.ManagementWordPress(ctx, r.Target)
		res.WordPress = &w
	case "access":
		var list management.AccessList
		list, err = host.ManagementAccess(ctx)
		res.Access = &list
	}
	return res, err
}

// refusedFiles answers with the reason and its details.
func (a *authenticator) refusedFiles(ctx context.Context, err error) management.Response {
	res := a.deny(ctx, planError(err))
	if errors.As(err, &res.Refusal) && res.Refusal.Until != "" {
		if until, e := time.Parse(time.RFC3339, res.Refusal.Until); e == nil {
			res.Retry = max(1, int(until.Sub(a.now())/time.Second))
		}
	}
	if res.Code == "busy" {
		res.Retry = 1
	}
	return res
}

// filesNow sends files, checks them or looks for commits. It does not wait in
// the queue, because nothing that is online changes.
func (a *authenticator) filesNow(ctx context.Context, r management.Request) (res management.Response, err error) {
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
	begin := r.Action == management.UploadBegin || r.Action == management.PHPInstall || r.Action == management.CheckBegin && r.Target == ""
	if !backup.ValidID(actor) || begin != (r.Target == "") || !begin && !backup.ValidID(r.Target) || r.Key != "" || r.Cursor != "" || len(r.Password) != 0 || (r.Action == management.UploadPiece) != (r.Revision != nil) {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.filesHost()
	if err != nil {
		return res, err
	}
	event, target := "", r.Target
	switch r.Action {
	case management.UploadBegin, management.UploadFinish:
		in, ok := management.ParseUpload(r.Action, r.Body)
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		var u management.Upload
		if r.Action == management.UploadBegin {
			event = "files.upload"
			u, err = host.UploadBegin(ctx, in)
			target = u.ID
		} else {
			u, err = host.UploadFinish(ctx, r.Target, in)
		}
		res.Upload = &u
	case management.UploadPiece:
		if len(r.Body) == 0 || len(r.Body) > management.PieceSize {
			return a.deny(ctx, "invalid"), nil
		}
		var u management.Upload
		u, err = host.UploadPiece(ctx, r.Target, *r.Revision, r.Body)
		res.Upload = &u
	case management.UploadCancel:
		if !management.EmptyBody(r.Body) {
			return a.deny(ctx, "invalid"), nil
		}
		event = "files.cancel"
		err = host.UploadCancel(ctx, r.Target)
	case management.CheckBegin:
		in, _, ok := management.ParseCheck(r.Body, r.Target != "")
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		event = "files.check"
		var c management.FileCheck
		c, err = host.ManagementCheckBegin(ctx, r.Target, in)
		if res.Check = &c; target == "" {
			target = c.ID
		}
	case management.CheckStop:
		if !management.EmptyBody(r.Body) {
			return a.deny(ctx, "invalid"), nil
		}
		event = "files.stop"
		var c management.FileCheck
		c, err = host.ManagementCheckStop(ctx, r.Target)
		res.Check = &c
	case management.CommitsLookup:
		now, ok := management.ParseCommits(r.Body)
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		defer a.lookups.Add(-1)
		if a.lookups.Add(1) > 2 {
			res = a.deny(ctx, "busy")
			res.Retry = 1
			return res, nil
		}
		var list management.CommitList
		list, err = host.ManagementCommits(ctx, r.Target, now)
		res.Commits = &list
	case management.WordPressLook:
		if !management.EmptyBody(r.Body) {
			return a.deny(ctx, "invalid"), nil
		}
		var w management.WordPressState
		w, err = host.ManagementWordPressLook(ctx, r.Target)
		res.WordPress = &w
	case management.WordPressSearch:
		in, ok := management.ParsePackageSearch(r.Body)
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		defer a.lookups.Add(-1)
		if a.lookups.Add(1) > 2 {
			res = a.deny(ctx, "busy")
			res.Retry = 1
			return res, nil
		}
		var list management.WordPressPackages
		list, err = host.ManagementPackages(ctx, r.Target, in)
		res.Packages = &list
	case management.PHPInstall:
		version, ok := management.ParsePHPInstall(r.Body)
		if !ok {
			return a.deny(ctx, "invalid"), nil
		}
		event, target = "files.php", version
		var p management.PHPImage
		p, err = host.ManagementPHPInstall(ctx, version)
		res.PHP = &p
	default:
		return a.deny(ctx, "invalid"), nil
	}
	if err != nil {
		return a.refusedFiles(ctx, err), nil
	}
	if event != "" {
		// The action is done. A full disk must not hide its answer.
		_, _ = a.s.db.ExecContext(context.WithoutCancel(ctx), "INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,'accepted')", actor, event, target)
	}
	res.Code = r.Action
	return res, nil
}
