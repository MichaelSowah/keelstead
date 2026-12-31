// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// Reproduce only the exact old managed Caddyfile for migration.
func literalBlock(s site.Site, address, options string) (string, error) {
	if err := s.Spec.Validate(); err != nil {
		return "", err
	}
	head := fmt.Sprintf("\nhttps://%s {\n%s", address, options)
	if s.Stopped {
		return head + "    respond 503\n}\n", nil
	}
	if s.Type == "static" {
		dir, err := static.Directory(static.Root, s.ID, s.Active.Digest)
		if err != nil {
			return "", err
		}
		head += fmt.Sprintf("    root * %s/public\n    header X-Keelstead-Revision %d\n", dir, s.Revision)
		if s.SPA {
			// Extensionless browser routes may fall back. Never turn a missing
			// script, stylesheet or a path in the asset directories into HTML.
			head += `    @navigation {
        method GET HEAD
        not path_regexp asset [.]|^/(assets|static|_next|_nuxt)(/|$)
        file {path} {path}/ /index.html
    }
    rewrite @navigation {file_match.relative}
`
		}
		return head + "    file_server\n}\n", nil
	}
	o := s.Active.Origin
	if s.ValidForward(s.Active, s.Health) != nil {
		return "", errors.New("invalid proxy artifact")
	}
	u, _ := site.OriginURL(o.URL)
	head += fmt.Sprintf("    reverse_proxy %s {\n        header_up Host %s\n        header_down X-Keelstead-Revision %d\n", o.Address, u.Host, s.Revision)
	if strings.HasPrefix(o.URL, "https://") {
		head += fmt.Sprintf("        transport http {\n            tls\n            tls_server_name %s\n        }\n", u.Host)
	}
	return head + "    }\n}\n", nil
}

// The first file matcher selects one immutable release per request. Freeze
// both values before SPA rewrites or pin lookups replace file_match.relative.
func (cfg *Config) directApplication(s site.Site, root, more string) (string, error) {
	id, err := uuid.Parse(s.ID)
	if err != nil || id.String() != s.ID {
		return "", errors.New("invalid route identity")
	}
	if !s.Stopped {
		cfg.Targets[s.Domain] = fmt.Sprintf("%s-%d.live", s.Active.Digest, s.Revision)
	}
	head := fmt.Sprintf(`    @live file {
        root "%s"
        try_files *.live *.live *.live
    }
    handle @live {
        route {
            map {file_match.relative} {release} {revision} {
                ~^/?([a-f0-9]+)-([0-9]+)[.]live$ ${1} ${2}
            }
            vars ks_digest {release}
            vars ks_revision {revision}
`, filepath.Join(root, s.Domain))
	const tail = `        }
    }
    respond 503
`
	if s.Type == "static" {
		folder := ""
		if s.HasFolders() {
			folder = "/{vars.ks_folder}"
		}
		files := fmt.Sprintf(`            root * "%s/{vars.ks_digest}/public%s"
            header X-Keelstead-Revision {vars.ks_revision}
`, filepath.Join(static.Root, s.ID), folder)
		if s.HasChoices() {
			files = choiceBlock(root, s.ID, files)
			if !s.Stopped {
				cfg.choices[s.Domain] = newChoices(s)
			}
		} else if s.SPA {
			files += `            @navigation {
                method GET HEAD
                not path_regexp asset [.]|^/(assets|static|_next|_nuxt)(/|$)
                file {path} {path}/ /index.html
            }
            rewrite @navigation {file_match.relative}
`
		}
		if !s.HasChoices() {
			files += "            file_server\n"
		}
		if !s.HasFolders() {
			return head + files + tail, nil
		}
		if !s.Stopped {
			cfg.roots[s.Domain] = folderRoot{s.ID, s.Domain, s.Revision, "", s.Active.Folder, false}
		}
		return head + folderBlock(root, s.ID, indent(files)) + tail, nil
	}
	if !s.Stopped {
		p, err := newPin(s)
		if err != nil {
			return "", err
		}
		cfg.pins[s.Domain] = p
	}
	// A pin is immutable even after the marker changes. A request that has
	// already selected a release must be able to finish against that origin.
	forward := pinnedBlocks(root, s.ID, more)
	if s.HasForwards() {
		forward = forwardBlocks(root, s.ID, more)
	}
	if !s.HasFolders() {
		return head + forward + tail, nil
	}
	if !s.Stopped {
		cfg.roots[s.Domain] = folderRoot{s.ID, s.Domain, s.Revision, s.Active.Files, s.Active.Folder, false}
	}
	return head + filesBlock(root, s.ID, forward) + tail, nil
}

// pinnedBlocks is for proxies from before the choices.
func pinnedBlocks(root, id, more string) string {
	forward := ""
	for _, scheme := range []string{"http", "https"} {
		forward += fmt.Sprintf(`            @%[1]sOrigin file {
                root "%[2]s/{vars.ks_digest}/%[1]s"
                try_files */*
            }
            handle @%[1]sOrigin {
                map {file_match.relative} {dial} {authority} {
                    ~^/?([0-9.:]+)/([a-z0-9.:-]+)$ ${1} ${2}
                }
                reverse_proxy {dial} {
                    header_up Host {authority}
                    header_down X-Keelstead-Revision {vars.ks_revision}
%[3]s`, scheme, filepath.Join(root, ".pins", id), proxyLine(5, more))
		if scheme == "https" {
			// Never reuse TLS connections across names sharing an IP.
			forward += `                    transport http {
                        tls
                        tls_server_name {authority}
                        keepalive off
                    }
`
		}
		forward += "                }\n            }\n"
	}
	return forward + "            respond 503\n"
}
