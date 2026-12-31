// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// Each release of a direct site with folders has one empty file whose location
// names the folder, such as .roots/SITE/REVISION/dist/en/.folder. Caddy reads
// it once per request, so a switch between folders needs no reload.
const folderMarker = ".folder"

type folderRoot struct {
	site, domain string
	revision     int64
	files        string // Bundle served before a proxy, if any.
	folder       string
	unread       bool // The loaded rules do not look for it yet.
}

// folderPatterns covers no folder and every depth a saved name may have.
func folderPatterns(depth int) string {
	patterns := make([]string, 0, depth+1)
	for n := range depth + 1 {
		patterns = append(patterns, strings.Repeat("*/", n)+folderMarker)
	}
	return strings.Join(patterns, " ")
}

// folderBlock selects the folder of the release chosen by the live marker.
// Without a marker the request ends in 503, never in the whole bundle.
func folderBlock(root, id, content string) string {
	return fmt.Sprintf(`            @folder file {
                root "%s/{vars.ks_revision}"
                try_files %s
            }
            handle @folder {
                map {file_match.relative} {folder} {
                    ~^/?(.*?)/?[.]folder$ "${1}"
                }
                vars ks_folder {folder}
%s            }
            respond 503
`, filepath.Join(root, ".roots", id), folderPatterns(site.FolderDepth), content)
}

// filesBlock answers GET and HEAD for an exact regular file of the bundle
// and forwards everything else unchanged. The path must be spelled exactly:
// no empty, dot or backslash segment and no trailing slash. It never lists.
// A WebSocket handshake is also a GET request and always reaches the
// application, even at the path of a file.
func filesBlock(root, id, forward string) string {
	return fmt.Sprintf(`            @folder file {
                root "%[1]s/{vars.ks_revision}"
                try_files %[2]s
            }
            handle @folder {
                map {file_match.relative} {bundle} {folder} {
                    ~^/?([a-f0-9]{64})/?(.*?)/?[.]folder$ "${1}" "${2}"
                    default none ""
                }
                vars ks_files {bundle}
                vars ks_folder {folder}
                @exact {
                    method GET HEAD
                    not {
                        header_regexp Connection (?i)(^|,)[[:space:]]*upgrade[[:space:]]*(,|$)
                        header_regexp Upgrade (?i)(^|,)[[:space:]]*websocket[[:space:]]*(,|$)
                    }
                    vars_regexp {path} ^(/[^/.\\][^/\\]*)+$
                    file {
                        root "%[3]s/{vars.ks_files}/public/{vars.ks_folder}"
                        try_files {path}
                    }
                }
                handle @exact {
                    root * "%[3]s/{vars.ks_files}/public/{vars.ks_folder}"
                    header X-Keelstead-Revision {vars.ks_revision}
                    file_server
                }
                handle {
%[4]s                }
            }
            respond 503
`, filepath.Join(root, ".roots", id), folderPatterns(site.FolderDepth+1), filepath.Join(static.Root, id), indent(indent(forward)))
}

func (c Caddy) liveRevision(domain string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(c.path), "keelstead", domain))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(entries) > 1 {
		return "", errors.New("unexpected route directory contents")
	}
	if len(entries) == 0 {
		return "", nil
	}
	return markerRevision(entries[0].Name()), nil
}

func markerRevision(name string) string {
	name = strings.TrimSuffix(name, ".live")
	return name[strings.LastIndex(name, "-")+1:]
}

var errFolderMarker = errors.New("unexpected folder marker")

// checkRoot verifies or prepares the marker of one revision. An aborted
// switch can leave another folder under a revision number that is used
// again. Replace that only while the revision is not live, or while the site's
// rules know no folder: such a version went online after the aborted switch.
func (c Caddy) checkRoot(r folderRoot, create bool) error {
	revision := strconv.FormatInt(r.revision, 10)
	err := c.writeRoot(r, revision, create)
	if !create || !errors.Is(err, errFolderMarker) {
		return err
	}
	live, e := c.liveRevision(r.domain)
	if e != nil || live == revision && !r.unread {
		return errors.Join(err, e)
	}
	dir := filepath.Join(filepath.Dir(c.path), "keelstead", ".roots", r.site, revision)
	if e = c.staleRoot(dir, 0); e != nil {
		return errors.Join(err, e)
	}
	if e = os.RemoveAll(dir); e != nil {
		return e
	}
	return c.writeRoot(r, revision, true)
}

func (c Caddy) writeRoot(r folderRoot, revision string, create bool) error {
	dir := filepath.Dir(c.path)
	parts := []string{"keelstead", ".roots", r.site, revision}
	fixed := len(parts)
	if r.files != "" {
		if _, err := static.Directory(static.Root, r.site, r.files); err != nil {
			return err
		}
		parts = append(parts, r.files)
	}
	if r.folder != "" && r.folder != "." {
		if err := site.ValidFolder(r.folder); err != nil {
			return err
		}
		parts = append(parts, strings.Split(r.folder, "/")...)
	}
	parts = append(parts, folderMarker)
	for i, part := range parts {
		if i >= fixed {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			if len(entries) > 1 || len(entries) == 1 && entries[0].Name() != part {
				return errFolderMarker
			}
		}
		dir = filepath.Join(dir, part)
		if i < len(parts)-1 {
			if err := c.targetDir(dir, create); err != nil {
				return err
			}
			continue
		}
		if create {
			if err := c.createMarker(dir); err != nil && !os.IsExist(err) {
				return err
			}
		}
		if b, err := checked(dir); err != nil || len(b) != 0 {
			return errors.New("invalid folder marker")
		}
	}
	return nil
}

// staleRoot accepts only what writeRoot creates, complete or not.
func (c Caddy) staleRoot(dir string, depth int) error {
	if err := c.targetDir(dir, false); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) > 1 || depth > site.FolderDepth+1 {
		return errFolderMarker
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.IsDir() {
			return c.staleRoot(path, depth+1)
		}
		if b, err := checked(path); err != nil || len(b) != 0 || e.Name() != folderMarker {
			return errFolderMarker
		}
	}
	return nil
}

// markerStep returns the state between two configurations when a live site
// gets its first folder or its first choices, also those of a proxy: the new rules with every current
// target. Moving the marker first would let the old rules publish the whole new
// bundle, or answer without the choices.
func markerStep(from, to Config) (Config, bool) {
	step := to
	step.Targets, step.pins = from.Targets, maps.Clone(from.pins)
	step.roots, step.choices = map[string]folderRoot{}, map[string]choiceMarker{}
	maps.Copy(step.roots, from.roots)
	maps.Copy(step.choices, from.choices)
	needed := false
	// A host restore loads rules for releases that do not move.
	moving := func(domain string) (int64, bool) {
		current := from.Targets[domain]
		if current == "" || current == to.Targets[domain] {
			return 0, false
		}
		revision, err := strconv.ParseInt(markerRevision(current), 10, 64)
		return revision, err == nil
	}
	for domain, r := range to.roots {
		if _, ok := from.roots[domain]; ok {
			continue
		}
		if revision, ok := moving(domain); ok {
			step.roots[domain] = folderRoot{r.site, domain, revision, "", "", true}
			needed = true
		}
	}
	for domain, m := range to.choices {
		if _, ok := from.choices[domain]; ok {
			continue
		}
		if revision, ok := moving(domain); ok {
			step.choices[domain] = choiceMarker{m.site, domain, revision, m.before, m.before, true}
			needed = true
		}
	}
	for domain, p := range to.pins {
		old, ok := from.pins[domain]
		if _, moves := moving(domain); ok && moves && old.sends == "" && p.sends != "" {
			step.pins[domain] = old.choices("")
			needed = true
		}
	}
	return step, needed
}

func indent(block string) string {
	lines := strings.SplitAfter(strings.TrimSuffix(block, "\n"), "\n")
	return "    " + strings.Join(lines, "    ") + "\n"
}
