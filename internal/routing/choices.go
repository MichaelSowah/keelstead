// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/keelstead/keelstead/internal/site"
)

// Each release of a static site with choices has one empty file whose name says
// how it answers, such as .choices/SITE/REVISION/011-index.html.choice. The
// digits stand for the single page, the own page for a missing address and
// addresses without .html. Caddy reads the name once per request, so a switch or
// a rollback between releases with different choices needs no reload.
type choiceMarker struct {
	site, domain string
	revision     int64
	name         string
	// before is the name for a release without choices of its own.
	before string
	unread bool // The loaded rules do not look for it yet.
}

var choiceName = regexp.MustCompile(`^[01]{3}-[A-Za-z0-9_][A-Za-z0-9._-]*[.]choice$`)

func newChoices(s site.Site) choiceMarker {
	name := func(spa, missing, clean bool, index string) string {
		digit := func(on bool) int {
			if on {
				return 1
			}
			return 0
		}
		return fmt.Sprintf("%d%d%d-%s.choice", digit(spa), digit(missing), digit(clean), index)
	}
	now := s.Active.Static
	return choiceMarker{s.ID, s.Domain, s.Revision,
		name(s.SinglePage(s.Active), now.Missing == site.MissingPage, now.Clean, site.IndexFile(s.Active)),
		name(s.SPA, false, false, site.StaticIndexFile), false}
}

// choiceBlock answers from the choices of the release that the live marker
// names. Without its marker the request ends in 503.
//
// Caddy sorts the lines of a handle block by its own order, and those of a route
// block not. The page for a missing address comes last, so a file always wins. It never
// answers with 304 or a part of itself: the browser asked about another address.
// It is not stored either, because the address can have a file tomorrow.
func choiceBlock(root, id, files string) string {
	return fmt.Sprintf(`            @choices file {
                root "%s/{vars.ks_revision}"
                try_files *.choice
            }
            handle @choices {
                route {
                    map {file_match.relative} {spa} {missing} {clean} {index} {
                        ~^/?([01])([01])([01])-(.+)[.]choice$ "${1}" "${2}" "${3}" "${4}"
                    }
                    vars ks_spa {spa}
                    vars ks_missing {missing}
                    vars ks_clean {clean}
                    vars ks_index {index}
%s                    @clean {
                        method GET HEAD
                        vars {vars.ks_clean} 1
                        not path /404
                        not file {path} {path}/{vars.ks_index} {path}/index.html
                        file {path}.html
                    }
                    rewrite @clean {file_match.relative}
                    @navigation {
                        method GET HEAD
                        vars {vars.ks_spa} 1
                        not path_regexp asset [.]|^/(assets|static|_next|_nuxt)(/|$)
                        file {path} {path}/ /{vars.ks_index}
                    }
                    rewrite @navigation {file_match.relative}
                    @missing {
                        method GET HEAD
                        vars {vars.ks_missing} 1
                    }
                    file_server @missing {
                        index {vars.ks_index} index.html index.txt
                        pass_thru
                    }
                    request_header @missing -If-None-Match
                    request_header @missing -If-Modified-Since
                    request_header @missing -Range
                    header @missing Cache-Control no-cache
                    rewrite @missing /404.html
                    file_server @missing {
                        status 404
                    }
                    file_server {
                        index {vars.ks_index} index.html index.txt
                    }
                }
            }
            respond 503
`, filepath.Join(root, ".choices", id), indent(indent(files)))
}

var errChoiceMarker = errors.New("unexpected marker for the choices of a static site")

// checkChoices verifies or prepares the marker of one revision. An aborted
// switch can leave another one under a revision number that is used again.
// Replace that only while the revision is not live, or while the site's rules
// know no choices: such a version went online after the aborted switch.
func (c Caddy) checkChoices(m choiceMarker, create bool) error {
	if !choiceName.MatchString(m.name) {
		return errChoiceMarker
	}
	revision := strconv.FormatInt(m.revision, 10)
	dir := filepath.Dir(c.path)
	for _, part := range []string{"keelstead", ".choices", m.site, revision} {
		dir = filepath.Join(dir, part)
		if err := c.targetDir(dir, create); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if b, err := checked(path); err != nil || len(b) != 0 || !choiceName.MatchString(e.Name()) {
			return errChoiceMarker
		}
		if e.Name() == m.name {
			continue
		}
		if live, err := c.liveRevision(m.domain); err != nil || !create || live == revision && !m.unread {
			return errors.Join(errChoiceMarker, err)
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	path := filepath.Join(dir, m.name)
	if create {
		if err := c.createMarker(path); err != nil && !os.IsExist(err) {
			return err
		}
	}
	if b, err := checked(path); err != nil || len(b) != 0 {
		return errChoiceMarker
	}
	return nil
}
