// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
)

// imageDocker has some images, and waits with a new one until the test lets go.
type imageDocker struct {
	*testDocker
	mu    sync.Mutex
	there map[string]bool
	wait  chan error
	pulls chan string
	down  error
}

func (d *imageDocker) HasImage(_ context.Context, image string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.there[image], d.down
}
func (d *imageDocker) Pull(ctx context.Context, image string) (string, error) {
	d.pulls <- image
	select {
	case err := <-d.wait:
		d.mu.Lock()
		defer d.mu.Unlock()
		if err == nil {
			d.there[image] = true
		}
		return "id", err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
func (d *imageDocker) Close() error { return nil }

// Runtimes lists the PHP versions of this release with the sites that use them.
// Install brings an image ahead of time. No site changes.
func TestPHPImages(t *testing.T) {
	x := newDeployLab(t)
	images := labImages()
	images[1].Version, images[1].Built, images[1].Support = "8.5.10", "2026-12-20", "2029-12-31"
	old := engine.OwnImage{PHP: "8.5", Version: "8.5.9", Image: images[1].Image}
	images[1].Image = "ghcr.io/keelstead/php@sha256:" + strings.Repeat("6", 64)
	x.tools.images = func() []engine.OwnImage { return append(images[:2:2], old) }
	d := &imageDocker{there: map[string]bool{old.Image: true}, wait: make(chan error), pulls: make(chan string, 9)}
	x.connect = func() (candidateEngine, error) { return d, nil }
	rows := func() []management.PHPImage {
		t.Helper()
		list, err := x.PHPImages(t.Context())
		must(t, err)
		if len(list) != 2 || list[0].PHP != "8.4" || list[1].PHP != "8.5" {
			t.Fatalf("%+v", list)
		}
		return list
	}
	// The newest image is the one to install. An older one that a site runs does
	// not count.
	got := rows()[1]
	if got.State != "available" || got.Version != "8.5.10" || got.ImageDate != "2026-12-20" || got.SupportUntil != "2029-12-31" ||
		len(got.Sites) != 1 || got.Sites[0].ID != x.now().ID || got.Sites[0].Domain != x.now().Domain || !got.Sites[0].Newer || rows()[0].Sites == nil || len(rows()[0].Sites) != 0 {
		t.Fatalf("%+v", got)
	}
	begin := func(version string) (management.PHPImage, error) { return x.ManagementPHPInstall(t.Context(), version) }
	for range 2 {
		if got, err := begin("8.5"); err != nil || got.State != "installing" {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if image := <-d.pulls; image != images[1].Image || rows()[1].State != "installing" || rows()[0].State != "available" {
		t.Fatal(image, rows())
	}
	settled := func(want string) management.PHPImage {
		t.Helper()
		for range 200 {
			if got = rows()[1]; got.State != "installing" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got.State != want {
			t.Fatalf("%+v", got)
		}
		return got
	}
	d.wait <- errors.New("no space left on device")
	if got := settled("available"); got.Reason != "install_failed" {
		t.Fatalf("%+v", got)
	}
	_, err := begin("8.5")
	must(t, err)
	if rows()[1].Reason != "" {
		t.Fatal("still shows the old failure")
	}
	d.wait <- nil
	settled("installed")
	if got, err := begin("8.5"); err != nil || got.State != "installed" || len(d.pulls) != 1 {
		t.Fatal(got, err, len(d.pulls))
	}
	if _, err := begin("8.9"); planCode(err) != "no_php_image" {
		t.Fatal(err)
	}
	// The agent stops: nothing goes on without it.
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { x.serveFiles(ctx, nil); close(ended) }()
	for {
		x.work().mu.Lock()
		ready := x.work().base != nil
		x.work().mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}
	_, err = begin("8.4")
	must(t, err)
	<-d.pulls
	stop()
	<-ended
	if got := rows()[0]; got.State != "available" {
		t.Fatalf("%+v", got)
	}
	d.down = errors.New("Docker is not running")
	if got := rows()[1]; got.State != "unknown" || len(got.Sites) != 1 {
		t.Fatalf("%+v", got)
	}
	if _, err := begin("8.4"); planCode(err) != "unavailable" {
		t.Fatal(err)
	}
}
