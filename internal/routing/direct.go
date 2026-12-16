// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"fmt"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/static"
)

// Bind a literal directory or pinned address and the same revision in one
// validated Caddyfile. There are no per-request inventory or DNS lookups.
func directBlock(s site.Site, address, options string) (string, error) {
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
	if o.Validate(s.Domain) != nil || s.Active.Digest != o.Digest(s.Health) {
		return "", errors.New("invalid proxy artifact")
	}
	u, _ := site.OriginURL(o.URL)
	head += fmt.Sprintf("    reverse_proxy %s {\n        header_up Host %s\n        header_down X-Keelstead-Revision %d\n", o.Address, u.Host, s.Revision)
	if strings.HasPrefix(o.URL, "https://") {
		head += fmt.Sprintf("        transport http {\n            tls\n            tls_server_name %s\n        }\n", u.Host)
	}
	return head + "    }\n}\n", nil
}
