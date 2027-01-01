// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// sourceStrings returns every string in the Go files of a folder: the named
// constants by their name, and all that are written out.
func sourceStrings(t *testing.T, dir string) (named map[string]string, literal map[string]bool, files []*ast.File) {
	t.Helper()
	named, literal = map[string]string{}, map[string]bool{}
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	must(t, err)
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") || filepath.Base(path) == "rights.go" {
			continue // The table is what this checks. It is no source of actions.
		}
		file, err := parser.ParseFile(gotoken.NewFileSet(), path, nil, 0)
		must(t, err)
		files = append(files, file)
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for i, v := range n.Values {
					if s, ok := written(v); ok {
						named[n.Names[i].Name] = s
					}
				}
			case *ast.BasicLit:
				if s, ok := written(n); ok {
					literal[s] = true
				}
			}
			return true
		})
	}
	return named, literal, files
}

func written(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != gotoken.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

func isAuthenticator(e ast.Expr) bool {
	star, ok := e.(*ast.StarExpr)
	if !ok {
		return false
	}
	name, ok := star.X.(*ast.Ident)
	return ok && name.Name == "authenticator"
}

// existingActions collects every action that the dashboard can send. It reads the
// code, because a new action must not be able to come without an entry.
func existingActions(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	named, inHTTP, httpFiles := sourceStrings(t, "../management")
	_, inAgent, agentFiles := sourceStrings(t, ".")
	value := func(e ast.Expr) (string, bool) {
		switch e := e.(type) {
		case *ast.SelectorExpr:
			s, ok := named[e.Sel.Name]
			return s, ok
		case *ast.Ident:
			s, ok := named[e.Name]
			return s, ok
		}
		return written(e)
	}
	// What handle sends to some code.
	cases := 0
	for _, file := range agentFiles {
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok || f.Name.Name != "handle" || f.Recv == nil || !isAuthenticator(f.Recv.List[0].Type) {
				continue // Another handle serves root in the terminal.
			}
			ast.Inspect(f, func(n ast.Node) bool {
				c, ok := n.(*ast.CaseClause)
				if !ok {
					return true
				}
				for _, e := range c.List {
					s, ok := value(e)
					if !ok {
						t.Fatal("unreadable action in handle")
					}
					cases++
					out[s] = true
				}
				return true
			})
		}
	}
	// What the HTTP side can name.
	for _, file := range httpFiles {
		ast.Inspect(file, func(n ast.Node) bool {
			set, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i, left := range set.Lhs {
				if sel, ok := left.(*ast.SelectorExpr); ok && sel.Sel.Name == "Action" && len(set.Rhs) > i {
					if s, ok := value(set.Rhs[i]); ok {
						out[s] = true
					}
				}
			}
			return true
		})
	}
	// Everything that is reviewed and becomes a job.
	deployments := 0
	for _, words := range []map[string]bool{inHTTP, inAgent, maps.Collect(func(yield func(string, bool) bool) {
		for _, s := range named {
			if !yield(s, true) {
				return
			}
		}
	})} {
		for s := range words {
			if management.DeploymentAction(s) {
				deployments++
				out[s], out[s+"_preview"] = true, true
			}
		}
	}
	if cases < 80 || deployments < 60 {
		t.Fatalf("found only %d cases and %d reviewed actions", cases, deployments)
	}
	delete(out, "invalid") // What cannot be read. It has no entry and is refused.
	delete(out, management.Disk)
	out[diskRule(true)], out[diskRule(false)] = true, true
	return out
}

func TestEveryActionHasARule(t *testing.T) {
	existing := existingActions(t)
	for action := range existing {
		if _, ok := rules[action]; !ok {
			t.Errorf("%s has no entry in the table of rights", action)
		}
	}
	// What has its own way into handle.
	for _, action := range []string{"preview_check", management.PanelCheck, "env-set_lookup", "env-set_cancel"} {
		existing[action] = true
	}
	for action := range rules {
		if !existing[action] {
			t.Errorf("the table of rights has %s, which does not exist", action)
		}
	}
	for action, r := range rules {
		if _, ok := needs[r.right]; !ok && r.right != rightEverybody && r.right != rightSignedIn {
			t.Errorf("%s: unknown right %s", action, r.right)
		}
	}
}

// teamHost has two sites with one staging copy each, a copy that is gone and a
// restored site, as ManagementOwners of the real host tells them.
type teamHost struct {
	*readHost
	filesHost
	owners map[string]string
	checks map[string]string // The site of each check.
	mail   bool
	copy   string // Has a key, an SFTP account and a database login.
}

func (h *teamHost) ManagementKeptAccess(context.Context) ([]management.KeptAccess, error) {
	return []management.KeptAccess{{EnvironmentID: h.copy, CIKeys: []string{"GitHub"}, SFTP: []string{"ama"}, DatabaseUsers: []string{"report"}}}, h.failure
}

func (h *teamHost) ManagementEmailReady(context.Context) (bool, error) { return h.mail, h.failure }

func (h *teamHost) ManagementOwners(context.Context) (map[string]string, error) {
	return maps.Clone(h.owners), h.failure
}

func (h *teamHost) ManagementCheck(_ context.Context, id string) (management.FileCheck, error) {
	of, ok := h.checks[id]
	if !ok {
		return management.FileCheck{}, site.ErrMissing
	}
	return management.FileCheck{ID: id, Site: of}, nil
}

func (h *teamHost) ManagementSources(_ context.Context, id string) (management.ApprovedSources, error) {
	return management.ApprovedSources{EnvironmentID: id, Repository: "registry.example.com/" + id}, nil
}

func (h *teamHost) ManagementList(_ context.Context, after string, limit int) ([]management.SiteItem, error) {
	out := []management.SiteItem{}
	for _, id := range slices.Sorted(maps.Keys(h.owners)) {
		if id > after && len(out) < limit {
			out = append(out, management.SiteItem{Summary: management.Summary{ID: id}})
		}
	}
	return out, nil
}

func (h *teamHost) ManagementOwnReleases(_ context.Context, own []string, limit int) ([]management.SiteRelease, error) {
	out := []management.SiteRelease{}
	for _, id := range slices.Sorted(slices.Values(own)) {
		out = append(out, management.SiteRelease{EnvironmentID: id, Domain: "one.test", Release: management.Release{Revision: 1, Action: "deploy"}})
	}
	return out[:min(len(out), limit)], nil
}

type teamLab struct {
	*authLab
	host *teamHost
	// The first account, an administrator.
	first visitor
	// own and foreign are sites, each with a copy.
	own, ownCopy, foreign, foreignCopy string
}

const firstEmail = "first@example.com"

func newTeam(t *testing.T) *teamLab {
	l := &teamLab{authLab: newAuth(t), own: uuid.NewString(), ownCopy: uuid.NewString(), foreign: uuid.NewString(), foreignCopy: uuid.NewString()}
	l.host = &teamHost{readHost: &readHost{fake: &fake{}}, copy: l.ownCopy, checks: map[string]string{},
		owners: map[string]string{l.own: l.own, l.ownCopy: l.own, l.foreign: l.foreign, l.foreignCopy: l.foreign}}
	l.queue.host = l.host
	l.first = person(t, l.s)
	must(t, l.s.changeAccount(t.Context(), l.first, Account{ID: l.first.id, Name: "First", Email: firstEmail, Role: RoleAdministrator, Enabled: true}))
	return l
}

// join adds an account with these sites. None means All sites.
func (l *teamLab) join(role string, sites ...string) visitor {
	l.t.Helper()
	in := Account{Name: "Somebody", Email: uuid.NewString() + "@example.com", Role: role, AllSites: len(sites) == 0, Sites: sites}
	id, err := l.s.addAccount(l.t.Context(), l.first, in, []byte(testPassword), testHash)
	must(l.t, err)
	return l.account(id)
}

func (l *teamLab) account(id string) visitor {
	l.t.Helper()
	v := visitor{id: id}
	must(l.t, l.s.db.QueryRow("SELECT generation,role,all_sites FROM accounts WHERE id=?", id).Scan(&v.generation, &v.role, &v.all))
	return v
}

func (l *teamLab) email(id string) (email string) {
	l.t.Helper()
	must(l.t, l.s.db.QueryRow("SELECT email FROM accounts WHERE id=?", id).Scan(&email))
	return email
}

// signIn returns the session of an account.
func (l *teamLab) signIn(id string) string {
	l.t.Helper()
	r := l.credentials()
	r.Email = l.email(id)
	return l.check(r, "login_ok").Token
}

func (l *teamLab) ask(session, action, target string) management.Request {
	r := req(action)
	r.Session, r.Proof, r.Target = session, l.proof("session", session), target
	return r
}

// The table of the plan once more, by hand: the lowest role that may use an action.
// One with a preview stands here once.
var plannedRoles = map[string]string{
	"anybody": "session login preview_check panel_check first_account",
	"viewer": `logout invalid_post two_factor_enroll two_factor_confirm two_factor_off reauth
 account account_complete account_profile account_password account_notify session_end sessions_end
 environments recent_releases jobs environment releases release candidate ci activity job`,
	"user": `server_settings logs logs_search logs_export logs_export_page logs_export_stop cron_runs sources files commands folders cron cache
 check upload upload_piece upload_finish upload_cancel upload_begin check_begin check_stop image_lookup job_cancel
 disk:read backups catalogue staging preview_open
 commits_lookup cron_run cron_stop cache_purge start stop restart update launch activate discard rollback
 disk:change backup site-backup-offsite`,
	"manager": `stage-prepare stage-create stage-seed stage-retire stage-memory stage-runtime stage-launch stage-root stage-discard stage-activate
 stage-copy-uploads stage-expire-7 stage-expire-14 stage-expire-30 stage-expire-off
 publish stage-promote domains domain-add domain-edit domain-remove domain-main certificate-install certificate-automatic
 routing routing_version routing_draft routing-apply protection protection-save cache-save
 settings env-set env-set_lookup env-set_cancel env-unset uploads-enable memory runtime overlap-save
 databases database-create database-user-add database-user-password database-user-remove database-app-password
 processes worker-save worker-scale worker-disable worker-enable scheduler-disable scheduler-enable
 cron-save cron-remove cron-pause cron-resume site-schedule site-unschedule site-verify site-push commands-save folders-save folder-delete
 ci_access ci_keys ci_key_add ci_key_discard ci_key_stop ci_commands_off ci-allow ci-commands-on
 sftp sftp-add sftp-key sftp-on sftp_edit sftp_off sftp_remove site_check site_check_save
 wordpress wordpress_check wordpress_search wordpress_login wordpress-password wordpress-updates
 audit export_preview export_start export_page`,
	"manager with all sites": "preview_address setup setup-continue",
	"administrator": `retire approve-repository approve-origin stage-approve-repository stage-approve-origin source-save upstream_check
 server server_history services server_backups storage host_catalogue retention backup_capacity
 credentials credential-add credential-replace credential-remove access access-add access-replace access-remove cloudflare cloudflare-accept
 panel panel_on panel_off panel_save firewall firewall_change firewall_settle service_restart messages email_test email_save email_remove slack_connect slack_remove slack_test alert_save alert_remove alert_event
 team team_resources team_add team_change team_password team_disable team_enable team_factor_off team_remove
 destinations destination-key destination-save destination-test destination-remove disk-limits disk-limit server-details
 php_install ci_address register host-backup host-verify host-push host-schedule host-unschedule`,
}

// These change something, and a user may do none of it in a staging copy: there
// they look and try.
var changesCopy = strings.Fields(`commits_lookup cron_run cron_stop cache_purge start stop restart update launch activate discard rollback
 disk:change backup site-backup-offsite check_begin`)

// The ones that name a site in the request.
func namesSite(action string) bool {
	switch rules[action].place {
	case targeted, either:
		return true
	}
	return false
}

func (l *teamLab) admitted(session, action, target string) string {
	l.t.Helper()
	r := l.ask(session, action, target)
	if verb, ok := strings.CutPrefix(action, management.Disk+":"); ok {
		if r.Action, r.View = management.Disk, management.DiskTrashed; verb == "change" {
			r.View = "anything else"
		}
	}
	_, res, err := l.admit(l.t.Context(), r)
	must(l.t, err)
	return res.Code
}

func TestRolesAndSites(t *testing.T) {
	planned, all := map[string]string{}, 0
	for role, actions := range plannedRoles {
		for _, action := range strings.Fields(actions) {
			planned[action] = role
			if _, ok := rules[action+"_preview"]; ok && action != "stage" {
				planned[action+"_preview"] = role
			}
		}
	}
	delete(planned, "export") // It has no action of its own.
	for action := range rules {
		if planned[action] == "" {
			t.Errorf("%s is missing in this test", action)
		}
	}
	l := newTeam(t)
	kept := uuid.NewString()
	l.host.owners[kept] = l.own // A copy that is gone. Its history stays.
	type member struct {
		name, session string
		rank          int
		all           bool
	}
	var members []member
	for role, rank := range map[string]int{RoleViewer: 1, RoleUser: 2, RoleManager: 3} {
		members = append(members,
			member{role, l.signIn(l.join(role, l.own).id), rank, false},
			member{role + " with all sites", l.signIn(l.join(role).id), rank, true},
			member{role + " without a site", l.signIn(l.join(role, uuid.NewString()).id), rank, false})
	}
	members = append(members, member{RoleAdministrator, l.signIn(l.first.id), 4, true})
	targets := map[string]string{"own": l.own, "own copy": l.ownCopy, "gone copy": kept, "foreign": l.foreign, "foreign copy": l.foreignCopy, "missing": uuid.NewString()}
	lowest := map[string]int{"anybody": 0, "viewer": 1, "user": 2, "manager": 3, "manager with all sites": 3, "administrator": 4}
	for _, m := range members {
		for action, role := range planned {
			allowed := m.rank >= lowest[role] && (role != "manager with all sites" || m.all)
			if !namesSite(action) {
				want := ""
				switch place := rules[action].place; {
				case !allowed:
					want = "forbidden"
				case m.rank < 4 && (place == jobbed || place == uploaded || place == checked):
					want = "not_found" // There is no such job or file.
				}
				target := ""
				if want == "not_found" {
					target = uuid.NewString()
				}
				if got := l.admitted(m.session, action, target); got != want {
					t.Errorf("%s, %s: %q, want %q", m.name, action, got, want)
				}
				all++
				continue
			}
			for name, target := range targets {
				own := strings.HasPrefix(name, "own") || name == "gone copy"
				if strings.Contains(m.name, "without") {
					own = false
				} else if m.all && name != "missing" {
					own = true
				}
				want := ""
				switch {
				case !allowed:
					want = "forbidden" // The same for every target.
				case m.rank == 4:
					// The action itself says that a site is missing.
				case !own:
					want = "not_found"
				case m.rank < 3 && strings.HasSuffix(name, "copy") && slices.Contains(changesCopy, strings.TrimSuffix(action, "_preview")):
					want = "forbidden"
				}
				if got := l.admitted(m.session, action, target); got != want {
					t.Errorf("%s, %s on %s: %q, want %q", m.name, action, name, got, want)
				}
				all++
			}
		}
	}
	if all < 5000 {
		t.Fatal("only ", all, " checks")
	}
}

// What has no entry is refused for everybody, and so is every action without a
// session.
func TestRefusedWithoutEntryOrSession(t *testing.T) {
	l := newTeam(t)
	admin := l.signIn(l.first.id)
	for _, action := range []string{"", "invalid", "env-set_previews", "account_add", "host-restart"} {
		l.check(l.ask(admin, action, ""), "invalid")
	}
	for action, r := range rules {
		if r.right == rightEverybody {
			continue
		}
		if got := l.admitted("", action, l.own); got != "session" {
			t.Errorf("%s without a session: %q", action, got)
		}
	}
}

// Outside, nobody can tell a site of others from one that does not exist. Apart
// from the number of the request the whole answer is the same.
func TestForbiddenLooksMissing(t *testing.T) {
	l := newTeam(t)
	for _, role := range []string{RoleViewer, RoleUser, RoleManager} {
		session := l.signIn(l.join(role, l.own).id)
		for action := range rules {
			if !namesSite(action) || strings.HasPrefix(action, management.Disk) {
				continue
			}
			answer := func(target string) string {
				r := l.ask(session, action, target)
				r.Key = uuid.NewString()
				if r.Revision = new(int64); action != "backup" {
					r.Key, r.Revision = "", nil
				}
				if readAction(action) {
					r.Origin = ""
				}
				res := l.handle(t.Context(), r)
				res.ID = ""
				return fmt.Sprintf("%+v", res)
			}
			missing := answer(uuid.NewString())
			for _, target := range []string{l.foreign, l.foreignCopy} {
				if got := answer(target); got != missing {
					t.Errorf("%s, %s: %s instead of %s", role, action, got, missing)
				}
			}
			if !strings.Contains(missing, "forbidden") && !strings.Contains(missing, "not_found") {
				t.Errorf("%s, %s: %s", role, action, missing)
			}
		}
	}
}

// readAction says that a browser sends this one without an origin.
func readAction(action string) bool {
	return !rules[action].changes && action != "preview_open" && !strings.HasPrefix(action, "logs_")
}

// A session ends with the account, and its rights are those of this moment.
func TestChangeActsAtOnce(t *testing.T) {
	l := newTeam(t)
	v := l.join(RoleManager, l.own)
	session := l.signIn(v.id)
	change := func(edit func(*Account)) {
		t.Helper()
		all, err := l.s.accounts(t.Context())
		must(t, err)
		c := all[slices.IndexFunc(all, func(c Account) bool { return c.ID == v.id })]
		edit(&c)
		must(t, l.s.changeAccount(t.Context(), l.first, c))
	}
	expect := func(action, target, want string) {
		t.Helper()
		if got := l.admitted(session, action, target); got != want {
			t.Fatalf("%s: %q, want %q", action, got, want)
		}
	}
	expect("settings", l.own, "")
	expect("settings", l.foreign, "not_found")
	change(func(c *Account) { c.Sites = []string{l.foreign} })
	expect("settings", l.own, "not_found")
	expect("settings", l.foreign, "")
	change(func(c *Account) { c.Role = RoleViewer })
	expect("settings", l.foreign, "forbidden")
	expect("environment", l.foreign, "")
	change(func(c *Account) { c.Name = "Another Name" })
	expect("environment", l.foreign, "")
	change(func(c *Account) { c.Enabled = false })
	expect("environment", l.foreign, "session")
	change(func(c *Account) { c.Enabled = true })
	expect("environment", l.foreign, "session")
	session = l.signIn(v.id)
	expect("environment", l.foreign, "")
	must(t, l.s.setPassword(t.Context(), l.first, v.id, []byte(testPassword), testHash))
	expect("environment", l.foreign, "session")
	session = l.signIn(v.id)
	must(t, l.s.removeAccount(t.Context(), l.first, v.id))
	expect("environment", l.foreign, "session")
}

// What somebody reviewed or confirmed with the old role is not good with a new one.
func TestChangeForgetsReviews(t *testing.T) {
	l := newTeam(t)
	v := l.join(RoleManager, l.own)
	session := l.signIn(v.id)
	l.admitted(session, "environment", l.own)
	l.reviewed(digest(session), l.own, "stop", testDigest)
	l.admitted(session, "environment", l.own)
	if len(l.reviews) != 1 {
		t.Fatal("lost a review without a change")
	}
	must(t, l.s.changeAccount(t.Context(), l.first, Account{ID: v.id, Name: "Somebody", Email: l.email(v.id), Role: RoleUser, Sites: []string{l.own}, Enabled: true}))
	l.admitted(session, "environment", l.own)
	if len(l.reviews) != 0 {
		t.Fatal("kept a review of another role")
	}
}

// A password confirms an action only for somebody who may use that action.
func TestReauthAsksForTheAction(t *testing.T) {
	l := newTeam(t)
	session := l.signIn(l.join(RoleManager, l.own).id)
	confirm := func(target, op string) string {
		r := l.ask(session, "reauth", "")
		r.Key = uuid.NewString()
		r.Password = []byte(testPassword)
		r.Verification = &management.Verification{Environment: target, Operation: op, Plan: testDigest}
		_, res, err := l.admit(t.Context(), r)
		must(t, err)
		return res.Code
	}
	for _, tc := range []struct{ target, op, want string }{
		{l.own, "env-set", ""}, {l.foreign, "env-set", "not_found"}, {uuid.NewString(), "env-set", "not_found"},
		{l.own, "retire", "forbidden"}, {"", "host-backup", "forbidden"}, {"", "audit-export", ""}, {l.own, "unknown", "invalid"},
	} {
		if got := confirm(tc.target, tc.op); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.op, got, tc.want)
		}
	}
}

// What a request names besides its site: files somebody sent, a check, a
// repository, an image and an address.
func TestNamedInputs(t *testing.T) {
	l := newTeam(t)
	all, one := l.join(RoleManager), l.join(RoleManager, l.own)
	sessions := map[string]string{"all": l.signIn(all.id), "one": l.signIn(one.id), "first": l.signIn(l.first.id)}
	sent := func(by, event string) string {
		id := uuid.NewString()
		_, err := l.s.db.Exec("INSERT INTO audit(actor,event,target,outcome) VALUES(?,?,?,'success')", by, event, id)
		must(t, err)
		return id
	}
	theirs, mine := sent(all.id, "files.upload"), sent(one.id, "files.upload")
	ownCheck, foreignCheck, newCheck, myCheck := uuid.NewString(), uuid.NewString(), sent(all.id, "files.check"), sent(one.id, "files.check")
	l.host.checks = map[string]string{ownCheck: l.own, foreignCheck: l.foreign, newCheck: "", myCheck: ""}
	plan := strings.Repeat("a", 64)
	for _, tc := range []struct{ who, action, target, body, want string }{
		{"one", "upload", mine, "", ""},
		{"one", "upload", mine, "", ""}, // Once more, from the memory.
		{"one", "upload", theirs, "", "not_found"},
		{"one", "upload_piece", theirs, "", "not_found"},
		{"all", "upload", mine, "", "not_found"},
		{"one", "check", ownCheck, "", ""},
		{"one", "check", foreignCheck, "", "not_found"},
		{"one", "check", newCheck, "", "not_found"},
		{"one", "check", myCheck, "", ""},
		{"one", "check", "../x", "", "not_found"},
		{"all", "check", foreignCheck, "", ""},
		{"one", "image_lookup", "", `{"image":"registry.example.com/` + l.own + `:2"}`, ""},
		{"one", "image_lookup", "", `{"image":"registry.example.com/` + l.foreign + `:2"}`, "forbidden"},
		{"one", "image_lookup", "", `{"image":"registry.example.com/other/app:1"}`, "forbidden"},
		// Only an administrator changes where a proxy leads, also in a copy.
		{"one", "runtime_preview", l.own, `{"proxy":{"upstream":"http://127.0.0.1:2019"}}`, "forbidden"},
		{"one", "runtime_preview", l.own, `{"proxy":{"address":"192.0.2.7","healthPath":"/up"}}`, "forbidden"},
		{"one", "runtime", l.own, `{"expectedRevision":1,"planDigest":"` + plan + `","proxy":{"upstream":"http://127.0.0.1:2019"}}`, "forbidden"},
		{"one", "stage-runtime_preview", l.ownCopy, `{"proxy":{"upstream":"http://127.0.0.1:2019"}}`, "forbidden"},
		{"one", "stage-runtime", l.ownCopy, `{"expectedRevision":1,"planDigest":"` + plan + `","proxy":{"address":"192.0.2.7"}}`, "forbidden"},
		{"all", "runtime_preview", l.foreign, `{"proxy":{"upstream":"https://example.com"}}`, "forbidden"},
		{"one", "runtime_preview", l.own, `{"proxy":{"healthPath":"/up","keepHost":true}}`, ""},
		{"one", "runtime_preview", l.own, `{"proxy":{"follow":true}}`, ""},
		{"first", "runtime_preview", l.own, `{"proxy":{"upstream":"http://127.0.0.1:2019"}}`, ""},
		{"all", "setup-continue_preview", l.foreign, `{"preparedId":"` + foreignCheck + `"}`, ""},
		{"all", "setup-continue_preview", l.foreign, `{"preparedId":"` + myCheck + `"}`, "not_found"},
		{"one", management.CISetAddress, l.own, `{"host":"203.0.113.5","port":22}`, "forbidden"},
		{"all", management.CISetAddress, l.own, `{"host":"203.0.113.5","port":22}`, "forbidden"},
	} {
		r := l.ask(sessions[tc.who], tc.action, tc.target)
		r.Body = []byte(tc.body)
		_, res, err := l.admit(t.Context(), r)
		must(t, err)
		if res.Code != tc.want {
			t.Errorf("%s, %s %s %s: %q, want %q", tc.who, tc.action, tc.target, tc.body, res.Code, tc.want)
		}
	}
}
