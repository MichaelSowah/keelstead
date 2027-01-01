// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"io"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// wordpressNoAdministrator says that WordPress has no administrator of the name
// that the site was made with.
const wordpressNoAdministrator = agent.Refusal("wordpress_no_administrator")

// setPassword reads it from its input. WordPress ends every login of that person,
// because a login depends on the password. Its login page also compares the escaped
// password, so that is what counts.
const setPassword = `set -u
export administrator="$1"
exec wp --path=/app --skip-plugins --skip-themes eval '
	$user = get_user_by("login", (string) getenv("administrator"));
	if (!$user || !user_can($user, "manage_options")) exit(13);
	$password = wp_slash(rtrim((string) fgets(STDIN), "\n"));
	if (strlen($password) < 12) exit(1);
	wp_set_password($password, $user->ID);
	exit(wp_check_password($password, get_user_by("login", $user->user_login)->user_pass) ? 0 : 1);' >/dev/null 2>&1
`

// ownWordPress reports one whose files Keelstead brings, in either mode.
func ownWordPress(s site.Site) bool {
	return s.WordPress.Mode == wordpress.Standard || s.WordPress.Mode == wordpress.Managed
}

func (m SiteManager) wordpressPlan(db *inventory.Store, s site.Site, b agent.Binding, p management.DeploymentPlan, op string, in management.Selection) (management.DeploymentPlan, error) {
	switch {
	case !ownWordPress(s) || op == management.WordPressUpdates && (in.Updates == nil || s.EnvironmentName != "production"):
		return p, agent.Refusal("invalid")
	case op == management.WordPressPassword && !in.WithToken:
		return p, agent.Refusal("draft_expired")
	}
	if op == management.WordPressPassword {
		if s.Revision == 0 {
			return p, agent.Refusal("deployment_required")
		}
		if c, err := db.OpenChange(s.ID); err != nil {
			return p, err
		} else if c.ID != "" {
			return p, agent.Refusal("setup_pending")
		}
	}
	p.Scope = s.EnvironmentName
	p.Plan = planHash("wordpress/v1", op, b.Server, b.Inventory, s.ID, s.Revision, s.WordPress, in.Updates)
	return p, nil
}

func (m SiteManager) wordpressRequest(ctx context.Context, r agent.Request) agent.Result {
	err := m.updateSite(ctx, r.Domain, false, func(db *inventory.Store, s site.Site) error {
		if r.Operation == management.WordPressUpdates {
			return db.SaveWordPressUpdates(s, *r.Selection.Updates)
		}
		return m.setAdministratorPassword(ctx, db, s, r.Selection.Secret)
	})
	if err != nil {
		return deploymentRefusal(err)
	}
	return agent.Result{State: agent.Success, Info: "complete"}
}

func (m SiteManager) setAdministratorPassword(ctx context.Context, db *inventory.Store, s site.Site, password []byte) error {
	if len(password) == 0 {
		return agent.Refusal("draft_expired") // The agent was started again meanwhile.
	}
	if management.PasswordRule(string(password)).Code != "" {
		return agent.Refusal("invalid")
	}
	line := append(append(make([]byte, 0, len(password)+1), password...), '\n')
	defer clear(line)
	err := m.wordpressRun(ctx, db, s, nil, line, io.Discard, wordpressShell(setPassword, s.WordPress.Administrator))
	if status := commandStatus(0); errors.As(err, &status) && status == 13 {
		return wordpressNoAdministrator
	}
	if err != nil {
		return err
	}
	return db.WordPressPassword(s)
}
