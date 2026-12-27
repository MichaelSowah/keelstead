// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"context"
	"errors"
)

// ErrRejected means that Caddy cannot use a configuration.
var ErrRejected = errors.New("Caddy does not accept this configuration")

var errTried = errors.New("only a check")

// Try lets Caddy check the complete file with this configuration. It changes
// nothing that Caddy uses. Caddy itself may create an empty access log.
func (c Caddy) Try(ctx context.Context, to Config) error {
	m, err := readManagement(c.policy)
	if err != nil {
		return err
	}
	err = replace(c.path, m.render(to).File, 0644, func(path string) error {
		if err := c.validate(ctx, path); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrRejected
		}
		return errTried
	})
	if err == errTried {
		return nil
	}
	return err
}
