// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

func sumOf(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func someBytes(n int) []byte {
	r := rand.New(rand.NewPCG(1, uint64(n)))
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	return data
}

func pieceOf(data []byte, n int64) []byte {
	return data[n*management.PieceSize : min((n+1)*management.PieceSize, int64(len(data)))]
}

func begin(t *testing.T, m SiteManager, data []byte) management.Upload {
	t.Helper()
	u, err := m.UploadBegin(t.Context(), management.UploadInput{Name: "shop.zip", Size: int64(len(data))})
	must(t, err)
	return u
}

func send(t *testing.T, m SiteManager, u management.Upload, data []byte) management.Upload {
	t.Helper()
	for u.Sent < u.Size {
		var err error
		u, err = m.UploadPiece(t.Context(), u.ID, u.Next, pieceOf(data, u.Next))
		must(t, err)
	}
	return u
}

func finish(t *testing.T, m SiteManager, id string, data []byte) management.Upload {
	t.Helper()
	u, err := m.UploadFinish(t.Context(), id, management.UploadInput{Size: int64(len(data)), SHA256: sumOf(data)})
	must(t, err)
	return u
}

// The connection can get lost before a piece arrives, in the middle of it, or
// before its answer comes back. Every time the browser asks where to go on.
func TestUploadContinuesAtEveryPiece(t *testing.T) {
	x := newSourceLab(t)
	data := someBytes(3*management.PieceSize + 1234)
	pieces := int64(4)
	for lost := range pieces {
		for _, how := range []string{"before", "middle", "answer"} {
			u := begin(t, x.SiteManager, data)
			if u.State != "sending" || u.Next != 0 || u.Piece != management.PieceSize {
				t.Fatalf("%+v", u)
			}
			for n := range lost {
				_, err := x.UploadPiece(t.Context(), u.ID, n, pieceOf(data, n))
				must(t, err)
			}
			want := lost
			switch how {
			case "middle":
				// The agent was killed while it wrote.
				f, err := os.OpenFile(filepath.Join(x.host.incoming(), uploadPrefix+u.ID, sentFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				must(t, err)
				_, err = f.Write(bytes.Repeat([]byte("x"), 1000))
				must(t, errors.Join(err, f.Close()))
			case "answer":
				_, err := x.UploadPiece(t.Context(), u.ID, lost, pieceOf(data, lost))
				must(t, err)
				want++
			}
			// Another process answers after a restart.
			again, err := x.Upload(t.Context(), u.ID)
			if err != nil || again.Next != want || again.State != "sending" || again.Sent != min(want*management.PieceSize, u.Size) {
				t.Fatalf("%s %d: %+v %v", how, lost, again, err)
			}
			if how == "answer" {
				// The browser does not know, and sends the same piece again.
				again.Next, again.Sent = lost, 0
			}
			send(t, x.SiteManager, again, data)
			done := finish(t, x.SiteManager, u.ID, data)
			if done.State != "done" || done.Sent != u.Size {
				t.Fatalf("%s %d: %+v", how, lost, done)
			}
			finish(t, x.SiteManager, u.ID, data) // Its answer can be lost too.
			if got, err := os.ReadFile(filepath.Join(x.host.incoming(), uploadPrefix+u.ID, sentFile)); err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%s %d: other bytes", how, lost)
			}
			must(t, x.UploadCancel(t.Context(), u.ID))
		}
	}
}

// A late copy of an old piece must not throw away what came after it.
func TestLatePiece(t *testing.T) {
	x := newSourceLab(t)
	data := someBytes(3 * management.PieceSize)
	u := begin(t, x.SiteManager, data)
	for n := range int64(2) {
		_, err := x.UploadPiece(t.Context(), u.ID, n, pieceOf(data, n))
		must(t, err)
	}
	if again, err := x.UploadPiece(t.Context(), u.ID, 0, pieceOf(data, 0)); err != nil || again.Next != 2 {
		t.Fatalf("%+v %v", again, err)
	}
}

func TestTwoUploadsAtOnce(t *testing.T) {
	x := newSourceLab(t)
	all := [][]byte{someBytes(5*management.PieceSize + 1), someBytes(4 * management.PieceSize)}
	ids := make([]string, 2)
	var group sync.WaitGroup
	for i, data := range all {
		u := begin(t, x.SiteManager, data)
		ids[i] = u.ID
		group.Go(func() { send(t, x.SiteManager, u, data) })
	}
	if _, err := x.UploadBegin(t.Context(), management.UploadInput{Name: "c.zip", Size: 1}); err != agent.Refusal("upload_limit") {
		t.Fatal(err)
	}
	group.Wait()
	for i, data := range all {
		if u := finish(t, x.SiteManager, ids[i], data); u.State != "done" {
			t.Fatal(u)
		}
	}
	// One that nobody goes on with makes room.
	past := time.Now().Add(-uploadIdle)
	must(t, os.Chtimes(filepath.Join(x.host.incoming(), uploadPrefix+ids[1], sentFile), past, past))
	u := begin(t, x.SiteManager, []byte("x"))
	if _, err := x.Upload(t.Context(), ids[1]); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err := x.Upload(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	must(t, x.UploadCancel(t.Context(), u.ID))
	must(t, x.UploadCancel(t.Context(), u.ID))
}

// A ZIP stays after its check, so that another PHP version or other folders need
// no new upload. It never keeps a new one out.
func TestZipIsCheckedAgain(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	zip := x.upload(t, zipFiles(t, map[string]string{"index.php": "one", "composer.json": "{}", "composer.lock": "{}"}))
	installs := 0
	x.tools.packages.install = func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error) {
		installs++
		return packageReport{}, nil
	}
	in := management.CheckInput{Source: "files", Upload: zip}
	for i, version := range []string{"8.5", "8.4"} {
		in.PHP = version
		if c := x.checked(t, env, in); c.State != "ready" || c.PHP != version || installs != i+1 {
			t.Fatalf("%+v %+v", c, c.Refusal)
		}
	}
	in.Writable = []management.WritableFolder{{Path: "var", Kind: "kept"}}
	if c := x.checked(t, env, in); c.State != "ready" || len(c.Writable) != 1 {
		t.Fatalf("%+v %+v", c, c.Refusal)
	}
	if u, err := x.Upload(t.Context(), zip); err != nil || u.State != "done" {
		t.Fatal(u, err)
	}
	// Beside one that is on its way, the checked one makes room at once.
	going := begin(t, x.SiteManager, []byte("abc"))
	last := x.upload(t, []byte("no archive"))
	if _, err := x.Upload(t.Context(), zip); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err := x.UploadBegin(t.Context(), management.UploadInput{Name: "c.zip", Size: 1}); err != agent.Refusal("upload_limit") {
		t.Fatal(err)
	}
	// So does one that its check refused, before one that only pauses for long.
	if c := x.checked(t, env, management.CheckInput{Source: "files", Upload: last}); c.State != "failed" {
		t.Fatalf("%+v", c)
	}
	send(t, x.SiteManager, going, []byte("abc"))
	past := time.Now().Add(-uploadIdle)
	must(t, os.Chtimes(filepath.Join(x.host.incoming(), uploadPrefix+going.ID, sentFile), past, past))
	begin(t, x.SiteManager, []byte("abc"))
	if _, err := x.Upload(t.Context(), last); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	if _, err := x.Upload(t.Context(), going.ID); err != nil {
		t.Fatal(err)
	}
}

func TestUploadRefusals(t *testing.T) {
	x := newSourceLab(t)
	data := someBytes(management.PieceSize + 10)
	if _, err := x.UploadBegin(t.Context(), management.UploadInput{Name: "a.zip", Size: maxArchive + 1}); planCode(err) != "too_large" || resultOf(err).Limit != maxArchive {
		t.Fatal(err)
	}
	u := begin(t, x.SiteManager, data)
	if st, err := os.Stat(filepath.Join(x.host.incoming(), uploadPrefix+u.ID)); err != nil || st.Mode().Perm() != 0700 {
		t.Fatal(st, err)
	}
	for name, c := range map[string]struct {
		n    int64
		data []byte
		want string
	}{
		"a later piece": {1, data[management.PieceSize:], "piece_order"}, "behind the end": {2, []byte("x"), "piece_order"},
		"too short": {0, data[:10], "wrong_size"}, "too long": {0, data[:management.PieceSize+1], "wrong_size"},
	} {
		if _, err := x.UploadPiece(t.Context(), u.ID, c.n, c.data); planCode(err) != c.want {
			t.Error(name, err)
		}
	}
	if _, err := x.UploadFinish(t.Context(), u.ID, management.UploadInput{Size: u.Size, SHA256: sumOf(data)}); planCode(err) != "not_ready" {
		t.Fatal(err)
	}
	send(t, x.SiteManager, u, data)
	if _, err := x.UploadFinish(t.Context(), u.ID, management.UploadInput{Size: 5, SHA256: sumOf(data)}); planCode(err) != "wrong_size" {
		t.Fatal(err)
	}
	if _, err := x.UploadFinish(t.Context(), u.ID, management.UploadInput{Size: u.Size, SHA256: sumOf(nil)}); planCode(err) != "wrong_sum" {
		t.Fatal(err)
	}
	for _, id := range []string{u.ID, uuid.NewString(), "../../etc", ""} {
		if _, err := x.Upload(t.Context(), id); !errors.Is(err, site.ErrMissing) {
			t.Error(id, err)
		}
	}
}

func TestUploadEndsAfterADay(t *testing.T) {
	x := newSourceLab(t)
	data := []byte("abc")
	u := begin(t, x.SiteManager, data)
	x.age(t, uploadPrefix+u.ID)
	if _, err := x.UploadPiece(t.Context(), u.ID, 0, data); !errors.Is(err, site.ErrMissing) {
		t.Fatal(err)
	}
	must(t, x.cleanFiles(t.Context()))
	if entries, err := os.ReadDir(x.host.incoming()); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestUploadNeedsRoom(t *testing.T) {
	x := newSourceLab(t)
	full := backup.WithCapacityProbe(t.Context(), func(string) (backup.Capacity, error) {
		return backup.Capacity{Total: 1 << 40, Available: 10}, nil
	})
	_, err := x.UploadBegin(full, management.UploadInput{Name: "a.zip", Size: 1000})
	if r := resultOf(err); r == nil || r.Code != "disk_full" || r.Found != 1000 {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(x.host.incoming()); len(entries) != 0 {
		t.Fatal(entries)
	}
}
