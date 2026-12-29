// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	uploadPrefix = "upload-"
	// maxUploads is how many ZIP files can wait on the server.
	maxUploads = 2
	// uploadIdle is when a new upload may take the place of one that nobody goes
	// on with, such as after a closed browser window.
	uploadIdle = 10 * time.Minute
	recordFile = "record.json"
	sentFile   = "archive"
)

// upload is the record beside the bytes that came. What is on the disk says how
// far it is, so a stopped agent loses at most one piece.
type upload struct {
	ID, Name string
	Size     int64
	Begun    time.Time
	// SHA256 is set once everything is there and was compared.
	SHA256 string `json:",omitempty"`
	// Checked is set by the first check that ended. The ZIP stays for another
	// one, but not in the way of a new ZIP.
	Checked bool `json:",omitempty"`

	dir  string
	sent int64
	last time.Time
}

func (l layout) zipDir(id string) (string, error) {
	if uuid.Validate(id) != nil || len(id) != 36 {
		return "", site.ErrMissing
	}
	return filepath.Join(l.incoming(), uploadPrefix+id), nil
}

func (l layout) readUpload(id string) (u upload, err error) {
	dir, err := l.zipDir(id)
	if err != nil {
		return u, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, recordFile))
	if errors.Is(err, fs.ErrNotExist) {
		return u, site.ErrMissing
	}
	if err == nil {
		err = json.Unmarshal(raw, &u)
	}
	if err != nil {
		return u, err
	}
	u.dir, u.last = dir, u.Begun
	if st, e := os.Lstat(filepath.Join(dir, sentFile)); e == nil {
		u.sent, u.last = st.Size(), st.ModTime()
	} else if !errors.Is(e, fs.ErrNotExist) {
		return u, e
	}
	if time.Since(u.Begun) >= waitingTime {
		return u, site.ErrMissing
	}
	return u, nil
}

// whole is what counts: a piece that was cut off is sent again.
func (u upload) whole() int64 {
	if u.sent >= u.Size {
		return u.Size
	}
	return u.sent / management.PieceSize * management.PieceSize
}

func (u upload) view() management.Upload {
	v := management.Upload{ID: u.ID, Name: u.Name, Size: u.Size, Sent: u.whole(), State: "sending", Piece: management.PieceSize,
		Next: (u.whole() + management.PieceSize - 1) / management.PieceSize, ExpiresAt: u.Begun.Add(waitingTime).UTC().Format(time.RFC3339)}
	if u.SHA256 != "" {
		v.State = "done"
	}
	return v
}

func (l layout) uploads() (list []upload, err error) {
	entries, err := os.ReadDir(l.incoming())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), uploadPrefix)
		if !ok {
			continue
		}
		u, bad := l.readUpload(id)
		if bad != nil {
			// Too old, or stopped before its record was complete.
			u = upload{ID: id, dir: filepath.Join(l.incoming(), e.Name())}
		}
		list = append(list, u)
	}
	return list, err
}

// UploadBegin makes room for a ZIP and reserves nothing of a site.
func (m SiteManager) UploadBegin(ctx context.Context, in management.UploadInput) (out management.Upload, err error) {
	if in.Size > maxArchive {
		return out, checkRefusal(&archive.Refusal{Code: archive.TooLarge, Reason: archive.SentBytes, Limit: maxArchive, Found: in.Size})
	}
	if err = m.filesReady(ctx); err != nil {
		return out, err
	}
	l := m.host
	done, err := l.openIncoming(ctx)
	if err != nil {
		return out, busyRefusal(err)
	}
	defer done()
	list, err := l.uploads()
	if err != nil {
		return out, err
	}
	open := 0
	var over upload // The one that makes room.
	before := func(a, b upload) bool {
		return a.Checked != b.Checked && a.Checked || a.Checked == b.Checked && a.last.Before(b.last)
	}
	for _, u := range list {
		if u.Begun.IsZero() {
			if err = os.RemoveAll(u.dir); err != nil {
				return out, err
			}
			continue
		}
		open++
		if (u.Checked || time.Since(u.last) >= uploadIdle) && (over.dir == "" || before(u, over)) {
			over = u
		}
	}
	if open >= maxUploads {
		if over.dir == "" {
			return out, agent.Refusal("upload_limit")
		}
		if err = os.RemoveAll(over.dir); err != nil {
			return out, err
		}
	}
	if err = roomFor(ctx, l.incoming(), in.Size); err != nil {
		return out, checkRefusal(err)
	}
	u := upload{ID: uuid.NewString(), Name: in.Name, Size: in.Size, Begun: time.Now().UTC()}
	if u.dir, err = l.makeWaiting(uploadPrefix + u.ID); err == nil {
		err = u.save()
	}
	if err != nil {
		return out, errors.Join(checkRefusal(err), os.RemoveAll(u.dir))
	}
	return u.view(), nil
}

func (u upload) save() error {
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return publishWith(filepath.Join(u.dir, recordFile), func(tmp string) error { return os.WriteFile(tmp, raw, 0600) }, os.Rename)
}

// openUpload keeps other requests for the same upload out.
func (l layout) openUpload(ctx context.Context, id string) (u upload, done func(), err error) {
	dir, err := l.zipDir(id)
	if err != nil {
		return u, nil, err
	}
	var f *os.File
	for f == nil {
		if f, err = tryLock(dir); errors.Is(err, fs.ErrNotExist) {
			return u, nil, site.ErrMissing
		} else if err != nil {
			return u, nil, err
		}
		if f == nil {
			if err = sleep(ctx, 20*time.Millisecond); err != nil {
				return u, nil, busyRefusal(err)
			}
		}
	}
	if u, err = l.readUpload(id); err != nil {
		f.Close()
		return u, nil, err
	}
	return u, func() { f.Close() }, nil
}

// Upload tells the browser where to go on.
func (m SiteManager) Upload(ctx context.Context, id string) (out management.Upload, err error) {
	u, err := m.host.readUpload(id)
	return u.view(), err
}

// UploadPiece adds piece n. One that is already there changes nothing, because
// an answer can get lost after its piece was written.
func (m SiteManager) UploadPiece(ctx context.Context, id string, n int64, data []byte) (out management.Upload, err error) {
	u, done, err := m.host.openUpload(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	if n < 0 || n > (u.Size-1)/management.PieceSize {
		return out, agent.Refusal("piece_order")
	}
	at := n * management.PieceSize
	if int64(len(data)) != min(management.PieceSize, u.Size-at) {
		return out, agent.Refusal("wrong_size")
	}
	switch have := u.whole(); {
	case at < have:
		return u.view(), nil
	case at > have:
		return u.view(), agent.Refusal("piece_order")
	}
	f, err := os.OpenFile(filepath.Join(u.dir, sentFile), os.O_CREATE|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return out, checkRefusal(err)
	}
	defer f.Close()
	if err = f.Truncate(at); err == nil {
		_, err = f.WriteAt(data, at)
	}
	if err != nil {
		return out, checkRefusal(errors.Join(err, f.Truncate(at)))
	}
	u.sent = at + int64(len(data))
	return u.view(), nil
}

// UploadFinish compares the whole file with what the browser read. Another
// result means that it has to be sent anew.
func (m SiteManager) UploadFinish(ctx context.Context, id string, in management.UploadInput) (out management.Upload, err error) {
	u, done, err := m.host.openUpload(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	if in.Size != u.Size {
		return out, agent.Refusal("wrong_size")
	}
	if u.whole() != u.Size {
		return u.view(), agent.Refusal("not_ready")
	}
	if u.SHA256 == "" {
		f, err := os.Open(filepath.Join(u.dir, sentFile))
		if err != nil {
			return out, err
		}
		defer f.Close()
		h := sha256.New()
		if _, err = io.Copy(h, f); err != nil {
			return out, err
		}
		u.SHA256 = fmt.Sprintf("%x", h.Sum(nil))
	}
	if u.SHA256 != in.SHA256 {
		return out, errors.Join(agent.Refusal("wrong_sum"), os.RemoveAll(u.dir))
	}
	return u.view(), checkRefusal(u.save())
}

// uploadChecked says that a check of it ended.
func (m SiteManager) uploadChecked(ctx context.Context, id string) error {
	u, done, err := m.host.openUpload(ctx, id)
	if errors.Is(err, site.ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	defer done()
	if u.Checked {
		return nil
	}
	u.Checked = true
	return u.save()
}

// UploadCancel removes it at once. One that is gone is as good.
func (m SiteManager) UploadCancel(ctx context.Context, id string) error {
	_, done, err := m.host.openUpload(ctx, id)
	if errors.Is(err, site.ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	defer done()
	dir, _ := m.host.zipDir(id)
	return os.RemoveAll(dir)
}

func busyRefusal(err error) error { return errors.Join(agent.Refusal("busy"), err) }
