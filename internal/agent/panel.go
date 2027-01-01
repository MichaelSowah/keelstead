// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"os"

	"github.com/keelstead/keelstead/internal/management"
)

// PanelHost is the server's part of the public address of the dashboard.
type PanelHost interface {
	// PublicHost is the name at which the dashboard answers now, or nothing.
	PublicHost() string
	PanelName(string) (string, error)
	OpenPanel(ctx context.Context, domain string, step func(string)) error
	ClosePanel(context.Context) error
	SavePanel(ctx context.Context, user string, hash []byte, networks []string) error
	PanelGuard(context.Context) (management.PanelGuard, error)
	ManagementPanel(context.Context) (management.Panel, error)
	// PanelPreviews reports whether the names below the address lead here too.
	PanelPreviews(ctx context.Context, domain string) bool
}

// EndPublicSessions signs everybody out who signed in at the public address. It
// has its own connection to the queue, so the terminal can use it without the
// agent. An older queue knows no such sessions. event is what root did, or empty.
func EndPublicSessions(ctx context.Context, path, event string) error {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	db, err := queueDB(path, false)
	if err != nil {
		return err
	}
	defer db.Close()
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version < teamSchemaVersion {
		return err
	}
	if _, err = db.ExecContext(ctx, "DELETE FROM sessions WHERE panel<>''"); err != nil || event == "" {
		return err
	}
	return record(ctx, db, localActor, event, "")
}

// panelOf is the public address in the place where a session is saved. The tunnel
// is empty there.
func (a *authenticator) panelOf(host string) string {
	if host == a.authority() {
		return ""
	}
	return host
}
