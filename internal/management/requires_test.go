// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The owner's table of 24 December 2026, docs/milestones/v0.4.1-plan.md.
// Every action the dashboard can submit appears here once.
var approvedRequirements = map[string]string{
	"start": "", "stop": "", "restart": "", "update": "", "memory": "", "runtime": "", "publish": "", "launch": "", "discard": "", "activate": "", "rollback": "",
	"approve-repository": "", "database-create": "", "uploads-enable": "",
	// v0.4.2: a new password is shown once, so making one asks for yours.
	"database-user-add": "password", "database-user-password": "password", "database-user-remove": "", "database-app-password": "",
	"setup": "", "setup-continue": "",
	// v0.4.3: the login for a private image. Removing one takes no right away
	// that a password would protect.
	"credential-add": "password", "credential-replace": "password", "credential-remove": "",
	// v0.4.4: the password approves saved commands, also in a creation form.
	"commands-save": "password",
	// v0.4.5: rows 64 and 65. A changed list leaves all data where it is.
	"folders-save": "", "folder-delete": "password",
	// v0.7.1: a way into wp-admin, and changes that nobody looks at.
	"wordpress-password": "password", "wordpress-updates": "password",
	// v0.7.2: only letting two versions run at once needs the password.
	"overlap-save": "",
	// v0.4.4: a cron job is a saved command too. Its removal takes its history.
	"cron-save": "password", "cron-remove": "", "cron-pause": "", "cron-resume": "",
	// v0.4.6: both give a machine a right that it does not have now.
	"ci-allow": "password", "ci-commands-on": "password",
	// v0.4.7, row 77. Turning off and removing go without the queue, row 78.
	"sftp-add": "password", "sftp-key": "password", "sftp-on": "password",
	// v0.4.4: a new main name restarts the site, and an import brings a key.
	"domain-add": "", "domain-edit": "", "domain-remove": "", "domain-main": "password",
	"certificate-install": "password", "certificate-automatic": "",
	// v0.4.7, row 80: only settings that let somebody in need the password.
	"routing-apply": "",
	// Rows 79 and 80, and a list of Cloudflare that lets in more networks.
	"protection-save": "", "cloudflare-accept": "",
	// Row 82. A new or changed clear command is a saved command.
	"cache-save": "",
	// v0.4.5, docs/milestones/v0.4.5-plan.md: a GitHub token or a Composer
	// secret. Removing one also asks for a code while two-factor login is on.
	"access-add": "password", "access-replace": "password", "access-remove": "password",
	// The source decides whose code runs here.
	"source-save": "password",
	"env-set":     "password", "env-unset": "password",
	// It asks for the password when the command is your own.
	"worker-save":   "",
	"worker-enable": "", "worker-disable": "", "worker-scale": "", "scheduler-enable": "", "scheduler-disable": "",
	"site-schedule": "", "host-schedule": "", "site-unschedule": "password", "host-unschedule": "password",
	"host-backup": "", "site-backup-offsite": "", "site-push": "", "host-push": "", "site-verify": "", "host-verify": "",
	"stage-prepare": "", "stage-create": "", "stage-launch": "", "stage-activate": "", "stage-discard": "", "stage-memory": "", "stage-runtime": "", "stage-root": "",
	"stage-approve-repository": "", "stage-seed": "password", "stage-copy-uploads": "password",
	"stage-promote": "domain", "stage-retire": "", "retire": "domain password",
	"stage-expire-7": "", "stage-expire-14": "", "stage-expire-30": "", "stage-expire-off": "",
	"approve-origin": "domain password", "stage-approve-origin": "domain password",
	"audit-export": "password",
}

// actionNames are the actions that the source of this package names. An action
// has to stand there as a text to be one.
func actionNames(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if v, ok := n.(*ast.BasicLit); ok && v.Kind == token.STRING {
				if text, err := strconv.Unquote(v.Value); err == nil && DeploymentAction(text) {
					found[text] = true
				}
			}
			return true
		})
	}
	return slices.Sorted(maps.Keys(found))
}

// An action without audit events vanishes from the audit page, and one that
// is not in the approved table is checked by nobody.
func TestEveryActionIsApprovedAndAudited(t *testing.T) {
	names := actionNames(t)
	if len(names) < 70 || !slices.Contains(names, InstallCertificate) {
		t.Fatalf("the search misses actions: %q", names)
	}
	for _, op := range names {
		if _, ok := approvedRequirements[op]; !ok {
			t.Errorf("%s is not in the approved table", op)
		}
		if !AuditEvents[op+".accepted"] || !AuditEvents[op+".transition"] {
			t.Errorf("%s has no audit events", op)
		}
	}
}

func TestApprovedRequirements(t *testing.T) {
	for op, want := range approvedRequirements {
		if got := strings.Join(Requires(DeploymentPlan{Action: op}), " "); got != want {
			t.Errorf("%s asks for %q, approved %q", op, got, want)
		}
		if op != "rollback" && op != "audit-export" && !DeploymentAction(op) {
			t.Errorf("%s is not an action", op)
		}
		// An action missing here would vanish from the audit page.
		if op != "audit-export" && (!AuditEvents[op+".accepted"] || !AuditEvents[op+".transition"]) {
			t.Errorf("%s has no audit events", op)
		}
		v := Verification{Environment: uuid.NewString(), Operation: op, Plan: strings.Repeat("a", 64)}
		conditional := []string{"activate", "rollback", "stage-promote", "site-schedule", "host-schedule", "update", "setup", "setup-continue", "stage-launch", "stage-root", "stage-activate", "publish", "runtime", "stage-runtime", "worker-save", "routing-apply", SaveProtection, AcceptCloudflare, SaveCache, SaveOverlap}
		if want := strings.Contains(want, "password") || slices.Contains(conditional, op); v.Valid() != want {
			t.Errorf("%s password check: %t", op, !want)
		}
	}
	// Facts from the server's own records add to the table.
	for _, op := range []string{"activate", "rollback", "stage-promote"} {
		if got := strings.Join(Requires(DeploymentPlan{Action: op, Publish: true}), " "); got != "domain password" {
			t.Errorf("publishing with %s asks for %q", op, got)
		}
	}
	// v0.7.2: where a proxy sends visitors needs the password. To stop following
	// new addresses does not.
	target := ProxyTarget{Upstream: "https://a.test", Address: "93.184.216.34:443", Health: "/", Follow: true}
	stops := target
	stops.Follow = false
	for op, tc := range map[string][]struct {
		plan DeploymentPlan
		want string
	}{
		"setup":   {{DeploymentPlan{Type: "proxy"}, "password"}, {DeploymentPlan{Type: "static"}, ""}},
		"publish": {{DeploymentPlan{Exposes: true}, "password"}, {DeploymentPlan{Type: "proxy"}, ""}},
		"runtime": {
			{DeploymentPlan{Type: "proxy"}, "password"},
			{DeploymentPlan{Type: "proxy", Proxy: &ProxyReview{Next: target}}, "password"},
			{DeploymentPlan{Type: "proxy", Proxy: &ProxyReview{Next: stops, Version: true}}, "password"},
			{DeploymentPlan{Type: "proxy", Proxy: &ProxyReview{Next: stops}}, ""},
			{DeploymentPlan{Type: "php"}, ""},
		},
	} {
		for _, c := range tc {
			c.plan.Action = op
			if got := strings.Join(Requires(c.plan), " "); got != c.want {
				t.Errorf("%s of a %q site asks for %q", op, c.plan.Type, got)
			}
		}
	}
	// v0.5.1, row 88: another start command is an own command.
	for _, op := range []string{"update", "stage-launch", "stage-root", "runtime", "stage-runtime"} {
		if got := strings.Join(Requires(DeploymentPlan{Action: op, StartChange: NewStart("node a.js", "node b.js")}), " "); got != "password" {
			t.Errorf("another start command with %s asks for %q", op, got)
		}
	}
	if NewStart("node a.js", "node a.js") != nil || NewStart("", "node a.js") != nil {
		t.Error("the same command is a change")
	}
	if NewImageStart("node a.js", "node a.js") != nil || NewImageStart("", "node a.js") == nil || NewImageStart("node a.js", "") == nil {
		t.Error("the command of an image counts too")
	}
	for overlap, want := range map[bool]string{true: "password", false: ""} {
		if got := strings.Join(Requires(DeploymentPlan{Action: SaveOverlap, Overlap: &overlap}), " "); got != want {
			t.Errorf("overlap %t asks for %q", overlap, got)
		}
	}
	for _, op := range []string{"site-schedule", "host-schedule"} {
		if got := strings.Join(Requires(DeploymentPlan{Action: op, EndsOffsite: true}), " "); got != "password" {
			t.Errorf("%s to local only asks for %q", op, got)
		}
		// Rows 83 and 84: how often is one confirmation, deleting is a password.
		for name, p := range map[string]DeploymentPlan{"deleting": {DeletesSooner: true}, "turning off": {StopsBackups: true}} {
			p.Action = op
			if got := strings.Join(Requires(p), " "); got != "password" {
				t.Errorf("%s with %s asks for %q", name, op, got)
			}
		}
	}
	for _, p := range []DeploymentPlan{{Action: SaveProtection, Loosens: []string{"Added visitor ann"}}, {Action: AcceptCloudflare, AddedNetworks: []string{"192.0.2.0/24"}}, {Action: SaveCache, CommandReview: CommandReview{Commands: make([]PlannedCommand, 1)}}} {
		if got := strings.Join(Requires(p), " "); got != "password" {
			t.Errorf("%s asks for %q", p.Action, got)
		}
	}
	if got := strings.Join(Requires(DeploymentPlan{Action: RoutingApply, Loosens: []string{"Bot filtering off"}}), " "); got != "password" {
		t.Errorf("loosening protection asks for %q", got)
	}
	// A migration on a database that already holds something.
	for _, op := range []string{"update", "setup-continue", "stage-activate"} {
		if got := strings.Join(Requires(DeploymentPlan{Action: op, Migrate: true}), " "); got != "password" {
			t.Errorf("%s with migrations asks for %q", op, got)
		}
	}
	// An action missing from the table must never become the easiest one.
	if got := strings.Join(Requires(DeploymentPlan{Action: "future"}), " "); got != "domain password" {
		t.Errorf("unknown action asks for %q", got)
	}
}
