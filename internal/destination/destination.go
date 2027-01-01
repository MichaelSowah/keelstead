// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package destination copies encrypted backups to a place outside this server:
// a bucket with the S3 interface, a folder over SFTP or a WebDAV collection.
package destination

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/keelstead/keelstead/internal/backup"
)

// Reason says why a copy or a test failed. It is a fixed code and never has an
// address, an answer of the provider or any part of a credential.
type Reason string

const (
	Unreachable Reason = "copy_unreachable"
	Certificate Reason = "copy_certificate"
	Denied      Reason = "copy_denied"
	Full        Reason = "copy_full"
	Changed     Reason = "copy_changed"
	Interrupted Reason = "copy_interrupted"
	HostKey     Reason = "copy_host_key"
	Region      Reason = "copy_region"
	NoFolder    Reason = "copy_folder"
	Clock       Reason = "copy_clock"
	Failing     Reason = "copy_failing"
	Stopped     Reason = "copy_stopped"
	Refused     Reason = "copy_refused"
)

var reasons = map[Reason]string{
	Unreachable: "the destination cannot be reached; check the address, the port and the network",
	Certificate: "the certificate of the destination is not valid for this address",
	Denied:      "the destination refused the access; check the credentials and their rights",
	Full:        "the destination is full",
	Changed:     "the destination returned something else than was sent",
	Interrupted: "the connection to the destination was cut off",
	HostKey:     "the server showed another host key than the confirmed one, and nothing was sent to it",
	Region:      "the bucket is at another address or in another region",
	NoFolder:    "the folder or bucket does not exist",
	Clock:       "the clock of this server is wrong",
	Failing:     "the destination has a problem of its own; try again later",
	Stopped:     "the transfer was no longer allowed",
	Refused:     "the destination refused the request",
}

func (r Reason) Error() string { return reasons[r] }

// ReasonOf finds the code of an error, or Refused for one without.
func ReasonOf(err error) Reason {
	var r Reason
	if errors.As(err, &r) {
		return r
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return Interrupted
	}
	return Refused
}

// Reasons lists every code, for those who accept only known ones.
func Reasons() (all []string) {
	for r := range reasons {
		all = append(all, string(r))
	}
	return
}

// These two stay inside the package. Nobody sees them as the reason of a failed
// copy.
var (
	errMissing = errors.New("no such file at the destination")
	errExists  = errors.New("the destination already has this file")
)

// object is a file to send. Started gets the number of an upload in parts before
// the first part goes, so that somebody can end it after a crash.
type object struct {
	name    string
	src     io.ReaderAt
	size    int64
	sum     string
	started func(upload string) error
}

// Store is one open destination.
type Store interface {
	// put creates a file and never overwrites one, where the other side can
	// refuse that. Otherwise the caller has looked before.
	put(context.Context, object) error
	open(ctx context.Context, name string) (io.ReadCloser, error)
	remove(ctx context.Context, name string) error
	// abandon ends an upload in parts that was cut off.
	abandon(ctx context.Context, name, upload string) error
	Close()
}

// Open connects with SFTP. For the others it only prepares the requests.
func Open(ctx context.Context, s Settings, secret Secret) (Store, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if err := s.Complete(secret); err != nil {
		return nil, err
	}
	switch s.Kind {
	case S3:
		return newS3(s, secret)
	case WebDAV:
		return newWebDAV(s, secret), nil
	}
	return dialSFTP(ctx, s, secret)
}

func archiveName(id string) string { return id + ".tar.age" }
func receiptName(id string) string { return id + ".json" }

// Backup is an encrypted backup and its receipt.
type Backup struct {
	ID      string
	Archive io.ReaderAt
	Size    int64
	SHA256  string
	Receipt []byte
	// Retry says that an earlier transfer of this backup to this place did not
	// finish. What it left there is Keelstead's own and may go.
	Retry   bool
	Started func(upload string) error
}

// Push sends a backup. The receipt goes last, and only after the whole archive
// was read back and compared.
func Push(ctx context.Context, s Store, b Backup) error {
	if !backup.ValidID(b.ID) || b.Size <= 0 || len(b.SHA256) != 64 || len(b.Receipt) == 0 {
		return errors.New("invalid backup metadata")
	}
	if err := ensure(ctx, s, object{archiveName(b.ID), b.Archive, b.Size, b.SHA256, b.Started}, b.Retry); err != nil {
		return fmt.Errorf("archive: %w", err)
	}
	sum := sha256.Sum256(b.Receipt)
	if err := ensure(ctx, s, object{receiptName(b.ID), bytes.NewReader(b.Receipt), int64(len(b.Receipt)), hex.EncodeToString(sum[:]), nil}, b.Retry); err != nil {
		return fmt.Errorf("receipt: %w", err)
	}
	return nil
}

// Complete says whether a whole backup is there. Push writes the receipt only
// after every byte of the archive was compared, so a whole receipt is enough.
func Complete(ctx context.Context, s Store, id string) (bool, error) {
	if !backup.ValidID(id) {
		return false, errors.New("invalid backup ID")
	}
	r, err := s.open(ctx, receiptName(id))
	// A key that may not list a bucket gets "denied" for a file that is not there.
	if errors.Is(err, errMissing) || errors.Is(err, Denied) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer r.Close()
	text, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return false, cut(err)
	}
	return json.Valid(text), nil
}

// Abandon ends an upload in parts that was cut off.
func Abandon(ctx context.Context, s Store, id, upload string) error {
	if !backup.ValidID(id) || upload == "" {
		return errors.New("invalid upload")
	}
	return s.abandon(ctx, archiveName(id), upload)
}

// Remove deletes both files of a backup. Files that are gone already are fine,
// so a removal that was cut off can go on. The receipt goes first: without it
// nobody takes the rest for a complete backup.
func Remove(ctx context.Context, s Store, id, upload string) error {
	if !backup.ValidID(id) {
		return errors.New("invalid backup ID")
	}
	if upload != "" {
		if err := s.abandon(ctx, archiveName(id), upload); err != nil {
			return err
		}
	}
	for _, name := range []string{receiptName(id), archiveName(id)} {
		if err := s.remove(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// ensure makes a file with exactly these bytes. An existing one is used only
// after every byte was compared, and is replaced only if it is a leftover.
func ensure(ctx context.Context, s Store, o object, leftover bool) error {
	err := compare(ctx, s, o)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, Changed) && leftover:
		if err = s.remove(ctx, o.name); err != nil {
			return err
		}
	// A key that may not list a bucket gets "denied" for a file that is not
	// there. Writing tells whether that was all.
	case errors.Is(err, errMissing), errors.Is(err, Denied):
	default:
		return err
	}
	if err = s.put(ctx, o); err != nil && !errors.Is(err, errExists) {
		return err
	}
	if err = compare(ctx, s, o); errors.Is(err, errMissing) {
		return Changed
	}
	return err
}

// compare reads a file back and needs every byte to be the same.
func compare(ctx context.Context, s Store, o object) error {
	r, err := s.open(ctx, o.name)
	if err != nil {
		return err
	}
	defer r.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(r, o.size+1))
	if err != nil {
		return cut(err)
	}
	if n != o.size || hex.EncodeToString(h.Sum(nil)) != o.sum {
		return Changed
	}
	return nil
}

// The steps of a test, as the dashboard names them.
const (
	StepWrite   = "Write"
	StepRead    = "Read back"
	StepCompare = "Compare"
	StepDelete  = "Delete"
)

// Test writes a small file, reads it back, compares it and removes it. Step
// hears of each step before it begins, so the last one names the right that is
// missing. Without a period nothing has to be deleted later: then a file that
// cannot be removed is no failure, and left says that it stays.
func Test(ctx context.Context, s Store, period bool, step func(string)) (left bool, err error) {
	data := make([]byte, 1024)
	if _, err = rand.Read(data); err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	o := object{name: "keelstead-test-" + rand.Text(), src: bytes.NewReader(data), size: int64(len(data)), sum: hex.EncodeToString(sum[:])}
	step(StepWrite)
	if err = s.put(ctx, o); err != nil {
		return false, err
	}
	step(StepRead)
	got, err := readBack(ctx, s, o)
	if err == nil {
		step(StepCompare)
		if !bytes.Equal(got, data) {
			err = Changed
		}
	}
	if err != nil {
		_ = s.remove(ctx, o.name)
		return false, err
	}
	if err = s.remove(ctx, o.name); err == nil {
		// Some answer "deleted" and keep the file.
		if r, e := s.open(ctx, o.name); e == nil {
			r.Close()
			err = Denied
		}
	}
	if err != nil && period {
		step(StepDelete)
		return true, err
	}
	return err != nil, nil
}

func readBack(ctx context.Context, s Store, o object) ([]byte, error) {
	r, err := s.open(ctx, o.name)
	if errors.Is(err, errMissing) {
		return nil, Changed
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	got, err := io.ReadAll(io.LimitReader(r, o.size+1))
	if err != nil {
		return nil, cut(err)
	}
	return got, nil
}

// cut is the reason of an error in the middle of a file.
func cut(err error) Reason {
	var r Reason
	if errors.As(err, &r) {
		return r
	}
	return Interrupted
}
