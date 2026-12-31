// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/archive"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

// sourceLab is a files lab with a GitHub, a helper and two PHP images.
type sourceLab struct {
	*filesLab
	hub *testutil.GitHub
}

func newSourceLab(t *testing.T) *sourceLab {
	t.Helper()
	return sourceLabAt(t, 33)
}

func sourceLabAt(t *testing.T, schema int) *sourceLab {
	t.Helper()
	x := &sourceLab{filesLabAt(t, schema), testutil.NewGitHub(registryToken)}
	x.connectFiles(t, &x.SiteManager)
	return x
}

func (x *sourceLab) connectFiles(t *testing.T, m *SiteManager) {
	m.tools.github = x.hub
	m.tools.images = labImages
	dir := t.TempDir()
	m.tools.archives = func(context.Context) (io.ReadWriteCloser, error) {
		here, there := net.Pipe()
		go func() { defer there.Close(); _ = archive.Helper(there, there, dir) }()
		return here, nil
	}
}

func labImages() []engine.OwnImage {
	return []engine.OwnImage{{PHP: "8.4", Image: "ghcr.io/keelstead/php@sha256:" + strings.Repeat("4", 64)}, {PHP: "8.5", Image: "ghcr.io/keelstead/php@sha256:" + strings.Repeat("5", 64)}}
}

func (x *sourceLab) access(t *testing.T, op string, in management.Selection) (management.DeploymentPlan, agent.Job, agent.Request) {
	t.Helper()
	p, b, err := x.ManagementDeployment(t.Context(), "", op, in)
	must(t, err)
	r := agent.Request{ID: uuid.NewString(), Operation: op, Domain: "ks-" + p.ServerID + ".localhost", PlanDigest: p.Plan, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: r.Domain, Binding: b, Operation: op}
	j.Action = "signed"
	return p, j, r
}

func (x *sourceLab) change(t *testing.T, op string, in management.Selection) (management.DeploymentPlan, agent.Result) {
	t.Helper()
	p, j, r := x.access(t, op, in)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if back := x.Recover(j); back != out {
		t.Fatal("another answer after a restart", out, back)
	}
	return p, out
}

func (x *sourceLab) saved(t *testing.T) []management.SavedAccess {
	t.Helper()
	list, err := x.ManagementAccess(t.Context())
	must(t, err)
	return list.Items
}

func gitHubSecret(owner, token string) management.Selection {
	return management.Selection{Kind: "github", Name: owner, Secret: []byte(token), WithToken: true}
}

func composerSecret(host, user, token string) management.Selection {
	return management.Selection{Kind: "composer", Name: host, Username: user, Secret: []byte(token), WithToken: token != ""}
}

var complete = agent.Result{State: agent.Success, Info: "complete"}

func TestAccessLifecycle(t *testing.T) {
	x := newSourceLab(t)
	if len(x.saved(t)) != 0 {
		t.Fatal("not empty")
	}
	p, out := x.change(t, "access-add", gitHubSecret("acme", registryToken))
	if out != complete || p.Domain != "SERVER" || p.Access == nil || *p.Access != (management.AccessUse{Kind: "github", Name: "acme", Token: true}) {
		t.Fatalf("%+v %+v %+v", p, p.Access, out)
	}
	if _, out = x.change(t, "access-add", composerSecret("repo.example.com", "ada", registryToken)); out != complete {
		t.Fatal(out)
	}
	if _, out = x.change(t, "access-add", composerSecret("cdn.example.com", "", "")); out != complete {
		t.Fatal(out)
	}
	list := x.saved(t)
	find := func(name string) management.SavedAccess {
		return list[slices.IndexFunc(list, func(a management.SavedAccess) bool { return a.Name == name })]
	}
	hub, repo, open := find("acme"), find("repo.example.com"), find("cdn.example.com")
	if len(list) != 3 || hub.LastCheck != "ok" || hub.CheckedAt == "" || repo.LastCheck != "none" || repo.Username != "ada" || !repo.Token || open.Token || open.LastCheck != "none" || len(hub.Sites) != 0 {
		t.Fatalf("%+v", list)
	}
	if _, _, err := x.ManagementDeployment(t.Context(), "", "access-add", gitHubSecret("ACME", registryToken)); err != agent.Refusal("access_exists") {
		t.Fatal(err)
	}
	// The owner of a repository uses it.
	x.source(t, site.Source{Repository: "acme/shop", Branch: "main"})
	if list = x.saved(t); !slices.Equal(find("acme").Sites, []string{x.domain}) {
		t.Fatalf("%+v", list)
	}
	// A wrong token never replaces one that works.
	in := gitHubSecret("", "ghp_wrong")
	in.Kind, in.Credential = "", hub.ID
	p, out = x.change(t, "access-replace", in)
	if out != (agent.Result{State: agent.Failed, Info: "token_refused"}) || !slices.Equal(p.Sites, []string{x.domain}) {
		t.Fatal(out, p.Sites)
	}
	if a, _, token, err := x.savedAccess(t.Context(), "github", "Acme"); err != nil || a.ID != hub.ID || string(token) != registryToken {
		t.Fatal(a, err)
	}
	in.Secret = []byte(registryToken)
	if _, out = x.change(t, "access-replace", in); out != complete {
		t.Fatal(out)
	}
	// One that nobody can decrypt any more hides neither the others nor itself.
	x.sql(t, "UPDATE secrets SET ciphertext=zeroblob(length(ciphertext)) WHERE environment=?", repo.ID)
	if list = x.saved(t); len(list) != 3 || find("acme").ID != hub.ID || find("repo.example.com").Username != "" || !find("repo.example.com").Token {
		t.Fatalf("%+v", list)
	}
	if _, out = x.change(t, "access-remove", management.Selection{Credential: repo.ID}); out != complete || len(x.saved(t)) != 2 {
		t.Fatal(out)
	}
	if _, out = x.change(t, "access-add", composerSecret("repo.example.com", "ada", registryToken)); out != complete {
		t.Fatal(out)
	}
	list = x.saved(t)
	repo = find("repo.example.com")
	// Replacing without a token leaves a host that is only allowed.
	bare := management.Selection{Credential: repo.ID}
	if _, out = x.change(t, "access-replace", bare); out != complete {
		t.Fatal(out)
	}
	if a, _, token, err := x.savedAccess(t.Context(), "composer", "repo.example.com"); err != nil || a.ID != repo.ID || a.Token || token != nil {
		t.Fatal(a, err)
	}
	for _, id := range []string{hub.ID, repo.ID, open.ID} {
		if _, out = x.change(t, "access-remove", management.Selection{Credential: id}); out != complete {
			t.Fatal(out)
		}
	}
	if len(x.saved(t)) != 0 {
		t.Fatal("still there")
	}
	if _, _, err := x.ManagementDeployment(t.Context(), "", "access-remove", management.Selection{Credential: hub.ID}); err != agent.Refusal("not_found") {
		t.Fatal(err)
	}
	if leaks := x.hub.Leaks(); len(leaks) != 0 {
		t.Fatal(leaks)
	}
}

// source saves it through the job, as the dashboard does.
func (x *sourceLab) source(t *testing.T, s site.Source) {
	t.Helper()
	if _, out := x.saveSource(t, s); out != complete {
		t.Fatal(out)
	}
}

func (x *sourceLab) sourceJob(t *testing.T, s site.Source) (management.DeploymentPlan, agent.Job, agent.Request) {
	t.Helper()
	in := management.Selection{Source: &s}
	p, b, err := x.ManagementDeployment(t.Context(), x.now().ID, management.SaveSource, in)
	must(t, err)
	r := agent.Request{ID: uuid.NewString(), Operation: management.SaveSource, Domain: p.Domain, ExpectedRevision: p.Revision, PlanDigest: p.Plan, Selection: &in}
	j := agent.Job{ID: r.ID, Domain: p.Domain, Binding: b, Operation: r.Operation, ExpectedRevision: p.Revision}
	j.Action = "signed"
	return p, j, r
}

func (x *sourceLab) saveSource(t *testing.T, s site.Source) (management.DeploymentPlan, agent.Result) {
	t.Helper()
	p, j, r := x.sourceJob(t, s)
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	if back := x.Recover(j); back != out {
		t.Fatal("another answer after a restart", out, back)
	}
	return p, out
}

func TestAccessRefusals(t *testing.T) {
	x := newSourceLab(t)
	// The secret was only in the memory of the agent.
	gone := gitHubSecret("acme", "")
	if _, out := x.change(t, "access-add", gone); out != (agent.Result{State: agent.Failed, Info: "draft_expired"}) {
		t.Fatal(out)
	}
	for name, answer := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"refused": {401, `{"message":"Bad credentials"}`, "token_refused"},
		"down":    {503, "", "github_unreachable"},
	} {
		x.hub.Answer = func(q *http.Request) *http.Response { return testutil.Reply(q, answer.status, []byte(answer.body)) }
		if _, out := x.change(t, "access-add", gitHubSecret("acme", registryToken)); out != (agent.Result{State: agent.Failed, Info: answer.want}) {
			t.Error(name, out)
		}
	}
	x.hub.Answer = nil
	if len(x.saved(t)) != 0 {
		t.Fatal("saved in spite of a refusal")
	}
	// Two people add the same owner. The second review is out of date.
	_, j, r := x.access(t, "access-add", gitHubSecret("acme", registryToken))
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	if out := x.Execute(t.Context(), j, r, func() bool { return true }); out.State != agent.Failed || len(x.saved(t)) != 1 {
		t.Fatal(out)
	}
	// A GitHub owner without a token means nothing, and it has no user name.
	for _, bad := range []management.Selection{{}, {Username: "ada", WithToken: true}} {
		bad.Credential = x.saved(t)[0].ID
		if _, _, err := x.ManagementDeployment(t.Context(), "", "access-replace", bad); planCode(err) != "invalid" {
			t.Fatal(bad, err)
		}
	}
	// A user name without a token would open nothing.
	if _, _, err := x.ManagementDeployment(t.Context(), "", "access-add", composerSecret("repo.example.com", "ada", "")); planCode(err) != "invalid" {
		t.Fatal(err)
	}
	// Composer could not hide such a short one in its output.
	if _, out := x.change(t, "access-add", composerSecret("repo.example.com", "ada", "short")); out != (agent.Result{State: agent.Failed, Info: "invalid"}) || len(x.saved(t)) != 1 {
		t.Fatal(out)
	}
	noToken(t, labRoot(x.SiteManager), x.saved(t))
}

// An older inventory keeps working and names the command.
func TestAccessBeforeTheUpgrade(t *testing.T) {
	h := setupHostLab(t, 32)
	list, err := h.ManagementAccess(t.Context())
	if err != nil || list.Upgrade == "" || len(list.Items) != 0 {
		t.Fatal(list, err)
	}
	if _, _, err = h.ManagementDeployment(t.Context(), "", "access-add", gitHubSecret("acme", registryToken)); planCode(err) != string(site.FilesUpgrade) {
		t.Fatal(err)
	}
}

func planCode(err error) string {
	if r := resultOf(err); r != nil {
		return r.Code
	}
	return ""
}

// A full backup of the server has the secrets, encrypted. One of a site does
// not name them at all.
func TestAccessInBackups(t *testing.T) {
	x := newSourceLab(t)
	x.change(t, "access-add", gitHubSecret("acme", registryToken))
	x.change(t, "access-add", composerSecret("repo.example.com", "marker-user", registryToken))
	for _, scope := range []string{x.domain, ""} {
		r, _, data := openBackup(t, x.SiteManager, x.key, scope)
		if has := bytes.Contains(data, []byte("repo.example.com")); has != (scope == "") {
			t.Errorf("backup of %q names the package host: %v", scope, has)
		}
		for _, form := range append(testutil.Encoded("marker-user", registryToken), "marker-user") {
			if bytes.Contains(data, []byte(form)) {
				t.Errorf("backup of %q holds the user name or the token", scope)
			}
		}
		if scope != "" {
			continue
		}
		target, run := restoreFixture(t, x.SiteManager, r.ID, data)
		plan, err := run("")
		must(t, err)
		_, err = run(plan.Confirmation)
		must(t, err)
		if a, _, token, err := target.savedAccess(t.Context(), "github", "acme"); err != nil || !a.Token || string(token) != registryToken {
			t.Fatal(a, err)
		}
		if a, user, token, err := target.savedAccess(t.Context(), "composer", "repo.example.com"); err != nil || user != "marker-user" || string(token) != registryToken {
			t.Fatal(a, user, err)
		}
	}
}

func TestArchiveHealth(t *testing.T) {
	if list := setupHostLab(t, 32).archiveHealth(errors.New("inactive")); len(list) != 0 {
		t.Fatal("asks for a helper that this server cannot use yet", list)
	}
	h := setupHostLab(t, 33)
	if list := h.archiveHealth(nil); len(list) != 1 || list[0].Err != nil {
		t.Fatal(list)
	}
	list := h.archiveHealth(errors.New("inactive"))
	if len(list) != 1 || !errors.Is(list[0].Err, ErrArchiveWarning) || !strings.Contains(list[0].Err.Error(), "systemctl enable --now keelstead-archive.socket") {
		t.Fatal(list)
	}
}
