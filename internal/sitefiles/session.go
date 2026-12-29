// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package sitefiles

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

// Session is one helper. It answers one request after the other.
type Session struct {
	mu   sync.Mutex
	conn io.ReadWriteCloser
}

// Close ends the helper, also in the middle of its work.
func (s *Session) Close() error { return s.conn.Close() }

// ErrHelper says what to do when no helper answers.
var ErrHelper = errors.New("the file helper is not running, run " + HelperCommand)

const (
	socket = "/run/keelstead-files.sock"
	// Unit starts a helper for each connection.
	Unit = "keelstead-files.socket"
	// HelperCommand makes them available.
	HelperCommand = "systemctl enable --now " + Unit
	// Account is the user of the helper.
	Account = "keelstead-files"
)

// Place is an open folder for a helper.
type Place struct {
	Dir *os.File
	// Owner is the user of the site. In the helper everything of it belongs to
	// the helper. Nobody has another number there. Zero translates nothing.
	Owner int
	// Fixed says that the helper may only read.
	Fixed bool
}

// Local starts a helper in this program, without any protection. It is for
// tests, and for a development build on a Mac.
func Local(places ...Place) (*Session, error) {
	a, b := net.Pipe()
	var dirs []*os.File
	for _, p := range places {
		d, err := OpenFolder(p.Dir, "")
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, d)
	}
	go func() {
		_ = serve(dirs, b, b)
		b.Close()
		for _, d := range dirs {
			d.Close()
		}
	}()
	return &Session{conn: a}, nil
}

func (s *Session) call(ctx context.Context, r request, data []byte, report func(now, all int64)) (a answer, out []byte, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { s.conn.Close() })
	defer stop()
	r.Bytes = len(data)
	if err = send(s.conn, r, data); err == nil {
		for {
			a = answer{}
			if out, err = receive(s.conn, &a, func() int { return a.Bytes }); err != nil || !a.More {
				break
			}
			if report != nil {
				report(a.Now, a.All)
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return a, nil, ctx.Err()
		}
		// A ZIP that takes too much memory ends its helper.
		return a, nil, errors.Join(refuse(Stopped, "", ""), err)
	}
	if a.Refusal != nil {
		return a, nil, a.Refusal
	}
	return a, out, nil
}

// Query asks for a page of a folder. With Text it searches below it. With Deep
// it lists everything below it.
type Query struct {
	Path, Text, Sort    string
	Down, Folders, Deep bool
	From                int64
}

// List reads a folder or searches in it.
func (s *Session) List(ctx context.Context, q Query) (List, error) {
	r := request{Op: opList, Path: []byte(q.Path), Query: q.Text, Sort: q.Sort, Down: q.Down, Folders: q.Folders, Offset: q.From}
	if q.Text != "" || q.Deep {
		r.Op = opSearch
	}
	a, _, err := s.call(ctx, r, nil, nil)
	if err != nil || a.List == nil {
		return List{}, errors.Join(err, missing(a.List == nil && err == nil))
	}
	return *a.List, nil
}

func missing(yes bool) error {
	if yes {
		return refuse(Stopped, "", "")
	}
	return nil
}

func (s *Session) entry(ctx context.Context, r request) (Entry, []byte, error) {
	a, data, err := s.call(ctx, r, nil, nil)
	if err != nil || a.Entry == nil {
		return Entry{}, nil, errors.Join(err, missing(a.Entry == nil && err == nil))
	}
	return *a.Entry, data, nil
}

// Look says what one entry is.
func (s *Session) Look(ctx context.Context, path string) (Entry, error) {
	e, _, err := s.entry(ctx, request{Op: opLook, Path: []byte(path)})
	return e, err
}

// Read gives a piece of a file. Without a version it is the first one.
func (s *Session) Read(ctx context.Context, path, version string, at int64, n int) (Entry, []byte, error) {
	return s.entry(ctx, request{Op: opRead, Path: []byte(path), Version: version, Offset: at, Length: n})
}

// Text gives a whole text file.
func (s *Session) Text(ctx context.Context, path string) (Entry, []byte, error) {
	return s.entry(ctx, request{Op: opText, Path: []byte(path)})
}

// NewFolder makes one folder.
func (s *Session) NewFolder(ctx context.Context, path string) error {
	_, _, err := s.call(ctx, request{Op: opFolder, Path: []byte(path)}, nil, nil)
	return err
}

// NewFile makes one empty file.
func (s *Session) NewFile(ctx context.Context, path string) error {
	_, _, err := s.call(ctx, request{Op: opFile, Path: []byte(path)}, nil, nil)
	return err
}

// Folders makes what is missing of a path.
func (s *Session) Folders(ctx context.Context, path string) error {
	_, _, err := s.call(ctx, request{Op: opFolders, Path: []byte(path)}, nil, nil)
	return err
}

// SetMode changes the permissions of an entry.
func (s *Session) SetMode(ctx context.Context, path string, mode uint32) error {
	_, _, err := s.call(ctx, request{Op: opMode, Path: []byte(path), Mode: mode}, nil, nil)
	return err
}

// Write adds a piece to a new file in the second place.
func (s *Session) Write(ctx context.Context, name string, at int64, data []byte) error {
	_, _, err := s.call(ctx, request{Op: opWrite, Path: []byte(name), Offset: at, New: at == 0}, data, nil)
	if at == 0 && CodeOf(err) == Exists {
		_, _, err = s.call(ctx, request{Op: opWrite, Path: []byte(name)}, data, nil)
	}
	return err
}

// End waits until a new file is on the disk.
func (s *Session) End(ctx context.Context, name string) error {
	_, _, err := s.call(ctx, request{Op: opEnd, Path: []byte(name)}, nil, nil)
	return err
}

// Batch are entries of the first place and their names in the second.
type Batch struct {
	Paths, Names []string
	// Room is how much may be written.
	Room int64
	// Report hears how far the work is.
	Report func(now, all int64)
}

func (s *Session) work(ctx context.Context, r request, b Batch) (Done, error) {
	for _, p := range b.Paths {
		r.Paths = append(r.Paths, []byte(p))
	}
	for _, n := range b.Names {
		r.Names = append(r.Names, []byte(n))
	}
	r.Room = b.Room
	a, _, err := s.call(ctx, r, nil, b.Report)
	if err != nil || a.Done == nil {
		return Done{}, errors.Join(err, missing(a.Done == nil && err == nil))
	}
	return *a.Done, nil
}

// Copy copies entries into the second place.
func (s *Session) Copy(ctx context.Context, b Batch) (Done, error) {
	return s.work(ctx, request{Op: opCopy}, b)
}

// Zip makes a ZIP of them there.
func (s *Session) Zip(ctx context.Context, b Batch, name string) (Done, error) {
	return s.work(ctx, request{Op: opZip, Path: []byte(name)}, b)
}

// Unzip writes a ZIP into a new folder there.
func (s *Session) Unzip(ctx context.Context, b Batch, path, folder string) (Done, error) {
	return s.work(ctx, request{Op: opUnzip, Path: []byte(path), Query: folder}, b)
}

// Measure adds up entries, for at most a short time.
func (s *Session) Measure(ctx context.Context, most time.Duration, paths ...string) (Done, error) {
	return s.work(ctx, request{Op: opMeasure, MostTime: most.Milliseconds()}, Batch{Paths: paths})
}
