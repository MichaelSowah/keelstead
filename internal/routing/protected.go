// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
)

// Protection is what Caddy needs to know about one protected site besides the
// Caddyfile. Logins has everybody who may enter, and nobody if the site asks for
// no password.
type Protection struct {
	SiteID string
	Logins []Login
	// Networks are those of Cloudflare, for a site that only it may reach.
	Networks []netip.Prefix
}

// Clear forgets the hashes.
func (p Protection) Clear() {
	for _, v := range p.Logins {
		clear(v.Hash)
	}
}

func (c Caddy) protectedDir() string {
	return filepath.Join(filepath.Dir(c.path), "keelstead", filepath.Base(protectionDir))
}

func hashFile(id string, v Login) string {
	return fmt.Sprintf("%s.%x.hash", id, sha256.Sum256(append([]byte(v.Name+"\x00"), v.Hash...)))
}

// files are the contents by name. dir is the folder as Caddy knows it.
func (p Protection) files(dir string) (map[string][]byte, error) {
	if id, err := uuid.Parse(p.SiteID); err != nil || id.String() != p.SiteID {
		return nil, errors.New("invalid site identity")
	}
	out := map[string][]byte{}
	if len(p.Networks) > 0 {
		out["cloudflare"] = networksText(p.Networks)
	}
	if len(p.Logins) == 0 {
		return out, nil
	}
	logins := sortedLogins(p.Logins)
	for _, v := range logins {
		if !loginName.MatchString(v.Name) || !bytes.HasPrefix(v.Hash, []byte("$2")) {
			return nil, errors.New("invalid name or password hash of a visitor")
		}
		out[hashFile(p.SiteID, v)] = v.Hash
	}
	out[p.SiteID+".names"] = []byte(namesText(logins))
	out[p.SiteID+".accounts"] = []byte(accountsText(dir, p.SiteID, logins))
	return out, nil
}

var loginName = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

func networksText(networks []netip.Prefix) []byte {
	text := "remote_ip"
	for _, network := range networks {
		text += " " + network.String()
	}
	return []byte(text + "\n")
}

// WriteProtection brings the files of a protected site to this state. Good ones
// stay as they are. After a change of the rules or passwords, the secret for the
// checks of Keelstead is a new one. It reports whether Caddy must load them.
func (c Caddy) WriteProtection(p Protection, changed bool) (reload bool, err error) {
	gid, err := c.groupID()
	if err != nil {
		return false, err
	}
	files, err := p.files(protectionDir)
	if err != nil {
		return false, err
	}
	dir := c.protectedDir()
	if err = c.caddyFolder(dir, gid, true); err != nil {
		return false, err
	}
	check := filepath.Join(dir, p.SiteID+".check")
	if _, err = c.checkSecret(p.SiteID); err != nil || changed {
		secret := make([]byte, 32)
		rand.Read(secret)
		// Caddy reads this one with every check, so it needs no reload.
		if err = replaceForCaddy(check, []byte(hex.EncodeToString(secret)), gid); err != nil {
			return false, err
		}
	}
	// Last the file that names the others.
	for _, name := range sortedNames(files) {
		path := filepath.Join(dir, name)
		if sameForCaddy(path, files[name], gid) {
			continue
		}
		if err = replaceForCaddy(path, files[name], gid); err != nil {
			return false, err
		}
		reload = true
	}
	return reload, syncTargetDir(dir)
}

func sortedNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		if x, y := strings.HasSuffix(a, ".accounts"), strings.HasSuffix(b, ".accounts"); x != y {
			if x {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	return names
}

// replaceForCaddy puts a complete file in the place of another one.
func replaceForCaddy(path string, data []byte, gid int) error {
	next := path + ".new"
	if err := os.Remove(next); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeForCaddy(next, data, gid); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// SweepProtection deletes the files of every site that is not in used, hashes
// that nobody's name leads to any more, and what a stopped change left behind.
// used says of each protected site whether it asks for a password.
func (c Caddy) SweepProtection(used map[string]bool) error {
	gid, err := c.groupID()
	if err != nil && len(used) == 0 {
		return nil // Without Caddy's group nothing was ever protected.
	}
	if err != nil {
		return err
	}
	dir := c.protectedDir()
	if err = c.sweepTried(gid); err != nil {
		return err
	}
	if err = c.caddyFolder(dir, gid, false); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, end, _ := strings.Cut(e.Name(), ".")
		login, guarded := used[id]
		keep := e.Name() == "cloudflare" || guarded && end == "check" || login && (end == "names" || end == "accounts")
		if login && strings.HasSuffix(end, ".hash") {
			named, err := os.ReadFile(filepath.Join(dir, id+".accounts"))
			keep = err == nil && bytes.Contains(named, []byte("/"+e.Name()+"}"))
		}
		if keep {
			continue
		}
		if err = os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return syncTargetDir(dir)
}

// checkSecret reads the secret with which Keelstead passes the rules of a site.
func (c Caddy) checkSecret(id string) (string, error) {
	data, err := os.ReadFile(filepath.Join(c.protectedDir(), id+".check"))
	if err != nil {
		return "", err
	}
	if len(data) != 64 || strings.Trim(string(data), "0123456789abcdef") != "" {
		return "", errors.New("the secret for the checks of this site is damaged")
	}
	return string(data), nil
}

// Reload makes Caddy read files that changed without a change of the Caddyfile.
func (c Caddy) Reload(ctx context.Context) error {
	if err := c.validate(ctx, c.path); err != nil {
		return err
	}
	return c.reload(ctx)
}

const triedPrefix = ".protection-"

// TryProtected is Try for a protected site whose files are not there yet. It
// writes them to a folder of their own for the check.
func (c Caddy) TryProtected(ctx context.Context, to Config, p Protection) error {
	gid, err := c.groupID()
	if err != nil {
		return err
	}
	root := filepath.Dir(c.protectedDir())
	if err = c.targetDir(root, true); err != nil {
		return err
	}
	dir := filepath.Join(root, triedPrefix+uuid.NewString())
	if err = c.caddyFolder(dir, gid, true); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	asCaddy := filepath.Join(filepath.Dir(protectionDir), filepath.Base(dir))
	files, err := p.files(asCaddy)
	if err != nil {
		return err
	}
	file := string(to.File)
	for name, data := range files {
		if err = writeForCaddy(filepath.Join(dir, name), data, gid); err != nil {
			return err
		}
		file = strings.ReplaceAll(file, protectionDir+"/"+name+"\n", asCaddy+"/"+name+"\n")
	}
	to.File = []byte(file)
	return c.Try(ctx, to)
}

// sweepTried deletes the folders of checks that were cut off. One that is only
// minutes old can still be in use.
func (c Caddy) sweepTried(gid int) error {
	root := filepath.Dir(c.protectedDir())
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		info, err := e.Info()
		if !strings.HasPrefix(e.Name(), triedPrefix) || err != nil || time.Since(info.ModTime()) < 10*time.Minute {
			continue
		}
		if err = c.caddyFolder(filepath.Join(root, e.Name()), gid, false); err == nil {
			err = os.RemoveAll(filepath.Join(root, e.Name()))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// VerifyProtection checks the opposite of every other check: without the secret
// the first rule that fits this server must refuse, on the start page, which can
// never be open. A rule for other addresses cannot be tried from here.
func (c Caddy) VerifyProtection(ctx context.Context, s site.Site) error {
	if s.Revision == 0 || s.Private || !s.Route.Guarded() {
		return nil
	}
	rules, here := *s.Route.Rules, netip.MustParseAddr("127.0.0.1")
	programs := append([]string{"Keelstead"}, rules.Bots("deny")...)
	if rules.BotFilter {
		programs = append(programs, site.FilteredBots()...)
	}
	for _, program := range programs {
		want := rules.Refusal(here, program)
		if want == 0 {
			continue
		}
		resp, err := c.request(ctx, s, s.Domain, "/", http.Header{"User-Agent": {program}})
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != want || resp.Header.Get("X-Keelstead-Revision") != "" {
			return fmt.Errorf("%w: a rule of this site should refuse this server and does not", ErrOpen)
		}
	}
	return nil
}

// ErrOpen means that a protected site let in a visitor whom a rule refuses.
var ErrOpen = errors.New("the protection of this site does not work")
