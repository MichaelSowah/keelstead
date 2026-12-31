// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"errors"
	"os"
	"path/filepath"
)

// Split the address and Host across components to support 253-byte DNS names.
// Only the validated, site-specific binding is materialized. Never select
// a destination from the incoming request or re-resolve an approved name.
// Without sends it is a binding of the first form, see upstreams.go.
type pin struct{ site, digest, scheme, address, host, sends string }

func (c Caddy) checkPin(p pin, create bool) error {
	dir := filepath.Dir(c.path)
	parts := p.parts()
	for i, part := range parts {
		if i >= 4 {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			if len(entries) > 1 || len(entries) == 1 && entries[0].Name() != part {
				return errors.New("unexpected proxy binding")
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
			return errors.New("invalid proxy binding")
		}
	}
	return nil
}
