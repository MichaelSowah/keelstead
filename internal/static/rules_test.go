// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/site"
)

type rulesLab struct {
	*testing.T
	root, src, id string
}

func newRulesLab(t *testing.T) rulesLab {
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := rulesLab{t, temp + "/published", temp + "/dist", uuid.NewString()}
	l.put("index.html", "start")
	return l
}

func (l rulesLab) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

func (l rulesLab) put(name, body string) {
	l.Helper()
	l.must(os.MkdirAll(filepath.Dir(filepath.Join(l.src, name)), 0700))
	l.must(os.WriteFile(filepath.Join(l.src, name), []byte(body), 0600))
}

func (l rulesLab) publish(rule string) (Manifest, error) {
	return Publish(l.Context(), l.root, l.id, l.src, rule, serves(""), false)
}

func names(m Manifest) (out []string) {
	for _, e := range m.Files {
		out = append(out, e.Path)
	}
	return
}

// The dashboard leaves out what the terminal refuses, and names it.
func TestUploadRule(t *testing.T) {
	l := newRulesLab(t)
	left := []string{".DS_Store", ".env", ".git", "a/.htaccess", "a/dump.SQL", "a/node_modules", "composer.json", "tls.key", ".well-known/.hidden", "id_rsa", "web.config", "credentials"}
	for _, name := range left {
		if name == ".git" || name == "a/node_modules" {
			name += "/x.php" // Nobody looks into a folder that stays out.
		}
		l.put(name, "x")
	}
	kept := []string{"index.html", ".well-known/apple-app-site-association", ".well-known/acme/x", "docs/credentials/index.html", "a.key/b.html", "index.php/index.html", "index.php.html", "notes.php.txt", "install.sh", "a b.html"}
	for _, name := range kept[1:] {
		l.put(name, "x")
	}
	if _, err := l.publish(site.TerminalRule); err == nil {
		t.Fatal("the terminal rule changed")
	}
	if _, err := os.Stat(l.root); !os.IsNotExist(err) {
		t.Fatal("a refusal wrote files")
	}
	m, err := l.publish(site.UploadRule)
	l.must(err)
	slices.Sort(kept)
	slices.Sort(left)
	if got := names(m); !slices.Equal(slices.Sorted(slices.Values(got)), kept) {
		t.Fatal(got)
	}
	if got := slices.Sorted(slices.Values(m.LeftOut())); !slices.Equal(got, left) {
		t.Fatal(got)
	}
	// The same files without the others are the same version.
	again := newRulesLab(t)
	for _, name := range kept {
		if name != "index.html" {
			again.put(name, "x")
		}
	}
	if o, err := again.publish(site.UploadRule); err != nil || o.Digest() != m.Digest() || len(o.LeftOut()) != 0 {
		t.Fatal("the files that stay out changed the version", err)
	}
	// Every later check uses the rule of the version.
	if _, err = Verify(t.Context(), l.root, l.id, m.Digest(), site.UploadRule); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"", site.TerminalRule, "upload-2"} {
		if _, err = Verify(t.Context(), l.root, l.id, m.Digest(), rule); err == nil {
			t.Fatal("another rule accepted .well-known", rule)
		}
	}
	// A file that appears later is an error, also one that would stay out.
	dir, err := Directory(l.root, l.id, m.Digest())
	l.must(err)
	l.must(os.WriteFile(dir+"/public/.DS_Store", nil, 0444))
	if _, err = Verify(t.Context(), l.root, l.id, m.Digest(), site.UploadRule); err == nil {
		t.Fatal("overlooked a new file")
	}
}

func TestUploadRefusals(t *testing.T) {
	for _, name := range []string{"a.php", "a.phps", "a/B.PHP", "x.php8", "x.phtml", "x.phar", "x.inc", "wp-config.php", "a.php.bak", "a.php~", "a.php.old", "x.aspx", "x.jsp", "x.cgi"} {
		l := newRulesLab(t)
		l.put(name, "x")
		if _, err := l.publish(site.UploadRule); !errors.Is(err, site.StaticProgram) || !strings.Contains(err.Error(), name) {
			t.Error(name, err)
		}
	}
	l := newRulesLab(t)
	l.must(os.Symlink("index.html", l.src+"/home.html"))
	if _, err := l.publish(site.UploadRule); !errors.Is(err, site.StaticLink) || !strings.Contains(err.Error(), "home.html") {
		t.Fatal(err)
	}
	l.must(os.Remove(l.src + "/home.html"))
	l.must(os.Link(l.src+"/index.html", l.src+"/hard.html"))
	if _, err := l.publish(site.UploadRule); err == nil {
		t.Fatal("accepted a file with two names")
	}
	if _, err := l.publish("other"); err == nil {
		t.Fatal("accepted an unknown rule")
	}
	// Names that not every disk can hold.
	for name, kind := range map[string]fs.FileMode{".Well-Known": fs.ModeDir, "Node_Modules": fs.ModeDir, "a\\b": 0, "a\nb": fs.ModeDir, "a\xffb": 0, ".well-known": 0, ".x": fs.ModeSymlink} {
		if keep, err := uploadRule(name, kind); keep || err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestIndexFile(t *testing.T) {
	l := newRulesLab(t)
	l.put("home.html", "home")
	l.put("de/home.html", "daheim")
	l.put("empty.html", "")
	m, err := l.publish(site.TerminalRule)
	l.must(err)
	if m.FileAt("", "home.html") == "" || m.FileAt("de", "home.html") == m.FileAt("", "home.html") || m.FileAt("", "empty.html") != "" || m.Index() != m.FileAt("", "index.html") {
		t.Fatal("wrong file")
	}
	for _, c := range []struct {
		folder string
		record site.Static
		want   error
	}{
		{"", site.Static{Index: "home.html"}, nil}, {"de", site.Static{Index: "home.html"}, nil},
		{"", site.Static{Index: "empty.html"}, site.StaticIndex}, {"", site.Static{Index: "Home.html"}, site.StaticIndex},
		{"de", site.Static{}, site.FolderIndex}, {"nope", site.Static{Index: "home.html"}, site.FolderMissing},
		{"", site.Static{Index: "home.html", Missing: site.MissingPage}, site.StaticPage}, {"", site.Static{Missing: site.NoMissingPage}, nil},
	} {
		if err := m.CheckChoice(c.folder, c.record); !errors.Is(err, c.want) {
			t.Error(c, err)
		}
	}
}
