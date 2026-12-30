// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

// Only a name that may enter reaches the slow comparison of a password.
func TestBeginsWith(t *testing.T) {
	for _, name := range []string{"a", "ann", "anna", "bob@example.com", "x-1.y_2"} {
		known := regexp.MustCompile("^(?:" + beginsWith(name+":") + ")[A-Za-z0-9+/=]*$")
		for _, password := range []string{"", "x", "long password / with + signs", "ünï", "a:b:c"} {
			if text := base64.StdEncoding.EncodeToString([]byte(name + ":" + password)); !known.MatchString(text) {
				t.Error("refused", name, password)
			}
		}
		for _, other := range []string{name, name + "x:", "x" + name + ":", strings.ToUpper(name) + ":", ":" + name, ""} {
			if text := base64.StdEncoding.EncodeToString([]byte(other)); known.MatchString(text) {
				t.Error("let through", other, "as", name)
			}
		}
	}
}

func protectedLab(t *testing.T) Caddy {
	t.Helper()
	dir := t.TempDir()
	c := Caddy{path: filepath.Join(dir, "Caddyfile"), group: func() (int, error) { return os.Getgid(), nil }}
	require(t, os.Mkdir(filepath.Join(dir, "keelstead"), 0755))
	return c
}

func TestProtectedFiles(t *testing.T) {
	c := protectedLab(t)
	ann, bob := Login{"ann", []byte("$2a$10$one")}, Login{"bob", []byte("$2a$10$two")}
	p := Protection{SiteID: importedID, Logins: []Login{bob, ann}}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(c.protectedDir(), name))
		return string(data)
	}
	if reload, err := c.WriteProtection(p, true); err != nil || !reload {
		t.Fatal(reload, err)
	}
	first := read(importedID + ".check")
	if len(first) != 64 || read(hashFile(importedID, ann)) != "$2a$10$one" || !strings.Contains(read(importedID+".accounts"), "    ann {file."+protectionDir+"/"+hashFile(importedID, ann)+"}\n") {
		t.Fatal("files", first, read(importedID+".accounts"))
	}
	if strings.Contains(read(importedID+".accounts"), "$2a$") {
		t.Error("a hash stands in the configuration, which Caddy shows to every local program")
	}
	for _, name := range []string{importedID + ".check", importedID + ".accounts", hashFile(importedID, bob)} {
		if info, err := os.Lstat(filepath.Join(c.protectedDir(), name)); err != nil || info.Mode() != 0640 {
			t.Error(name, info, err)
		}
	}
	if info, err := os.Lstat(c.protectedDir()); err != nil || info.Mode().Perm() != 0750 {
		t.Error("folder", info, err)
	}
	// A repair changes nothing that is right, and brings back what is not.
	if reload, err := c.WriteProtection(p, false); err != nil || reload || read(importedID+".check") != first {
		t.Error("repair of good files", reload, err)
	}
	require(t, os.Remove(filepath.Join(c.protectedDir(), hashFile(importedID, ann))))
	require(t, os.WriteFile(filepath.Join(c.protectedDir(), importedID+".check"), []byte("x"), 0640))
	if reload, err := c.WriteProtection(p, false); err != nil || !reload || read(hashFile(importedID, ann)) == "" || len(read(importedID+".check")) != 64 {
		t.Error("repair", reload, err)
	}
	// Every change has a new secret, also one that Caddy need not load.
	before := read(importedID + ".check")
	if reload, err := c.WriteProtection(p, true); err != nil || reload || read(importedID+".check") == before {
		t.Error("the secret stayed", reload, err)
	}
	p.Logins, p.Networks = []Login{ann}, []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/32")}
	if reload, err := c.WriteProtection(p, true); err != nil || !reload || read("cloudflare") != "remote_ip 192.0.2.0/24 2001:db8::/32\n" {
		t.Error("networks", reload, err, read("cloudflare"))
	}
	require(t, c.SweepProtection(map[string]bool{importedID: true}))
	if read(hashFile(importedID, bob)) != "" || read(hashFile(importedID, ann)) == "" {
		t.Error("the hash of a removed name")
	}
	require(t, c.SweepProtection(map[string]bool{importedID: false}))
	if read(importedID+".accounts") != "" || read(hashFile(importedID, ann)) != "" || read(importedID+".check") == "" {
		t.Error("a site that asks for no password any more")
	}
	require(t, c.SweepProtection(nil))
	if read(importedID+".check") != "" || read("cloudflare") == "" {
		t.Error("a site without rules")
	}
	require(t, os.Chmod(c.protectedDir(), 0755))
	if _, err := c.WriteProtection(p, true); err == nil {
		t.Error("wrote into a folder that others can read")
	}
	for _, bad := range []Protection{{SiteID: "../x"}, {SiteID: importedID, Logins: []Login{{"a b", ann.Hash}}}, {SiteID: importedID, Logins: []Login{{"ann", []byte("plain")}}}} {
		if _, err := bad.files(protectionDir); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// A check before the change uses files of its own, and leaves none.
func TestTryProtected(t *testing.T) {
	c := protectedLab(t)
	require(t, os.WriteFile(c.path, []byte(Bootstrap), 0644))
	p := Protection{SiteID: importedID, Logins: []Login{{"ann", []byte("$2a$10$one")}}, Networks: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}
	s := route("shop.test", 9000)
	s.ID = importedID
	s.Route = &site.Route{Rules: &site.Routing{Format: 2, CloudflareOnly: true, Login: &site.Login{}}}
	cfg, err := Render([]site.Site{s})
	require(t, err)
	root := filepath.Join(filepath.Dir(c.path), "keelstead")
	c.validate = func(_ context.Context, path string) error {
		text, err := os.ReadFile(path)
		require(t, err)
		if strings.Contains(string(text), protectionDir+"/"+importedID+".accounts") || strings.Contains(string(text), protectionDir+"/cloudflare") {
			t.Error("the check reads files that are not there")
		}
		for _, name := range regexp.MustCompile(`import \S+/(\.protection-\S+)`).FindAllStringSubmatch(string(text), -1) {
			if data, err := os.ReadFile(filepath.Join(root, name[1])); err != nil || strings.Contains(string(data), protectionDir+"/") {
				t.Error(string(data), err)
			}
		}
		return nil
	}
	require(t, c.TryProtected(t.Context(), cfg, p))
	c.validate = func(context.Context, string) error { return errors.New("no") }
	if err = c.TryProtected(t.Context(), cfg, p); !errors.Is(err, ErrRejected) {
		t.Error(err)
	}
	if left, _ := os.ReadDir(root); len(left) != 0 {
		t.Error("left", left)
	}
	old := filepath.Join(root, triedPrefix+"old")
	require(t, c.caddyFolder(old, os.Getgid(), true))
	require(t, c.SweepProtection(nil))
	if _, err = os.Stat(old); err != nil {
		t.Error("deleted a check that can still run")
	}
	require(t, os.Chtimes(old, time.Now(), time.Now().Add(-time.Hour)))
	require(t, c.SweepProtection(nil))
	if _, err = os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Error("an old check stays", err)
	}
}
