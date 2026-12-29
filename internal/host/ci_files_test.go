// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// refusedAs is the code of a refusal, or nothing.
func refusedAs(err error) string {
	if err == nil {
		return ""
	}
	return planCode(err)
}

func sentByCI(data []byte) FileSource {
	return FileSource{Origin: "ci", Revision: strings.Repeat("a", 40), Size: int64(len(data)), SHA256: sumOf(data)}
}

// A stolen key could keep Composer busy for every other site.
func TestCINeverStartsComposer(t *testing.T) {
	x := newSourceLab(t)
	started := 0
	x.tools.packages.install = func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error) {
		started++
		return packageReport{}, nil
	}
	whole := map[string]string{"composer.json": "{}", "composer.lock": "{}", "vendor/autoload.php": "x", "vendor/composer/installed.php": "x"}
	without := func(names ...string) []byte {
		files := map[string]string{"index.php": "x"}
		for name, text := range whole {
			files[name] = text
		}
		for _, name := range names {
			delete(files, name)
		}
		return zipFiles(t, files)
	}
	for name, data := range map[string][]byte{
		"no vendor":      without("vendor/autoload.php", "vendor/composer/installed.php"),
		"nor a lock":     without("vendor/autoload.php", "vendor/composer/installed.php", "composer.lock"),
		"no autoload":    without("vendor/autoload.php"),
		"no list inside": without("vendor/composer/installed.php"),
	} {
		check, err := x.PrepareArchive(t.Context(), x.domain, sentByCI(data), bytes.NewReader(data), management.CheckInput{}, "", nil)
		if refusedAs(err) != "vendor_missing" || states(check) != "get:done unpack:failed packages:waiting" || started != 0 || len(x.trees(t)) != 0 {
			t.Errorf("%s: %v %s, Composer started %d times", name, err, states(check), started)
		}
	}
	for name, data := range map[string][]byte{"with vendor": without(), "without Composer": without("composer.json", "composer.lock", "vendor/autoload.php", "vendor/composer/installed.php")} {
		check, err := x.PrepareArchive(t.Context(), x.domain, sentByCI(data), bytes.NewReader(data), management.CheckInput{}, "", nil)
		if err != nil || states(check) != "get:done unpack:done packages:skipped" || started != 0 {
			t.Errorf("%s: %v %s", name, err, states(check))
		}
	}
	// Even if a caller asks for it, nothing starts.
	if _, err := x.installPackages(t.Context(), nil, packageRequest{Origin: "ci"}, nil); !errors.Is(err, errCIPackages) || started != 0 {
		t.Fatal(err, started)
	}
	if _, err := x.installPackages(t.Context(), nil, packageRequest{Origin: "zip"}, nil); err != nil || started != 1 {
		t.Fatal(err, started)
	}
}

func (x *sourceLab) prepareCI(t *testing.T, text string) (management.FileCheck, error) {
	t.Helper()
	data := zipFiles(t, map[string]string{"index.php": text})
	return x.PrepareArchive(t.Context(), x.domain, sentByCI(data), bytes.NewReader(data), management.CheckInput{}, "", nil)
}

// A push removes nothing that somebody reviews in the dashboard, and nobody
// there removes what CI prepared.
func TestCIAndDashboardKeepTheirFiles(t *testing.T) {
	x := newSourceLab(t)
	env := x.now().ID
	zipped := func(text string) management.FileCheck {
		c := x.checked(t, env, management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"index.php": text}))})
		if c.State != "ready" {
			t.Fatalf("%+v", c.Refusal)
		}
		return c
	}
	pushed := func(text string) management.FileCheck {
		c, err := x.prepareCI(t, text)
		must(t, err)
		return c
	}
	there := func(want ...management.FileCheck) {
		t.Helper()
		must(t, x.cleanFiles(t.Context()))
		rows := map[string]bool{}
		for _, p := range x.prepared(t) {
			rows[p.ID] = true
		}
		for _, c := range want {
			if _, err := x.ManagementCheck(t.Context(), c.ID); err != nil || !rows[c.ID] {
				t.Fatal(c.ID, err, rows)
			}
		}
		if len(rows) != len(want) || len(x.trees(t)) != len(want) {
			t.Fatal(rows, x.trees(t))
		}
	}
	one, two := zipped("zip one"), zipped("zip two")
	pushed("ci one")
	first, second := pushed("ci two"), pushed("ci three")
	there(one, two, first, second)
	three, four := zipped("zip three"), zipped("zip four")
	there(three, four, first, second)
}

// CI has one check on the whole server, and none while the dashboard uses both
// of its own. The dashboard never waits for CI, not even at the same site.
func TestCINeverTakesTheChecksOfTheDashboard(t *testing.T) {
	x := newSourceLab(t)
	entered, release := x.slowArchives()
	env := x.now().ID
	pushed := make(chan error, 1)
	push := func() {
		t.Helper()
		go func() { _, err := x.prepareCI(t, "ci"); pushed <- err }()
		<-entered
	}
	in := management.CheckInput{Source: "files", Upload: x.upload(t, zipFiles(t, map[string]string{"a.php": "x"}))}
	begin := func(id, want string) {
		t.Helper()
		if _, err := x.ManagementCheckBegin(t.Context(), id, in, true); refusedAs(err) != want {
			t.Fatal(err)
		}
		if want == "" {
			<-entered
		}
	}
	push()
	if _, err := x.prepareCI(t, "again"); refusedAs(err) != "check_running" {
		t.Fatal(err)
	}
	_, err := x.Create(site.Spec{Domain: "other.test", Type: "php", Health: "/", Port: 8080})
	must(t, err)
	data := zipFiles(t, map[string]string{"index.php": "other"})
	other := func() error {
		_, err := x.PrepareFiles(t.Context(), "other.test", sentByCI(data), bytes.NewReader(data))
		return err
	}
	if err = other(); refusedAs(err) != "check_limit" {
		t.Fatal(err)
	}
	begin(env, "")
	begin(env, "check_running")
	begin("", "")
	begin("", "check_limit")
	release()
	must(t, <-pushed)
	x.work().pending.Wait()

	in.Upload = x.upload(t, zipFiles(t, map[string]string{"b.php": "x"}))
	entered, release = x.slowArchives()
	begin(env, "")
	begin("", "")
	if err = other(); refusedAs(err) != "check_limit" {
		t.Fatal(err)
	}
	release()
	x.work().pending.Wait()
	must(t, other())
}

// systemd closes a connection too many at once, and the check would fail.
func TestAHelperForEveryCheck(t *testing.T) {
	want := fmt.Sprintf("\nMaxConnections=%d\n", maxChecks+1)
	const file = "../../packaging/systemd/keelstead-archive.socket"
	if _, err := os.Stat("../../go.mod"); err != nil {
		t.Skip("needs the repository")
	}
	if unit := string(read(t, file)); !strings.Contains(unit, want) {
		t.Fatal("the socket needs", want)
	}
}
