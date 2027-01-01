// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/destination"
	"github.com/keelstead/keelstead/internal/management"
)

// A test sends a small file and reads it back. A slow provider gets this long.
const trialLimit = 2 * time.Minute

// StorageHost has the destinations, the space of each site and the details of the
// server.
type StorageHost interface {
	ManagementDestinations(context.Context) (management.DestinationList, error)
	ManagementDestinationKey(ctx context.Context, server string, port int) (string, error)
	// ManagementDestinationCheck finds what is wrong with a form without asking
	// the destination.
	ManagementDestinationCheck(context.Context, management.DestinationInput) error
	// ManagementDestinationSave asks allow once more right before it saves.
	ManagementDestinationSave(ctx context.Context, in management.DestinationInput, step func(string), allow func() error) (left bool, err error)
	ManagementDestinationTest(ctx context.Context, id string, step func(string)) (left bool, err error)
	ManagementDestinationRemove(ctx context.Context, id string) error
	ManagementDiskLimits(context.Context) (management.SiteDisks, error)
	ManagementSetDiskLimit(ctx context.Context, site string, bytes int64) error
	ManagementSaveServerDetails(ctx context.Context, display, region, timeZone string) error
}

// trials has the one test of a destination that runs, or how the last one ended.
// It takes longer than a request may, so the page asks for it again and again.
type trials struct {
	sync.Mutex
	owner string
	task  *management.DestinationTask
}

func (t *trials) begin(owner string) (management.DestinationTask, bool) {
	t.Lock()
	defer t.Unlock()
	if t.task != nil && t.task.State == management.TaskRunning {
		return management.DestinationTask{}, false
	}
	t.owner, t.task = owner, &management.DestinationTask{ID: uuid.NewString(), State: management.TaskRunning}
	return *t.task, true
}

func (t *trials) change(f func(*management.DestinationTask)) {
	t.Lock()
	defer t.Unlock()
	f(t.task)
}

// of is the test of this person. Nobody else sees it.
func (t *trials) of(owner string) *management.DestinationTask {
	t.Lock()
	defer t.Unlock()
	if t.task == nil || t.owner != owner {
		return nil
	}
	copied := *t.task
	return &copied
}

func (a *authenticator) storageHost() (StorageHost, error) {
	host, ok := a.queue.host.(StorageHost)
	if !ok {
		return nil, errors.New("destinations unavailable")
	}
	return host, nil
}

// storageRead is for the pages Destinations and Disk usage. The caller has checked
// the session and checks it again after.
func (a *authenticator) storageRead(ctx context.Context, actor string, r management.Request) (res management.Response, err error) {
	host, err := a.storageHost()
	if err != nil {
		return res, err
	}
	if r.Action == management.DiskLimitsRead {
		disks, err := host.ManagementDiskLimits(ctx)
		res.SiteDisks = &disks
		return res, err
	}
	list, err := host.ManagementDestinations(ctx)
	list.Task = a.trials.of(actor)
	res.Destinations = &list
	return res, err
}

// storageProblem is the code for the page, with the field of the form if it is
// about one.
func storageProblem(err error) (code, field string) {
	var wrong destination.Invalid
	var reason destination.Reason
	switch {
	case errors.As(err, &wrong):
		return "invalid", string(wrong)
	case errors.As(err, &reason):
		return string(reason), ""
	}
	return planError(err), ""
}

func (a *authenticator) refusedStorage(ctx context.Context, err error) management.Response {
	code, field := storageProblem(err)
	res := a.deny(ctx, code)
	res.Field, res.Problem = field, management.ProblemOf(err)
	return res
}

// storageNow changes a destination, a limit or the details of the server. None of
// it waits in the queue, because no site changes.
func (a *authenticator) storageNow(ctx context.Context, r management.Request, id string) (res management.Response, err error) {
	d := digest(r.Session)
	actor, _, err := a.authenticated(ctx, d, true)
	if errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	if !hmac.Equal([]byte(r.Proof), []byte(a.proof("session", r.Session))) {
		return a.deny(ctx, "csrf"), nil
	}
	in, ok := management.ParseStorage(r.Action, r.Body)
	if !ok || !backup.ValidID(actor) || r.Target != "" || r.Key != "" || r.Cursor != "" || r.Revision != nil || management.StoragePassword(r.Action) != (len(r.Password) != 0) {
		return a.deny(ctx, "invalid"), nil
	}
	host, err := a.storageHost()
	if err != nil {
		return res, err
	}
	if r.Action == management.DestinationSave {
		// A wrong field must not use up the code.
		if err = host.ManagementDestinationCheck(ctx, in.DestinationInput); err != nil {
			return a.refusedStorage(ctx, err), nil
		}
	}
	switch r.Action {
	case management.DestinationSave, management.DestinationRemove:
		res, err = a.login(ctx, r, id)
	case management.SetDiskLimit:
		res, err = a.codeAlone(ctx, r, actor)
	default:
		res.Code = passed
	}
	if err != nil || res.Code != passed {
		return res, err
	}
	// Checking the password takes a moment. The account may be another one since.
	allow := func(ctx context.Context) error {
		_, _, err := a.authenticated(ctx, d, false)
		return err
	}
	if err = allow(ctx); errors.Is(err, sql.ErrNoRows) {
		return a.deny(ctx, "session"), nil
	}
	if err != nil {
		return res, err
	}
	switch r.Action {
	case management.DestinationKey:
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second) // The page waits for five.
		defer cancel()
		found, err := host.ManagementDestinationKey(ctx, in.Server, in.Port)
		if err != nil {
			return a.refusedStorage(ctx, err), nil
		}
		return management.Response{Code: r.Action, Fingerprint: found}, nil
	case management.DestinationSave, management.DestinationTest:
		task, free := a.trials.begin(actor)
		if !free {
			return a.deny(ctx, "busy"), nil
		}
		// The request ends with this answer, before the test does.
		later := context.WithoutCancel(ctx)
		go a.try(later, host, r.Action, actor, in.DestinationInput, func() error { return allow(later) })
		return management.Response{Code: management.DestinationTest, Trial: &task}, nil
	case management.DestinationRemove:
		err = host.ManagementDestinationRemove(ctx, in.ID)
		if err == nil {
			a.noteStorage(ctx, actor, "destination.remove", in.ID)
		}
	case management.SetDiskLimit:
		err = host.ManagementSetDiskLimit(ctx, in.Site, in.LimitBytes())
		if err == nil {
			a.noteStorage(ctx, actor, "disk.limit", in.Site)
		}
	case management.SaveServerDetails:
		err = host.ManagementSaveServerDetails(ctx, in.Display, in.Region, in.TimeZone)
		if err == nil {
			a.noteStorage(ctx, actor, "server.details", "")
		}
	}
	if err != nil {
		return a.refusedStorage(ctx, err), nil
	}
	return management.Response{Code: "storage_saved"}, nil
}

// noteStorage comes after the change. A full disk must not hide its answer.
func (a *authenticator) noteStorage(ctx context.Context, actor, event, target string) {
	_, _ = a.s.db.ExecContext(context.WithoutCancel(ctx), "INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,'accepted')", actor, event, target)
}

// try runs after the request. It ends by itself, and only the result stays.
func (a *authenticator) try(ctx context.Context, host StorageHost, action, actor string, in management.DestinationInput, allow func() error) {
	ctx, cancel := context.WithTimeout(ctx, trialLimit)
	defer cancel()
	step := func(name string) {
		a.trials.change(func(t *management.DestinationTask) { t.Step = name })
	}
	var left bool
	var err error
	event := "destination.test"
	if action == management.DestinationTest {
		left, err = host.ManagementDestinationTest(ctx, in.ID, step)
	} else {
		if event = "destination.add"; in.ID != "" {
			event = "destination.replace"
		}
		left, err = host.ManagementDestinationSave(ctx, in, step, allow)
	}
	if err == nil {
		a.noteStorage(ctx, actor, event, in.ID)
	}
	a.trials.change(func(t *management.DestinationTask) {
		t.State, t.Left = management.TaskDone, left
		if err != nil {
			t.State, t.Left = management.TaskFailed, false
			t.Code, t.Field = storageProblem(err)
		}
	})
}

// passed is the answer of login for an action that goes on in the same request.
const passed = "passed"

// codeAlone asks for a code while two-factor login is on, and for no password. It
// is for the small changes whose form has only that field.
func (a *authenticator) codeAlone(ctx context.Context, r management.Request, actor string) (res management.Response, err error) {
	f, err := a.s.factor(ctx, a.s.db, actor)
	if err != nil || !f.on {
		return management.Response{Code: passed}, err
	}
	if len(r.Code) == 0 {
		return a.deny(ctx, "code_required"), nil
	}
	if !validCode(r.Code) {
		return a.deny(ctx, "invalid"), nil
	}
	wait, err := a.factorWait(ctx, actor, f)
	if err != nil {
		return res, err
	}
	if wait > 0 {
		res = a.deny(ctx, "code_throttled")
		res.Retry = wait
		return res, nil
	}
	tx, err := a.s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	now, last := a.now(), f.step
	verdict, blocked, err := a.checkCode(ctx, tx, f, actor, r, true, now)
	if err != nil {
		return res, err
	}
	switch verdict {
	case codeSpent, codeAhead:
		return a.spentCode(ctx, verdict, last, now), nil
	case codeFresh:
		return management.Response{Code: passed}, tx.Commit()
	}
	if err = denialAt(ctx, tx, "two_factor_denied", now); err != nil {
		return res, err
	}
	return management.Response{Code: "reauth_denied", Retry: int(blocked / 1000)}, tx.Commit()
}
