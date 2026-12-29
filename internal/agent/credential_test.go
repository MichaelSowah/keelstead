// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/testutil"
)

const (
	registryUser  = "deploy-robot"
	registryToken = "ghp_Zq7-very/private+token_0451"
)

// credentialsHost reviews changes of saved logins. "use" is the saved login
// that covers the image of every other request.
type credentialsHost struct {
	*factorHost
	list     []management.SavedCredential
	use      management.CredentialUse
	refusal  error
	contacts int
}

func (h *credentialsHost) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	if !management.CredentialAction(op) {
		p, b, err := h.factorHost.ManagementDeployment(ctx, id, op, in)
		if h.use.ID != "" {
			p.Credential = &h.use
		}
		return p, b, err
	}
	b := serverBinding(h.binding.Server, h.binding.Inventory)
	p := management.DeploymentPlan{Action: op, Domain: "SERVER", ServerID: b.Server, Credential: &management.CredentialUse{Registry: "ghcr.io"}, Plan: testDigest}
	if op == "credential-remove" {
		p.Credential.ID, p.Sites = in.Credential, []string{"one.test"}
	}
	return p, b, h.refusal
}
func (h *credentialsHost) ManagementCredentials(context.Context) (management.CredentialList, error) {
	return management.CredentialList{Items: h.list}, h.refusal
}
func (h *credentialsHost) ImageCredential(context.Context, string) (management.CredentialUse, error) {
	return h.use, nil
}
func (h *credentialsHost) SiteCredential(context.Context, string) (management.CredentialUse, error) {
	return h.use, nil
}
func (h *credentialsHost) ManagementImage(context.Context, string) (management.ImageLookup, error) {
	h.contacts++
	return management.ImageLookup{Digest: updateImage}, h.refusal
}

type credentialLab struct {
	*factorLab
	host *credentialsHost
	r    management.Request
}

func newCredentialLab(t *testing.T) *credentialLab {
	l, f, r := actionLab(t)
	x := &credentialLab{host: &credentialsHost{factorHost: &factorHost{actionFixture: f, schemaHost: schemaHost{schema: 31}}}}
	x.host.use.Registry = "ghcr.io"
	l.queue.host = x.host
	l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
	x.factorLab, x.r = &factorLab{authLab: l, host: &x.host.schemaHost}, r
	return x
}

// on turns two-factor login on and signs in again.
func (x *credentialLab) on() {
	x.t.Helper()
	x.turnedOn()
	x.r.Session = x.signIn(x.code(0), "login_ok").Token
	x.r.Proof = x.proof("session", x.r.Session)
	x.at = x.at.Add(codePeriod * time.Second)
}

func (x *credentialLab) ask(action, target, body, want string) management.Response {
	x.t.Helper()
	r := x.r
	r.Action, r.Target, r.Key, r.Revision, r.Body = action, target, "", nil, []byte(body)
	return x.check(r, want)
}

var addBody = fmt.Sprintf(`{"registry":"ghcr.io","owner":"team","username":"%s","token":"%s"}`, registryUser, registryToken)

func (x *credentialLab) submission(op string, p *management.DeploymentPlan) management.Request {
	r := x.r
	r.Action, r.Target, r.Key, r.Revision = op, "", uuid.NewString(), nil
	r.Body = []byte(fmt.Sprintf(`{"registry":"ghcr.io","owner":"team","username":"%s","draftId":"%s","expectedRevision":0,"planDigest":"%s"}`, registryUser, p.Draft, p.Plan))
	return r
}

func (x *credentialLab) verify(r management.Request, server string, code []byte, want string) {
	x.t.Helper()
	v := r
	v.Action, v.Target, v.Body, v.Password, v.Code = "reauth", "", nil, []byte(testPassword), code
	v.Verification = &management.Verification{Environment: server, Operation: r.Action, Plan: testDigest}
	x.check(v, want)
}

// noToken searches the queue, the answers and the audit.
func (x *credentialLab) noToken(shown ...any) {
	x.t.Helper()
	var audit bytes.Buffer
	must(x.t, x.s.denied.flush(x.s.db))
	must(x.t, x.admin.Export(x.t.Context(), &audit))
	events, err := x.s.auditEvents(x.t.Context(), auditPage)
	must(x.t, err)
	data, err := json.Marshal(append(shown, events))
	must(x.t, err)
	found := map[string][]byte{"audit": audit.Bytes(), "answers": data, "printed": fmt.Appendf(nil, "%+v", shown)}
	var queue string
	must(x.t, x.s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&queue))
	files, err := filepath.Glob(queue + "*")
	must(x.t, err)
	if len(files) == 0 || audit.Len() == 0 {
		x.t.Fatal("nothing to search in")
	}
	for _, name := range files {
		if data, err := os.ReadFile(name); err == nil {
			found[filepath.Base(name)] = data
		}
	}
	for name, data := range found {
		for _, form := range testutil.Encoded(registryUser, registryToken) {
			if bytes.Contains(data, []byte(form)) {
				x.t.Errorf("%s holds the token", name)
			}
		}
	}
}

// Saving a login needs the password, and the code as well while two-factor
// login is on.
func TestCredentialAdmission(t *testing.T) {
	x := newCredentialLab(t)
	x.host.schema = 30
	x.host.refusal = Refusal("upgrade_required")
	if res := x.ask("credential-add_preview", "", addBody, "upgrade_required"); res.Command != UpgradeCommand {
		t.Fatal(res.Command)
	}
	for name, on := range map[string]bool{"off": false, "on": true} {
		t.Run(name, func(t *testing.T) { admitCredential(t, on) })
	}
}

func admitCredential(t *testing.T, on bool) {
	x := newCredentialLab(t)
	requires, code := []string{"password"}, []byte(nil)
	if on {
		x.on()
		requires, code = []string{"password", "code"}, x.code(0)
	}
	x.ask("credential-add_preview", x.host.binding.Environment, addBody, "invalid")
	res := x.ask("credential-add_preview", "", addBody, "deployment_preview")
	p := res.Deployment
	if !slices.Equal(p.Requires, requires) || p.Draft == "" || p.ServerID != x.host.binding.Server {
		t.Fatalf("%+v", p)
	}
	r := x.submission("credential-add", p)
	x.check(r, "reauth_required")
	if on {
		x.verify(r, p.ServerID, nil, "code_required") // The password alone is not enough.
		x.check(r, "reauth_required")
	}
	x.verify(r, p.ServerID, code, "verified")
	first := x.check(r, "accepted")
	if again := x.check(r, "replayed"); again.Submission.JobID != first.Submission.JobID {
		t.Fatal("a second job")
	}
	j, err := x.s.lookup(first.Submission.JobID)
	must(t, err)
	if j.Domain != serverLabel(p.ServerID) || j.Environment != p.ServerID {
		t.Fatalf("%+v", j)
	}
	if on {
		// It can be turned off at any time, also while a login is on its way.
		off := x.inSession("two_factor_off", x.r.Session)
		off.Password, off.Code = []byte(testPassword), x.code(1)
		x.check(off, "two_factor_saved")
	}
	x.noToken(res, first, j)
	// What exports and the inventory keep of the request does not depend on it.
	input, err := x.s.load(&j)
	must(t, err)
	mark := func(token string) []byte {
		in := *input.Selection
		in.Token = &token
		r := input
		r.Selection = &in
		data, err := json.Marshal(r)
		must(t, err)
		return x.s.requestFingerprint(j.Actor, j.Environment, r, data)
	}
	if !bytes.Equal(mark("one"), mark("two")) {
		t.Fatal("the fingerprint tells tokens apart")
	}

	x.host.actionFixture.execute = func(_ context.Context, _ Job, r Request, start func() bool) Result {
		in := r.Selection
		if r.Operation != "credential-add" || in.Registry != "ghcr.io" || in.Owner != "team" || in.Username != registryUser || in.Token == nil || *in.Token != registryToken || !start() {
			t.Error("the host got something else")
		}
		return Result{Success, "complete"}
	}
	run(t, x.queue)
	state(t, x.queue, j.ID, Success)
	assertCount(t, x.s.db, 1, "requests WHERE id=? AND payload IS NULL", j.ID)
	assertCount(t, x.s.db, 1, "audit WHERE event='credential-add.accepted'")
	status, err := x.queue.managementJob(t.Context(), &readHost{binding: j.Binding}, j.ID)
	must(t, err)
	x.noToken(status)
}

// Two-factor login can be turned on or taken away between the review and the
// submission. What counts is how it is where the job is accepted.
func TestCredentialRuleAtAcceptance(t *testing.T) {
	x := newCredentialLab(t)
	x.on()
	p := x.ask("credential-add_preview", "", addBody, "deployment_preview").Deployment
	r := x.submission("credential-add", p)
	x.verify(r, p.ServerID, x.code(0), "verified")
	_, err := x.s.db.Exec("DELETE FROM second_factor")
	must(t, err)
	x.check(r, "accepted")

	// What the password alone allowed ends when two-factor login is turned on.
	x = newCredentialLab(t)
	p = x.ask("credential-add_preview", "", addBody, "deployment_preview").Deployment
	r = x.submission("credential-add", p)
	x.verify(r, p.ServerID, nil, "verified")
	x.enroll(x.r.Session)
	x.confirm(r.Session, x.code(0), "two_factor_saved")
	x.check(r, "reauth_required")
	x.verify(r, p.ServerID, nil, "code_required")
	x.verify(r, p.ServerID, x.code(1), "verified")
	x.check(r, "accepted")
}

// Work that uses a saved login asks for nothing more, whether two-factor login
// is on, off, or was turned off while the login is saved.
func TestSavedCredentialUse(t *testing.T) {
	x := newCredentialLab(t)
	x.host.use.ID = uuid.NewString()
	body := fmt.Sprintf(`{"digest":"%s"}`, updateImage)
	use := func() {
		t.Helper()
		p := x.ask("update_preview", x.r.Target, body, "deployment_preview").Deployment
		if p.Credential == nil || p.Credential.ID != x.host.use.ID || len(p.Requires) != 0 {
			t.Fatalf("%+v", p)
		}
		r := x.r
		r.Action, r.Key, r.Revision = "update", uuid.NewString(), nil
		r.Body = []byte(fmt.Sprintf(`{"digest":"%s","expectedRevision":3,"planDigest":"%s"}`, updateImage, testDigest))
		x.check(r, "accepted")
		_, err := x.s.db.Exec("DELETE FROM requests; DELETE FROM api_actions")
		must(t, err)
	}
	use()
	x.on()
	use()
	off := x.inSession("two_factor_off", x.r.Session)
	off.Password, off.Code = []byte(testPassword), x.code(0)
	x.check(off, "two_factor_saved")
	use()
}

func TestCredentialDraftEnds(t *testing.T) {
	x := newCredentialLab(t)
	x.on()
	p := x.ask("credential-add_preview", "", addBody, "deployment_preview").Deployment
	x.at = x.at.Add(3 * time.Minute)
	x.check(x.submission("credential-add", p), "draft_expired")
	// One session never submits what another one typed.
	p = x.ask("credential-add_preview", "", addBody, "deployment_preview").Deployment
	other := x.signIn(x.code(0), "login_ok").Token
	r := x.submission("credential-add", p)
	r.Session, r.Proof = other, x.proof("session", other)
	x.check(r, "draft_expired")
	assertCount(t, x.s.db, 0, "requests")
}

// Removing one needs no code, also after two-factor login was taken away in
// the terminal. It holds up no site, and no site holds it up.
func TestCredentialRemoval(t *testing.T) {
	x := newCredentialLab(t)
	id := uuid.NewString()
	p := x.ask("credential-remove_preview", "", `{"credentialId":"`+id+`"}`, "deployment_preview").Deployment
	if len(p.Requires) != 0 || !slices.Equal(p.Sites, []string{"one.test"}) {
		t.Fatalf("%+v", p)
	}
	r := x.r
	r.Action, r.Target, r.Key, r.Revision = "credential-remove", "", uuid.NewString(), nil
	r.Body = []byte(fmt.Sprintf(`{"credentialId":"%s","expectedRevision":0,"planDigest":"%s"}`, id, testDigest))
	x.check(r, "accepted")
	site := x.r
	site.Action, site.Key = "restart", uuid.NewString()
	site.Body = []byte(fmt.Sprintf(`{"expectedRevision":3,"planDigest":"%s"}`, testDigest))
	x.check(site, "accepted")
}

// Someone else removed the credential between the review and the job.
func TestCredentialGone(t *testing.T) {
	x := newCredentialLab(t)
	r := x.r
	r.Action, r.Target, r.Key, r.Revision = "credential-remove", "", uuid.NewString(), nil
	r.Body = []byte(fmt.Sprintf(`{"credentialId":"%s","expectedRevision":0,"planDigest":"%s"}`, uuid.NewString(), testDigest))
	id := x.check(r, "accepted").Submission.JobID
	x.host.schemaHost.fake = x.host.actionFixture.fake
	x.host.execute = func(_ context.Context, _ Job, _ Request, start func() bool) Result {
		start()
		return Result{Failed, "not_found"}
	}
	run(t, x.queue)
	view := req("job")
	view.Session, view.Target = x.r.Session, id
	if got := x.check(view, "job").Job.ResultCode; got != "not_found" {
		t.Error(got)
	}
}

func TestPrivateImageLookup(t *testing.T) {
	x := newCredentialLab(t)
	const body = `{"image":"ghcr.io/team/shop:1.0"}`
	x.host.refusal = Refusal("image_private")
	if res := x.ask("image_lookup", "", body, "image_private"); res.Registry != "ghcr.io" || res.Credential != nil {
		t.Fatalf("%+v", res)
	}
	// A saved login works without two-factor login.
	x.host.use.ID, x.host.contacts = uuid.NewString(), 0
	x.host.use.LastCheck, x.host.refusal = "refused", Refusal("credential_refused")
	if res := x.ask("image_lookup", "", body, "credential_refused"); res.Registry != "ghcr.io" || res.Credential == nil || *res.Credential != x.host.use {
		t.Fatalf("%+v", res)
	}
	x.host.refusal = nil
	x.ask("image_lookup", "", body, "image_lookup")
	x.on()
	if x.ask("image_lookup", "", body, "image_lookup"); x.host.contacts != 3 {
		t.Fatal(x.host.contacts)
	}
}

func TestCredentialListRead(t *testing.T) {
	x := newCredentialLab(t)
	read := func(want string) management.Response {
		t.Helper()
		r := x.r
		r.Action, r.Target, r.Key, r.Revision, r.Body, r.Proof, r.Origin = "credentials", "", "", nil, nil, "", ""
		return x.check(r, want)
	}
	if res := read("credentials"); res.Registries == nil || res.Registries.Items == nil || len(res.Registries.Items) != 0 {
		t.Fatalf("%+v", res.Registries)
	}
	x.host.list = []management.SavedCredential{{ID: uuid.NewString(), Registry: "ghcr.io", Username: registryUser, Sites: []string{}}}
	if res := read("credentials"); len(res.Registries.Items) != 1 {
		t.Fatal(res.Registries)
	}
	x.host.refusal = Refusal("upgrade_required")
	if res := read("upgrade_required"); res.Command != UpgradeCommand {
		t.Fatal(res.Command)
	}
	x.r.Session = ""
	read("session")
}
