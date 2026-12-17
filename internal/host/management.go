// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
)

var ErrAPIWarning = errors.New("management API needs attention")

func managementHealth() Check {
	check := Check{Name: "Optional management listener"}
	state, err := routing.ReadManagement()
	if err == nil {
		switch {
		case state.Pending:
			err = errors.New("interrupted toggle; run keelstead api disable")
		case state.Enabled():
			if err = management.CheckSockets(); err == nil {
				_, err = state.Probe(context.Background())
			}
		default:
			if err = routing.PortAvailable(); err == nil {
				if _, e := os.Stat("/etc/systemd/system/keelstead-api.socket"); e == nil {
					_, err = management.CheckParts()
				}
			}
		}
	}
	if err != nil {
		check.Err = fmt.Errorf("%w: %v", ErrAPIWarning, err)
	}
	return check
}

func apiSocket(ctx context.Context, on bool) error {
	action := "disable"
	if on {
		action = "enable"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := helper.Command(ctx, "/usr/bin/systemctl", action, "--now", "keelstead-api.socket").Run(); err != nil {
		return fmt.Errorf("cannot %s keelstead-api.socket", action)
	}
	return nil
}

// Complete a pending toggle before the next writer computes customer routes.
// Neither management service health nor management account lookup is a
// prerequisite for removing the listener from the startup file.
func recoverAPI(ctx context.Context, db *inventory.Store, h inventory.Server) error {
	state, err := routing.ReadManagement()
	if err != nil || !state.Pending {
		return err
	}
	items, err := db.Sites()
	if err != nil {
		return err
	}
	base, err := routing.Render(items)
	if err != nil {
		return err
	}
	if err = routing.System().Toggle(ctx, base, h.ID, false, nil); err != nil {
		return err
	}
	_ = apiSocket(ctx, false)
	return nil
}

func ToggleAPI(ctx context.Context, on bool) (string, error) {
	var message string
	err := Sites().inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		state, err := routing.ReadManagement()
		if err != nil {
			return err
		}
		if on && !state.Enabled() {
			if err = routing.PortAvailable(); err != nil {
				return err
			}
			if _, err = management.CheckParts(); err != nil {
				return err
			}
			if err = probe("/usr/bin/systemctl", "is-active", "--quiet", "keelstead-agent.service"); err != nil {
				return err
			}
		}
		if err = requireSettled(db); err != nil {
			return err
		}
		items, err := db.Sites()
		if err != nil {
			return err
		}
		base, err := routing.Render(items)
		if err != nil {
			return err
		}
		router := routing.System()
		if err = router.Toggle(ctx, base, h.ID, on, func(ctx context.Context) error { return apiSocket(ctx, true) }); err != nil {
			recovery, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			return errors.Join(err, recoverAPI(recovery, db, h))
		}
		if !on {
			message = "Management listener disabled."
			if state.Enabled() {
				return apiSocket(ctx, false)
			}
			return nil
		}
		target := routing.Management{ID: h.ID}
		if !state.Enabled() {
			// Wait for the independent agent listener, then probe end-to-end.
			until := time.Now().Add(10 * time.Second)
			for time.Now().Before(until) && ctx.Err() == nil {
				if err = management.CheckSockets(); err == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		var fingerprint string
		if err == nil {
			fingerprint, err = target.Probe(ctx)
		}
		if err != nil {
			if state.Enabled() {
				return err
			}
			recovery, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			return errors.Join(err, router.Toggle(recovery, base, h.ID, false, nil), apiSocket(recovery, false))
		}
		message = fmt.Sprintf("Management probe %s (inert, no login)\nCaddy root SHA-256 %s", target.URL(), fingerprint)
		return nil
	})
	return message, err
}
