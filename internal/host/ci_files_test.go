// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/management"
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
	x.tools.packages = func(context.Context, *tree.Draft, packageRequest, func(string)) (packageReport, error) {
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
