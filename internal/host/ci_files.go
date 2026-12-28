// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

// Files from CI wait in a folder of their own beside those of the dashboard,
// incoming/ci-<id>/, with a record and the archive. Its process locks it until
// everything is over. Nobody ever waits for this lock, only looks if it is
// held, so its owner may wait for each of the others.
//
// Before the archive is complete, nothing happened. After that the inventory
// has a row for it, and the work goes on without the connection.

const (
	ciPrefix = "ci-"
	// maxSending is how many can be on their way or wait at once on the server.
	// Each key has one of them.
	maxSending = 4
)

var (
	// ciSilence is how long a sender can send nothing.
	ciSilence = 30 * time.Second
	// ciSending is how long all of it can take, so that a sender with one byte
	// every few seconds ends too.
	ciSending = 10 * time.Minute
	// ciTurn is how long complete files wait for their check.
	ciTurn = 10 * time.Minute
	// ciLook is how often Keelstead asks if the key was stopped or it is their
	// turn.
	ciLook = time.Second
	// ciAsk is how long a request asks if somebody works on an open version.
	ciAsk = time.Second
)

// CIRequest is what CI says about the files that it sends. Revision is that of
// the site, as status names it.
type CIRequest struct {
	Revision int64
	Commit   string
	Size     int64
	SHA256   string
}

func (r CIRequest) source() FileSource {
	return FileSource{Origin: "ci", Revision: r.Commit, Size: r.Size, SHA256: r.SHA256}
}

// sendingRecord is the file of a folder. Complete is zero while files arrive.
type sendingRecord struct {
	Actor    string
	Size     int64
	Complete time.Time
	// Checked says that others can have their turn.
	Checked bool `json:",omitempty"`
}

type sendingFiles struct {
	id, dir string
	rec     sendingRecord
}

// CIReceived are complete files whose folder is still locked.
type CIReceived struct {
	ID string

	m    SiteManager
	g    Grant
	in   CIRequest
	dir  string
	lock *os.File
	rec  sendingRecord
}

// takesCI returns the site if this key can send files for this revision now.
func takesCI(db *inventory.Store, g Grant, revision int64) (s site.Site, err error) {
	if err = g.allowed(db); err != nil {
		return s, err
	}
	if s, err = db.Site(g.Domain); err != nil {
		return s, err
	}
	if err = g.check(s); err != nil {
		return s, err
	}
	// The kind of site comes first: nothing else would help.
	if err = takesFiles(db, s); err != nil {
		return s, err
	}
	ready, err := db.CIReady()
	switch {
	case err != nil:
		return s, err
	case !ready, s.Active.ID == "", s.Stopped:
		return s, CINeedsOperator
	case s.Revision != revision:
		return s, CIOldRevision
	}
	return s, nil
}

// ReceiveCI takes the files of one request from its connection. Everything that
// can refuse them is asked before the first byte. The error is a CIReason, or
// inventory.CIStoppedKey.
func (m SiteManager) ReceiveCI(ctx context.Context, g Grant, in CIRequest, body io.Reader) (r *CIReceived, err error) {
	defer func() { err = ciError(ctx, err) }()
	open := false
	if err = m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
		s, e := takesCI(db, g, in.Revision)
		open = s.Candidate.Open()
		return e
	}); err != nil {
		return nil, err
	}
	if open {
		if err = m.besideVersion(ctx, g, in.Revision); err != nil {
			return nil, err
		}
	}
	if err = in.source().validate(); err != nil {
		return nil, err
	}
	if r, err = m.openSending(ctx, g, in); err != nil {
		return nil, err
	}
	watched, stop := m.watchKey(ctx, g)
	defer stop()
	if err = r.receive(watched, body); err == nil {
		err = m.atOnce(watched, func(db *inventory.Store) error {
			return db.BeginCIFiles(inventory.CIFiles{ID: r.ID, SiteID: g.SiteID, Fingerprint: g.Actor, Expected: in.Revision, Revision: in.Commit, SHA256: in.SHA256})
		})
	}
	if err != nil {
		if watched.Err() != nil {
			err = context.Cause(watched)
		}
		return nil, errors.Join(err, r.close())
	}
	return r, nil
}

// besideVersion refuses files beside an open version: busy while a process works
// on it, which then holds the lock of the server, and needs_operator if it waits
// for its owner. It can also be over by now.
func (m SiteManager) besideVersion(ctx context.Context, g Grant, revision int64) error {
	short, cancel := context.WithTimeout(ctx, ciAsk)
	defer cancel()
	err := m.updateSite(asCaller(short, ciWriter), g.Domain, false, func(db *inventory.Store, _ site.Site) error {
		s, err := takesCI(db, g, revision)
		if err == nil && s.Candidate.Open() {
			err = CINeedsOperator
		}
		return err
	})
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return CIBusy
	}
	return err
}

// openSending makes the locked folder if there is room for it.
func (m SiteManager) openSending(ctx context.Context, g Grant, in CIRequest) (*CIReceived, error) {
	l := m.host
	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done, err := l.openIncoming(short)
	if err != nil {
		return nil, busyRefusal(err)
	}
	defer done()
	all, err := l.sending()
	if err != nil {
		return nil, err
	}
	// The check makes a second copy of the archive and looks itself if there is
	// room for the unpacked files.
	need := 2 * in.Size
	for _, o := range all {
		if o.rec.Actor == g.Actor {
			return nil, CIBusy
		}
		need += 2 * o.rec.Size
		if st, e := os.Stat(filepath.Join(o.dir, sentFile)); e == nil {
			need -= min(st.Size(), o.rec.Size)
		}
	}
	if len(all) >= maxSending {
		return nil, CIBusy
	}
	if err = roomFor(ctx, l.incoming(), need); err != nil {
		return nil, err
	}
	r := &CIReceived{ID: uuid.NewString(), m: m, g: g, in: in, rec: sendingRecord{Actor: g.Actor, Size: in.Size}}
	if r.dir, err = l.makeWaiting(ciPrefix + r.ID); err != nil {
		return nil, err
	}
	if r.lock, err = lock(r.dir); err == nil {
		err = r.save()
	}
	if err != nil {
		return nil, errors.Join(err, r.close())
	}
	return r, nil
}

// sending lists what is on its way or waits, and removes what a stopped process
// left. The caller holds the lock of the folder for waiting files.
func (l layout) sending() (list []sendingFiles, err error) {
	entries, err := os.ReadDir(l.incoming())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), ciPrefix)
		if !ok || uuid.Validate(id) != nil {
			continue
		}
		s := sendingFiles{id: id, dir: filepath.Join(l.incoming(), e.Name())}
		f, e := tryLock(s.dir)
		if errors.Is(e, os.ErrNotExist) {
			continue // Its process just ended.
		}
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		if f != nil {
			err = errors.Join(err, os.RemoveAll(s.dir), f.Close())
			continue
		}
		raw, e := os.ReadFile(filepath.Join(s.dir, recordFile))
		if e == nil {
			e = json.Unmarshal(raw, &s.rec)
		}
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		err = errors.Join(err, e)
		list = append(list, s)
	}
	return list, err
}

// works reports that a process still holds these files.
func (l layout) works(id string) bool {
	f, err := tryLock(filepath.Join(l.incoming(), ciPrefix+id))
	if f != nil {
		f.Close()
	}
	return err == nil && f == nil
}

func (r *CIReceived) save() error {
	raw, err := json.Marshal(r.rec)
	if err != nil {
		return err
	}
	return publishWith(filepath.Join(r.dir, recordFile), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
}

// close removes the folder while it is still locked, so nobody sees a part.
func (r *CIReceived) close() error {
	err := os.RemoveAll(r.dir)
	if r.lock != nil {
		err = errors.Join(err, r.lock.Close())
		r.lock = nil
	}
	return err
}

func (r *CIReceived) receive(ctx context.Context, body io.Reader) error {
	f, err := os.OpenFile(filepath.Join(r.dir, sentFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := copyUnlessSilent(ctx, io.MultiWriter(f, sum), io.LimitReader(body, r.in.Size+1))
	if err != nil {
		return err
	}
	if n != r.in.Size || hex.EncodeToString(sum.Sum(nil)) != r.in.SHA256 {
		return CIArchiveRefused
	}
	if err = f.Sync(); err != nil {
		return err
	}
	r.rec.Complete = time.Now()
	return r.save()
}

// copyUnlessSilent copies until the end. A read from a connection cannot be
// stopped, so it has a goroutine of its own, which ends with the connection.
func copyUnlessSilent(ctx context.Context, w io.Writer, body io.Reader) (n int64, err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, ciSending, CIIncomplete)
	defer cancel()
	type part struct {
		data []byte
		err  error
	}
	parts, empty := make(chan part), make(chan []byte, 2)
	defer close(empty)
	for range cap(empty) {
		empty <- make([]byte, 64<<10)
	}
	go func() {
		for b := range empty {
			n, err := body.Read(b)
			select {
			case parts <- part{b[:n], err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	quiet := time.NewTimer(ciSilence)
	defer quiet.Stop()
	for {
		select {
		case <-ctx.Done():
			return n, context.Cause(ctx)
		case <-quiet.C:
			return n, CIIncomplete
		case p := <-parts:
			if len(p.data) > 0 {
				if _, err = w.Write(p.data); err != nil {
					return n, err
				}
				n += int64(len(p.data))
				quiet.Reset(ciSilence)
			}
			if p.err == io.EOF {
				return n, nil
			}
			if p.err != nil {
				return n, errors.Join(CIIncomplete, p.err)
			}
			empty <- p.data[:cap(p.data)]
		}
	}
}

// watchKey ends the context at once when somebody stops the key. A stolen key
// may not go on with what it has begun.
func (m SiteManager) watchKey(ctx context.Context, g Grant) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		for sleep(ctx, ciLook) == nil {
			err := m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error { return g.allowed(db) })
			if errors.Is(err, inventory.CIStoppedKey) {
				cancel(errors.Join(errStopped, inventory.CIStoppedKey))
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// Deploy checks the files like a ZIP and puts them online. It needs no
// connection any more. The error is a CIReason, or inventory.CIStoppedKey.
func (r *CIReceived) Deploy(ctx context.Context) (out CIResult, err error) {
	watched, stop := r.m.watchKey(ctx, r.g)
	defer stop()
	files, err := r.prepare(watched)
	if err == nil {
		out, err = r.accept(watched, files)
	}
	if err != nil && watched.Err() != nil {
		err = context.Cause(watched)
	}
	err = ciError(ctx, err)
	stop()
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// Without this row, status says interrupted once the folder is gone.
	_ = r.m.atOnce(end, func(db *inventory.Store) error { return db.EndCIFiles(r.ID, out.Job, string(ciCode(err))) })
	_ = r.close()
	return out, err
}

// prepare waits for its turn. CI has one check at a time on the whole server,
// in the order in which files were complete, and none while the dashboard uses
// both of its own.
func (r *CIReceived) prepare(ctx context.Context) (files PreparedFiles, err error) {
	turn, cancel := context.WithTimeoutCause(ctx, ciTurn, CIBusy)
	defer cancel()
	for {
		first, err := r.first(turn)
		if err != nil {
			return files, err
		}
		if first {
			if err = r.takes(ctx); err != nil {
				return files, err
			}
			body, e := os.Open(filepath.Join(r.dir, sentFile))
			if e != nil {
				return files, e
			}
			files, err = r.m.PrepareFiles(ctx, r.g.Domain, r.in.source(), body)
			body.Close()
			if code := resultCode(err); code != "check_limit" && code != "check_running" {
				r.rec.Checked = true
				_ = r.save() // Otherwise the next one waits for the end.
				return files, err
			}
		}
		if sleep(turn, ciLook) != nil {
			return files, context.Cause(turn)
		}
	}
}

// first reports that nobody waits longer.
func (r *CIReceived) first(ctx context.Context) (bool, error) {
	done, err := r.m.host.openIncoming(ctx)
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return false, err
	}
	defer done()
	all, err := r.m.host.sending()
	return !slices.ContainsFunc(all, func(o sendingFiles) bool {
		return o.id != r.ID && !o.rec.Checked && !o.rec.Complete.IsZero() && o.rec.Complete.Before(r.rec.Complete)
	}), err
}

func (r *CIReceived) takes(ctx context.Context) error {
	return r.m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		_, err := takesCI(db, r.g, r.in.Revision)
		return err
	})
}

// accept asks everything once more under the lock of the server, because the
// check held none.
func (r *CIReceived) accept(ctx context.Context, files PreparedFiles) (out CIResult, err error) {
	m := r.m
	err = m.updateSite(asCaller(ctx, ciWriter), r.g.Domain, false, func(db *inventory.Store, _ site.Site) error {
		s, err := takesCI(db, r.g, r.in.Revision)
		if err != nil {
			return err
		}
		if s.Candidate.Open() {
			return CINeedsOperator // Nobody works on it now.
		}
		if doubt, err := db.MigrationDoubt(s.ID); err != nil || doubt {
			return errors.Join(err, CINeedsOperator)
		}
		if err = m.requireServices(); err != nil {
			return errors.Join(CINeedsOperator, err)
		}
		image, err := m.phpImage(m.phpVersion(s))
		if err != nil {
			return err
		}
		folders, err := s.Active.WritableFolders()
		if err != nil {
			return err
		}
		ready, err := m.preparedFor(ctx, db, s, files.ID, image, folders)
		if err != nil {
			return err
		}
		out, err = m.putCIFilesOnline(ctx, db, s, r.g, ready, folders)
		out.Domain, out.Commit, out.SHA256 = s.Domain, r.in.Commit, r.in.SHA256
		return err
	})
	return out, err
}

// putCIFilesOnline is the last step: the prepared files become a version and go
// online like those of the dashboard. It waits for Steps D and E of v0.4.5,
// which make versions from prepared files in one place, and refuses until then.
//
// The version must get its row in ci_files in the same transaction, so that
// status names its SHA-256 after a kill, and the key is asked once more before
// the switch, as in DeployCI. A later version of the same files, after new
// settings, a restart, new variables or a promotion, must keep that SHA-256.
func (m SiteManager) putCIFilesOnline(context.Context, *inventory.Store, site.Site, Grant, inventory.Prepared, []site.Folder) (CIResult, error) {
	return CIResult{}, CINeedsOperator
}
