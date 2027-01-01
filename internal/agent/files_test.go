// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/management"
)

// sentHost keeps what the agent asks for.
type sentHost struct {
	*credentialsHost
	refused error
	secrets []bool
	pieces  [][]byte
	check   management.CheckInput
	site    string
}

func (h *sentHost) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	if !management.AccessAction(op) {
		return h.credentialsHost.ManagementDeployment(ctx, id, op, in)
	}
	b := serverBinding(h.binding.Server, h.binding.Inventory)
	return management.DeploymentPlan{Action: op, Domain: "SERVER", ServerID: b.Server, Plan: testDigest, Access: &management.AccessUse{Kind: in.Kind, Name: in.Name, Token: in.WithToken}}, b, h.refused
}
func (h *sentHost) UploadBegin(_ context.Context, in management.UploadInput) (management.Upload, error) {
	return management.Upload{ID: testUpload, Size: in.Size, Name: in.Name, State: "sending"}, h.refused
}
func (h *sentHost) UploadPiece(_ context.Context, id string, n int64, data []byte) (management.Upload, error) {
	h.pieces = append(h.pieces, bytes.Clone(data))
	return management.Upload{ID: id, Next: n + 1}, h.refused
}
func (h *sentHost) UploadFinish(_ context.Context, id string, in management.UploadInput) (management.Upload, error) {
	return management.Upload{ID: id, State: "done"}, h.refused
}
func (h *sentHost) UploadCancel(context.Context, string) error { return h.refused }
func (h *sentHost) Upload(_ context.Context, id string) (management.Upload, error) {
	return management.Upload{ID: id}, h.refused
}
func (h *sentHost) ManagementCheckBegin(_ context.Context, id string, in management.CheckInput) (management.FileCheck, error) {
	h.site, h.check = id, in
	return management.FileCheck{ID: testUpload, State: "running"}, h.refused
}
func (h *sentHost) ManagementCheckStop(_ context.Context, id string) (management.FileCheck, error) {
	return management.FileCheck{ID: id, State: "stopped"}, h.refused
}
func (h *sentHost) ManagementCheck(_ context.Context, id string) (management.FileCheck, error) {
	return management.FileCheck{ID: id}, h.refused
}
func (h *sentHost) ManagementCommits(_ context.Context, id string, now bool) (management.CommitList, error) {
	return management.CommitList{Branch: "main"}, h.refused
}
func (h *sentHost) ManagementPHPInstall(_ context.Context, version string) (management.PHPImage, error) {
	return management.PHPImage{PHP: version, State: "installing"}, h.refused
}
func (h *sentHost) ManagementFiles(context.Context, string) (management.SiteFiles, error) {
	return management.SiteFiles{Version: "8.5"}, h.refused
}
func (h *sentHost) ManagementAccess(context.Context) (management.AccessList, error) {
	return management.AccessList{Items: []management.SavedAccess{}}, h.refused
}

func (h *sentHost) ManagementWordPress(context.Context, string) (management.WordPressState, error) {
	return management.WordPressState{Version: "7.2"}, h.refused
}
func (h *sentHost) ManagementWordPressLook(context.Context, string) (management.WordPressState, error) {
	return management.WordPressState{Checking: true}, h.refused
}
func (h *sentHost) ManagementPackages(_ context.Context, _ string, in management.PackageSearch) (management.WordPressPackages, error) {
	return management.WordPressPackages{Items: []management.WordPressPackage{{ID: in.Query}}}, h.refused
}

const testUpload = "7b6b1c1e-6a3c-4f5e-9d53-0d6b0d2a1f11"

func newSentLab(t *testing.T) (*credentialLab, *sentHost) {
	x := newCredentialLab(t)
	h := &sentHost{credentialsHost: x.host}
	x.queue.host = h
	return x, h
}

func piece(x *credentialLab, n int64, data []byte) management.Request {
	r := x.r
	r.Action, r.Target, r.Key, r.Revision, r.Body = management.UploadPiece, testUpload, "", &n, data
	return r
}

func TestFilesNow(t *testing.T) {
	x, h := newSentLab(t)
	id := x.host.binding.Environment
	sum := fmt.Sprintf(`{"size":3,"sha256":"%064d"}`, 0)
	x.ask(management.UploadBegin, "", `{"name":"shop.zip","size":3}`, management.UploadBegin)
	x.check(piece(x, 0, []byte("abc")), management.UploadPiece)
	x.ask(management.UploadFinish, testUpload, sum, management.UploadFinish)
	x.ask("upload", testUpload, "", "upload")
	x.ask(management.UploadCancel, testUpload, `{}`, management.UploadCancel)
	x.ask(management.CheckBegin, id, `{"source":"git"}`, management.CheckBegin)
	if h.site != id || h.check.Source != "git" {
		t.Fatal(h.site, h.check)
	}
	x.ask(management.CheckBegin, "", `{"source":"git","repository":"acme/shop"}`, management.CheckBegin)
	x.ask("check", testUpload, "", "check")
	x.ask(management.CheckStop, testUpload, `{}`, management.CheckStop)
	x.ask(management.CommitsLookup, id, `{"now":true}`, management.CommitsLookup)
	if res := x.ask(management.PHPInstall, "", `{"phpVersion":"8.6"}`, management.PHPInstall); res.PHP == nil || res.PHP.State != "installing" {
		t.Fatalf("%+v", res)
	}
	x.ask("files", id, "", "files")
	if res := x.ask(management.WordPressRead, id, "", management.WordPressRead); res.WordPress == nil || res.WordPress.Version != "7.2" {
		t.Fatalf("%+v", res)
	}
	if res := x.ask(management.WordPressLook, id, `{}`, management.WordPressLook); res.WordPress == nil || !res.WordPress.Checking {
		t.Fatalf("%+v", res)
	}
	if res := x.ask(management.WordPressSearch, id, `{"kind":"plugin","query":"mail"}`, management.WordPressSearch); res.Packages == nil || res.Packages.Items[0].ID != "mail" {
		t.Fatalf("%+v", res)
	}
	x.ask("access", "", "", "access")
	assertCount(t, x.s.db, 0, "requests")
	for event, n := range map[string]int{"files.upload": 1, "files.cancel": 1, "files.check": 2, "files.stop": 1, "files.php": 1} {
		assertCount(t, x.s.db, n, "audit WHERE event=? AND outcome='accepted'", event)
	}
	events, err := x.s.auditEvents(t.Context(), everything, auditFilter{}, auditPage)
	must(t, err)
	if !slices.ContainsFunc(events, func(e management.AuditEvent) bool { return e.Event == "files.check" && e.Target == id }) {
		t.Fatal("the page does not show it", events)
	}
}

func TestFilesNowRefuses(t *testing.T) {
	x, h := newSentLab(t)
	id := x.host.binding.Environment
	good := x.r
	good.Action, good.Target, good.Body, good.Key, good.Revision = management.CheckStop, testUpload, []byte(`{}`), "", nil
	x.check(good, management.CheckStop)
	for want, change := range map[string]func(*management.Request){
		"session": func(r *management.Request) { r.Session = "gone" },
		"csrf":    func(r *management.Request) { r.Proof = "wrong" },
		"origin":  func(r *management.Request) { r.Origin = "https://other.test" },
	} {
		r := good
		change(&r)
		x.check(r, want)
	}
	for _, wrong := range [][3]string{
		{management.UploadBegin, testUpload, `{"name":"a.zip","size":3}`},
		{management.UploadBegin, "", `{"name":"../a.zip","size":3}`},
		{management.UploadBegin, "", `{"name":"a.zip","size":0}`},
		{management.UploadFinish, testUpload, `{"size":3}`},
		{management.UploadCancel, testUpload, `{"a":1}`},
		{management.CheckBegin, id, `{"source":"git","repository":"evil/other"}`}, // Changing the source needs the password.
		{management.CheckBegin, id, `{"source":"files"}`},
		{management.CheckStop, "no-id", `{}`},
		{management.CommitsLookup, id, `[]`},
		{management.PHPInstall, "", `{"phpVersion":"latest"}`}, {management.PHPInstall, id, `{"phpVersion":"8.6"}`},
		{management.WordPressRead, "", ""}, {management.WordPressLook, "", `{}`}, {management.WordPressLook, id, `{"now":true}`}, {management.WordPressSearch, id, `{"kind":"core","query":"x"}`},
		{"access", id, ""}, {"files", "", ""}, {"upload", "", ""}, {"check", "x", ""},
	} {
		x.ask(wrong[0], wrong[1], wrong[2], "invalid")
	}
	x.check(piece(x, 0, nil), "invalid")
	x.check(piece(x, 0, make([]byte, management.PieceSize+1)), "invalid")
	r := piece(x, 0, []byte("abc"))
	r.Revision = nil
	x.check(r, "invalid")
	if len(h.pieces) != 0 {
		t.Fatal("a refused piece reached the host")
	}
	until := x.at.Add(time.Hour).UTC().Truncate(time.Second)
	h.refused = &management.CheckRefusal{Code: "rate_limited", Until: until.Format(time.RFC3339), Text: "for the terminal"}
	if res := x.ask(management.CommitsLookup, id, `{}`, "rate_limited"); res.Refusal == nil || res.Refusal.Until != until.Format(time.RFC3339) || res.Retry < 3590 || res.Retry > 3600 {
		t.Fatalf("%+v", res)
	}
	x.lookups.Add(2) // Two are on their way to GitHub.
	x.ask(management.CommitsLookup, id, `{}`, "busy")
	x.ask(management.WordPressSearch, id, `{"kind":"plugin","query":"mail"}`, "busy")
	x.lookups.Add(-2)
	h.refused = Refusal("upload_limit")
	x.ask(management.UploadBegin, "", `{"name":"a.zip","size":3}`, "upload_limit")
	assertCount(t, x.s.db, 0, "audit WHERE event='files.upload'")
}

// The largest piece of a ZIP fits into the message to the agent with room for
// everything around it.
func TestPieceFitsTheMessage(t *testing.T) {
	x, _ := newSentLab(t)
	r := piece(x, 1066, bytes.Repeat([]byte{0xff}, management.PieceSize))
	r.Origin = "https://ks-7b6b1c1e-6a3c-4f5e-9d53-0d6b0d2a1f11.localhost:9443"
	data, err := json.Marshal(struct {
		Protocol int
		Version  string
		*management.Request
	}{management.Protocol, "v0.4.5-rc.10", &r})
	must(t, err)
	if len(data) > management.MaxSettingFrame-4096 {
		t.Fatal(len(data), management.MaxSettingFrame)
	}
}

const accessBody = `{"kind":"github","name":"acme","token":"` + registryToken + `"}`

func (x *credentialLab) accessJob(op string, p *management.DeploymentPlan) management.Request {
	r := x.r
	r.Action, r.Target, r.Key, r.Revision = op, "", uuid.NewString(), nil
	r.Body = fmt.Appendf(nil, `{"kind":"github","name":"acme","draftId":"%s","expectedRevision":0,"planDigest":"%s"}`, p.Draft, p.Plan)
	return r
}

// Saving a token needs the password, and the code as well while two-factor
// login is on.
func TestAccessAdmission(t *testing.T) {
	for name, on := range map[string]bool{"off": false, "on": true} {
		t.Run(name, func(t *testing.T) { admitAccess(t, on) })
	}
}

func admitAccess(t *testing.T, on bool) {
	x, _ := newSentLab(t)
	requires, code := []string{"password"}, []byte(nil)
	if on {
		x.on()
		requires, code = []string{"password", "code"}, x.code(0)
	}
	for op, body := range map[string]string{"access-remove": `{"credentialId":"` + testUpload + `"}`, "access-replace": `{"credentialId":"` + testUpload + `","token":"` + registryToken + `"}`} {
		if p := x.ask(op+"_preview", "", body, "deployment_preview").Deployment; !slices.Equal(p.Requires, requires) {
			t.Fatalf("%s %+v", op, p)
		}
	}
	res := x.ask("access-add_preview", "", accessBody, "deployment_preview")
	p := res.Deployment
	if !slices.Equal(p.Requires, requires) || p.Draft == "" || p.Access == nil || !p.Access.Token {
		t.Fatalf("%+v", p)
	}
	r := x.accessJob("access-add", p)
	x.check(r, "reauth_required")
	if on {
		x.verify(r, p.ServerID, nil, "code_required")
		x.check(r, "reauth_required")
	}
	x.verify(r, p.ServerID, code, "verified")
	first := x.check(r, "accepted")
	x.check(r, "replayed")
	if on {
		// The secret in the memory of the agent stays for the job.
		off := x.inSession("two_factor_off", x.r.Session)
		off.Password, off.Code = []byte(testPassword), x.code(1)
		x.check(off, "two_factor_saved")
	}
	j, err := x.s.lookup(first.Submission.JobID)
	must(t, err)
	x.noToken(res, first, j)
	x.host.actionFixture.execute = func(_ context.Context, _ Job, r Request, start func() bool) Result {
		in := r.Selection
		if r.Operation != "access-add" || in.Kind != "github" || in.Name != "acme" || !in.WithToken || string(in.Secret) != registryToken || !start() {
			t.Errorf("the host got something else: %+v", in)
		}
		return Result{Success, "complete"}
	}
	run(t, x.queue)
	state(t, x.queue, j.ID, Success)
	status, err := x.queue.managementJob(t.Context(), &readHost{binding: j.Binding}, everything, j.ID)
	must(t, err)
	x.noToken(status)
}

// Removing a secret takes a right away, so the password is enough. While
// two-factor login is on, the code belongs to it.
func TestAccessRemoval(t *testing.T) {
	x, _ := newSentLab(t)
	body := `{"credentialId":"` + testUpload + `"}`
	job := func(want ...string) (management.Request, string) {
		t.Helper()
		p := x.ask("access-remove_preview", "", body, "deployment_preview").Deployment
		if !slices.Equal(p.Requires, want) || p.Draft != "" {
			t.Fatalf("%+v", p)
		}
		r := x.r
		r.Action, r.Target, r.Key, r.Revision = "access-remove", "", uuid.NewString(), nil
		r.Body = fmt.Appendf(nil, `{"credentialId":"%s","expectedRevision":0,"planDigest":"%s"}`, testUpload, p.Plan)
		return r, p.ServerID
	}
	done := func(r management.Request) {
		t.Helper()
		id := x.check(r, "accepted").Submission.JobID
		x.host.actionFixture.execute = func(_ context.Context, _ Job, r Request, start func() bool) Result {
			if r.Operation != "access-remove" || r.Selection.Credential != testUpload || !start() {
				t.Errorf("%+v", r.Selection)
			}
			return Result{Success, "complete"}
		}
		run(t, x.queue)
		state(t, x.queue, id, Success)
	}
	r, server := job("password")
	x.check(r, "reauth_required")
	x.verify(r, server, nil, "verified")
	done(r)
	// Turning two-factor login on ends what the password alone allowed.
	x.enroll(x.r.Session)
	r, server = job("password")
	x.verify(r, server, nil, "verified")
	x.confirm(r.Session, x.code(0), "two_factor_saved")
	x.check(r, "reauth_required")
	// What was prepared before is still good, but now it needs the code.
	x.verify(r, server, nil, "code_required")
	x.check(r, "reauth_required")
	x.verify(r, server, x.code(1), "verified")
	done(r)

	x.at = x.at.Add(2 * codePeriod * time.Second)
	r, server = job("password", "code")
	x.check(r, "reauth_required")
	x.verify(r, server, nil, "code_required")
	x.check(r, "reauth_required")
	x.verify(r, server, x.code(1), "verified")
	done(r)
}

// The secret is only in the memory of the agent. After a restart the job says
// so, and never saves an empty one.
func TestAccessAfterRestart(t *testing.T) {
	x, _ := newSentLab(t)
	x.on()
	p := x.ask("access-add_preview", "", accessBody, "deployment_preview").Deployment
	r := x.accessJob("access-add", p)
	x.verify(r, p.ServerID, x.code(0), "verified")
	id := x.check(r, "accepted").Submission.JobID
	x.queue.keys.drop(id)
	x.host.actionFixture.execute = func(_ context.Context, _ Job, r Request, _ func() bool) Result {
		if !r.Selection.WithToken || len(r.Selection.Secret) != 0 {
			t.Error("the host cannot tell")
		}
		return Result{Failed, "draft_expired"}
	}
	run(t, x.queue)
	state(t, x.queue, id, Failed)
}
