// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package static

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// outputs are the folders in which the usual tools put a finished site.
var outputs = []string{".", "dist", "build", "out", "public", "_site", "docs"}

const (
	maxPage   = 2 << 20 // of a start page that is read for its scripts
	maxSearch = 8 << 20 // of a file that is searched for secrets
	maxHTML   = 500     // pages that a folder names
)

// PublicFolder is a finished site among checked files. HTML has the pages at its
// top, which can be the index file. SPA is a suggestion.
type PublicFolder struct {
	Path   string
	HTML   []string
	SPA    bool
	Digest string
}

// Found is what checked files have for a static site. The other lists are
// warnings about the files of these folders, with names from the project.
type Found struct {
	Folders                                                 []PublicFolder
	LeftOut, SourceMaps, MissingScripts, Secrets, Localhost []string
}

// Find looks for finished sites. A project that was not built has none, and one
// refused file in a finished site refuses all files. It looks in these folders,
// or in the usual ones.
func Find(ctx context.Context, files fs.FS, list tree.List, folders ...string) (f Found, err error) {
	if len(folders) == 0 {
		folders = outputs
	}
	project := ""
	searched := map[string]bool{}
	for _, folder := range folders {
		start := path.Join(folder, site.StaticIndexFile)
		if !hasText(list, start) {
			continue
		}
		page, err := readPart(files, start, maxPage)
		if err != nil {
			return f, err
		}
		if unbuilt(files, folder, page) {
			project = start
			continue
		}
		m, err := Sent(list, folder)
		if err != nil {
			var bad *Refused
			if errors.As(err, &bad) {
				bad.Path = path.Join(folder, bad.Path)
			}
			return f, err
		}
		scripts, missing := ownScripts(page, folder, m)
		f.Folders = append(f.Folders, PublicFolder{Path: folder, HTML: pagesOf(m), SPA: scripts && pages(m) == 1, Digest: m.Digest()})
		f.MissingScripts = append(f.MissingScripts, missing...)
		for _, v := range localAddress.FindAllStringSubmatch(page, 20) {
			f.Localhost = append(f.Localhost, v[1])
		}
		for _, name := range m.LeftOut() {
			f.LeftOut = append(f.LeftOut, path.Join(folder, name))
		}
		for _, e := range m.Files {
			name := path.Join(folder, e.Path)
			if searched[name] {
				continue // "." has the files of every other folder too.
			}
			searched[name] = true
			if sourceMap.MatchString(name) {
				f.SourceMaps = append(f.SourceMaps, name)
			}
			if err = ctx.Err(); err != nil {
				return f, err
			}
			secret, err := hasSecret(files, name)
			if err != nil {
				return f, err
			}
			if secret {
				f.Secrets = append(f.Secrets, name)
			}
		}
	}
	for _, names := range []*[]string{&f.LeftOut, &f.MissingScripts, &f.Localhost} {
		slices.Sort(*names)
		*names = slices.Compact(*names)
	}
	if len(f.Folders) == 0 {
		return f, &Refused{project, site.StaticProject}
	}
	return f, nil
}

func hasText(list tree.List, name string) bool {
	at, ok := slices.BinarySearchFunc(list.Entries, name, func(e tree.Entry, name string) int { return strings.Compare(e.Path, name) })
	return ok && list.Entries[at].Kind == "" && list.Entries[at].Bytes > 0
}

func readPart(files fs.FS, name string, limit int64) (string, error) {
	f, err := files.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	return string(data), err
}

var (
	comment      = regexp.MustCompile(`(?s)<!--.*?-->`)
	scriptSource = regexp.MustCompile(`(?is)<script\b[^>]*?\ssrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	baseAddress  = regexp.MustCompile(`(?is)<base\b[^>]*?\shref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	localAddress = regexp.MustCompile(`(?i)\b((?:https?|wss?)://(?:localhost|127[.]0[.]0[.]1|\[::1\])(?::[0-9]{1,5})?)(?:[^a-z0-9.:-]|$)`)
	sourceMap    = regexp.MustCompile(`(?i)[.](?:m?js|cjs|css)[.]map$`)
	// Files that a tool still has to translate, and marks that it replaces.
	sourceFile = regexp.MustCompile(`(?i)[.](?:m?tsx?|jsx|vue|svelte|astro)$`)
	template   = regexp.MustCompile(`%PUBLIC_URL%|<%=\s*(?:BASE_URL|htmlWebpackPlugin)`)
)

func values(re *regexp.Regexp, page string) (list []string) {
	for _, v := range re.FindAllStringSubmatch(page, 1000) {
		list = append(list, strings.TrimSpace(v[1]+v[2]+v[3]))
	}
	return
}

// unbuilt reports the start page of a project that a tool must build first. No
// browser can run what it names.
func unbuilt(files fs.FS, folder, page string) bool {
	page = comment.ReplaceAllString(page, "")
	if template.MatchString(page) {
		return true
	}
	source := false
	for _, v := range values(scriptSource, page) {
		name, _, _ := strings.Cut(v, "?")
		if strings.Contains(name, "//") {
			continue
		}
		if sourceFile.MatchString(name) {
			return true
		}
		source = source || strings.HasPrefix(strings.TrimLeft(name, "./"), "src/")
	}
	if !source {
		return false
	}
	raw, err := readPart(files, path.Join(folder, "package.json"), maxPage)
	var project struct {
		Scripts map[string]any `json:"scripts"`
	}
	return err == nil && json.Unmarshal([]byte(raw), &project) == nil && project.Scripts["build"] != nil
}

// ownScripts reports whether the start page has scripts of this site, and names
// those that are not in the folder.
func ownScripts(page, folder string, m Manifest) (own bool, missing []string) {
	page = comment.ReplaceAllString(page, "")
	// The name of the site does not matter here.
	home := &url.URL{Scheme: "https", Host: "site.invalid", Path: "/"}
	base := home
	if v := values(baseAddress, page); len(v) > 0 {
		if at, err := home.Parse(v[0]); err == nil {
			base = at
		}
	}
	has := map[string]bool{}
	for _, e := range m.Files {
		has[e.Path] = true
	}
	for _, v := range values(scriptSource, page) {
		at, err := base.Parse(v)
		if err != nil || at.Host != home.Host || at.Scheme != home.Scheme || at.Path == "" {
			continue
		}
		own = true
		if name := strings.TrimPrefix(path.Clean(at.Path), "/"); !has[name] {
			missing = append(missing, path.Join(folder, name))
		}
	}
	return
}

func pages(m Manifest) (n int) {
	for _, e := range m.Files {
		if ext := strings.ToLower(path.Ext(e.Path)); ext == ".html" || ext == ".htm" {
			n++
		}
	}
	return
}

// pagesOf lists the files at the top that can be the index file, first the two
// with a meaning of their own.
func pagesOf(m Manifest) []string {
	list := []string{site.StaticIndexFile}
	if m.FileAt("", site.MissingPage) != "" {
		list = append(list, site.MissingPage)
	}
	for _, e := range m.Files {
		if len(list) < maxHTML && e.Bytes > 0 && !slices.Contains(list[:min(len(list), 2)], e.Path) && site.ValidIndex(e.Path) {
			list = append(list, e.Path)
		}
	}
	return list
}

// Pages lists the files that can be the index file of a stored version.
func (m Manifest) Pages(folder string) []string {
	if folder != "" && folder != "." {
		var inside Manifest
		for _, e := range m.Files {
			if name, ok := strings.CutPrefix(e.Path, folder+"/"); ok {
				e.Path = name
				inside.Files = append(inside.Files, e)
			}
		}
		m = inside
	}
	list := pagesOf(m)
	if m.FileAt("", site.StaticIndexFile) == "" {
		list = list[1:]
	}
	return list
}

var (
	secretName = regexp.MustCompile(`(?i)^(?:(?:secrets?|credentials?|service[-_]?account.*|.*firebase-adminsdk.*)[.](?:json|ya?ml|toml|ini|txt)|.*[.](?:kdbx|jks|keystore|ovpn))$`)
	searchable = regexp.MustCompile(`(?i)[.](?:m?js|cjs|json|map|html?|txt|md|xml|ya?ml|toml|ini|conf|csv)$`)
	// A library can name the first line of a key, so the key itself must follow.
	secretText = regexp.MustCompile(`PRIVATE KEY-----(?:\\[rn]|\s)+[A-Za-z0-9+/=]{40}|\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\b[sr]k_live_[0-9A-Za-z]{16}|\bgh[pousr]_[0-9A-Za-z]{36}|\bgithub_pat_[0-9A-Za-z_]{40}|\bxox[abprs]-[0-9A-Za-z-]{20}|\bsk-ant-[0-9A-Za-z_-]{20}|"type"\s*:\s*"service_account"`)
)

// hasSecret finds what looks like a password or key that belongs on a server.
func hasSecret(files fs.FS, name string) (bool, error) {
	if secretName.MatchString(path.Base(name)) {
		return true, nil
	}
	if !searchable.MatchString(name) {
		return false, nil
	}
	text, err := readPart(files, name, maxSearch)
	return err == nil && secretText.MatchString(text), err
}
