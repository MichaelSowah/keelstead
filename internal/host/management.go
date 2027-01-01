// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/routing"
)

var ErrAPIWarning = errors.New("management API needs attention")

func checkEnabledSockets(check func() error) error {
	if err := check(); err != nil {
		return fmt.Errorf("management sockets unavailable, run keelstead api disable before enabling again: %w", err)
	}
	return nil
}

func loginHealth(a *agent.Admin, err error, helper error) error {
	if helper != nil {
		helper = errors.New("password helper stopped, run systemctl start keelstead-password.socket")
	}
	if err == nil {
		defer a.Close()
		if err = a.Ready(context.Background()); err == nil && !a.Enabled(context.Background()) {
			err = errors.New("operator access not enabled, run keelstead api enable")
		}
	}
	return errors.Join(err, helper)
}

func managementHealth() Check {
	check := Check{Name: "Optional management listener"}
	state, err := routing.ReadManagement()
	if err == nil {
		switch {
		case state.Pending:
			err = errors.New("interrupted toggle; run keelstead api disable")
		case state.Enabled():
			if err = checkEnabledSockets(management.CheckSockets); err == nil {
				_, err = state.Probe(context.Background())
				a, e := OperatorAdmin()
				err = errors.Join(err, loginHealth(a, e, probe("/usr/bin/systemctl", "is-active", "--quiet", "keelstead-password.socket")))
			}
		default:
			if err = errors.Join(routing.PortAvailable(), checkAPIOff(context.Background())); err == nil {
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

const (
	socketUnit  = "keelstead-api.socket"
	serviceUnit = "keelstead-api.service"
)

func offUnitStatus(unit, output string) error {
	fields := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		k, v, _ := strings.Cut(line, "=")
		fields[k] = v
	}
	active, file := fields["ActiveState"], fields["UnitFileState"]
	if active == "inactive" || active == "failed" {
		switch file {
		case "disabled", "masked", "masked-runtime", "static", "indirect":
			return nil
		case "":
			if fields["LoadState"] == "not-found" {
				return nil
			}
		}
	}
	return fmt.Errorf("policy off but %s is %s/%s; run keelstead api disable", unit, active, file)
}

func checkAPIOff(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var problems []error
	for _, unit := range []string{socketUnit, serviceUnit} {
		b, err := helper.Command(ctx, "/usr/bin/systemctl", "show", "-p", "LoadState,ActiveState,UnitFileState", unit).Output()
		if err != nil {
			return fmt.Errorf("cannot inspect %s: %w", unit, err)
		}
		problems = append(problems, offUnitStatus(unit, string(b)))
	}
	return errors.Join(problems...)
}

func apiSocket(ctx context.Context, on bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if on {
		if err := helper.Command(ctx, "/usr/bin/systemctl", "enable", "--now", socketUnit).Run(); err != nil {
			return fmt.Errorf("cannot enable %s: %w", socketUnit, err)
		}
		return nil
	}
	// An interrupted disable may have committed the off policy before
	// systemd finished. Inspect both units even on an apparently idle host.
	if checkAPIOff(ctx) == nil {
		return nil
	}
	var problems []error
	for _, args := range [][]string{{"stop", socketUnit, serviceUnit}, {"disable", socketUnit, serviceUnit}, {"disable", "--runtime", socketUnit, serviceUnit}} {
		if err := helper.Command(ctx, "/usr/bin/systemctl", args...).Run(); err != nil {
			problems = append(problems, fmt.Errorf("cannot %s API units: %w", args[0], err))
		}
	}
	return errors.Join(append(problems, checkAPIOff(ctx))...)
}

// A management repair never advances a customer journal. In addition to the
// committed file, recognize the exact render that an interrupted rename may
// have published. Live markers and all customer bytes stay in place.
func disableRoutes(ctx context.Context, db *inventory.Store, h inventory.Server, toggle func(context.Context, routing.Config, string, bool, func(context.Context) error, ...routing.Config) error) error {
	items, err := db.Sites()
	if err != nil {
		return err
	}
	base, err := routing.Render(items)
	if err != nil {
		return err
	}
	pending, err := pendingManagementRoute(db)
	if err != nil {
		return err
	}
	return toggle(ctx, base, h.ID, false, nil, pending...)
}

func pendingManagementRoute(db *inventory.Store) ([]routing.Config, error) {
	if e, err := db.PendingRouteEdit(); err != nil {
		return nil, err
	} else if e.ID != "" {
		if e.Before.Domain != e.After.Domain {
			p, err := db.PendingRoute()
			if err != nil {
				return nil, err
			}
			_, _, kept, _, err := moveRoutes(db, e, p)
			return []routing.Config{kept}, err
		}
		s, err := editedSite(db, e)
		if err != nil {
			return nil, err
		}
		old := s
		s.Domain, s.Route = e.After.Domain, e.After.Route
		_, next, err := renderChange(db, s)
		known := []routing.Config{next}
		if back := returningNames(old, s); err == nil && len(back) > 0 {
			var between routing.Config
			between, err = renderReturning(db, back)
			known = append(known, between)
		}
		return known, err
	}
	if p, err := db.PendingRoute(); err != nil {
		return nil, err
	} else if p.ID != "" && (p.Step == "switching" || p.Address != "") {
		s, err := db.Site(p.Domain)
		if err != nil {
			return nil, err
		}
		if p.Step == "draining" {
			open, _, err := previewRoutes(db, p, s)
			return []routing.Config{open}, err
		}
		if s.Candidate.ID != p.CandidateID || s.Revision+1 != p.Revision {
			return nil, errors.New("inconsistent route journal")
		}
		_, next, _, err := configsAs(db, s, p.Address, p.Mode)
		return []routing.Config{next}, err
	}
	var domain string
	var stopped, retiring bool
	if p, err := db.PendingPower(); err != nil {
		return nil, err
	} else if p.ID != "" {
		domain, stopped = p.Domain, p.Operation == "site.stop"
	} else if r, err := db.PendingRetirement(); err != nil {
		return nil, err
	} else if r.ID != "" {
		domain, retiring = r.Domain, true
	} else {
		return nil, nil
	}
	s, err := db.Site(domain)
	if err != nil {
		return nil, err
	}
	if retiring {
		s.Revision = 0
	} else {
		s.Stopped = stopped
	}
	_, next, err := renderChange(db, s)
	return []routing.Config{next}, err
}

// Complete a pending toggle before the next writer computes customer routes.
// Neither management service health nor management account lookup is a
// prerequisite for removing the listener from the startup file.
func recoverAPI(ctx context.Context, db *inventory.Store, h inventory.Server) error {
	state, err := routing.ReadManagement()
	if err != nil || !state.Pending {
		return err
	}
	return errors.Join(apiSocket(ctx, false), disableRoutes(ctx, db, h, routing.System().Toggle), disableAccess(ctx))
}

// An offline operator takes the agent singleton lock. Online controls
// serialize with the running agent through SQLite and the account generation.
func LocalOperator() (*agent.Admin, func(), error) {
	if err := Supported(); err != nil {
		return nil, nil, err
	}
	dir := production.run
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, nil, err
	}
	if err := private(dir, true); err != nil {
		return nil, nil, err
	}
	guard, err := lock(dir)
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil, err
	}
	release := func() {
		if guard != nil {
			guard.Close()
		}
	}
	a, err := OperatorAdmin()
	if err != nil {
		release()
		return nil, nil, err
	}
	return a, func() { a.Close(); release() }, nil
}

func OperatorAdmin() (*agent.Admin, error) {
	if err := Supported(); err != nil {
		return nil, err
	}
	if err := private(production.data, true); err != nil {
		return nil, err
	}
	return agent.OpenAdmin(filepath.Join(production.data, "queue.db"))
}

func adminEnabled(ctx context.Context) bool {
	a, err := OperatorAdmin()
	if err != nil {
		return true
	}
	defer a.Close()
	return a.Enabled(ctx)
}

func disableAccess(ctx context.Context) error {
	if err := private(production.data, true); err != nil {
		return err
	}
	return agent.DisableAccess(ctx, filepath.Join(production.data, "queue.db"))
}

// reachListener gives Caddy time to make the certificate of the dashboard's
// address. It does so in the background, after a reload has returned.
func reachListener(ctx context.Context, probe func(context.Context) (string, error)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		fingerprint, err := probe(ctx)
		if err == nil {
			return fingerprint, nil
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func ToggleAPI(ctx context.Context, on bool) (string, error) {
	if !on {
		if err := Supported(); err != nil {
			return "", err
		}
		// Close the public path before admission. Recheck under the writer
		// in case an earlier enable was finishing while we waited.
		stopErr := apiSocket(ctx, false)
		revokeErr := disableAccess(ctx)
		err := Sites().inventoryContext(asCaller(ctx, apiDisable), true, func(db *inventory.Store, h inventory.Server) error {
			shutdown := errors.Join(apiSocket(ctx, false), disableRoutes(ctx, db, h, routing.System().Toggle))
			if shutdown == nil {
				shutdown = Sites().recoverPanel(ctx, db, h)
			}
			// Revoke under the writer too if a concurrent enable committed.
			if revokeErr != nil || adminEnabled(ctx) {
				revokeErr = disableAccess(ctx)
			}
			return shutdown
		})
		if err = errors.Join(stopErr, err, revokeErr); err != nil {
			return "", err
		}
		return "Management listener disabled.", nil
	}
	var message string
	err := Sites().inventoryContext(ctx, true, func(db *inventory.Store, h inventory.Server) error {
		state, err := routing.ReadManagement()
		if err != nil {
			return err
		}
		if state.Enabled() {
			if err = checkEnabledSockets(management.CheckSockets); err != nil {
				return err
			}
		} else {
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
		if err = db.CheckManagementNames(); err != nil {
			return err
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
		admin, err := OperatorAdmin()
		if err != nil {
			return err
		}
		defer admin.Close()
		first := false
		if err = admin.Ready(ctx); errors.Is(err, agent.ErrNoAccount) {
			first = true
		} else if err != nil {
			return err
		}
		if err = probe("/usr/bin/systemctl", "is-active", "--quiet", "keelstead-password.socket"); err != nil {
			return errors.New("start keelstead-password.socket first")
		}
		router := routing.System()
		if err = router.Toggle(ctx, base, h.ID, true, func(ctx context.Context) error { return apiSocket(ctx, true) }); err != nil {
			recovery, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			return errors.Join(err, recoverAPI(recovery, db, h))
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
			fingerprint, err = reachListener(ctx, target.Probe)
			if err == nil && (!state.Enabled() || !admin.Enabled(ctx)) {
				err = admin.Control(ctx, "api.enable")
			}
		}
		if err != nil {
			if state.Enabled() {
				return err
			}
			recovery, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			return errors.Join(err, router.Toggle(recovery, base, h.ID, false, nil), apiSocket(recovery, false))
		}
		message = fmt.Sprintf("Management probe %s (operator login available)\nDashboard %s\nCaddy root SHA-256 %s", target.URL(), target.DashboardURL(), fingerprint)
		if first {
			code, err := admin.SetupCode(ctx)
			if err != nil {
				return err
			}
			message += "\n" + agent.SetupMessage(code)
		}
		return nil
	})
	return message, err
}
