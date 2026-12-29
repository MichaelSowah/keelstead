// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/testutil"
)

// appCode is what an authenticator app shows this many steps from now.
func appCode(t *testing.T, key string, steps int64) []byte {
	t.Helper()
	secret, err := base32.StdEncoding.DecodeString(key)
	must(t, err)
	sum := hmac.New(sha1.New, secret)
	binary.Write(sum, binary.BigEndian, time.Now().Unix()/30+steps)
	h := sum.Sum(nil)
	return fmt.Appendf(nil, "%06d", (binary.BigEndian.Uint32(h[h[19]&15:])&0x7fffffff)%1000000)
}

// The whole way: the real sign-in, queue, inventory, Docker client and
// registry. Only the containers are not real.
func TestCredentialThroughDashboard(t *testing.T) {
	requireBackupLab(t)
	actionLabHelper(t)
	x := newPrivateLab(t, 31)
	s := func() site.Site {
		x.registry.Set(testutil.Mode{Public: true})
		defer x.registry.Set(testutil.Mode{})
		return x.site(t)
	}()
	ctx := t.Context()
	queue := filepath.Join(x.host.data, "queue.db")
	admin, err := agent.OpenAdmin(queue)
	must(t, err)
	password := uuid.NewString()
	must(t, admin.Password(ctx, false, []byte(password)))
	must(t, admin.Control(ctx, "api.enable"))
	must(t, admin.Close())
	q, err := agent.Open(queue, read(t, x.host.key()), x.SiteManager)
	must(t, err)
	const host = "dashboard.localhost:9443"
	call := q.Management(func() string { return host })
	var shown []any
	ask := func(want string, r management.Request) management.Response {
		t.Helper()
		r.Host = host
		if r.Action != "session" && r.Action != "job" && r.Action != "credentials" && r.Action != "audit" {
			r.Origin = "https://" + host
		}
		out := call(ctx, r)
		shown = append(shown, out)
		if out.Code != want {
			t.Fatal(r.Action, out.Code, "expected", want)
		}
		return out
	}
	challenge := ask("challenge", management.Request{Action: "session"})
	login := ask("login_ok", management.Request{Action: "login", Challenge: challenge.Challenge, Proof: challenge.Proof, Password: []byte(password)})
	signed := func(r management.Request) management.Request {
		r.Session, r.Proof = login.Token, login.Proof
		return r
	}
	body := func(v any) []byte { data, err := json.Marshal(v); must(t, err); return data }
	form := addShop(registryToken)
	add := signed(management.Request{Action: "credential-add_preview", Body: body(form)})
	if p := ask("deployment_preview", add).Deployment; !slices.Equal(p.Requires, []string{"password"}) {
		t.Fatal(p.Requires)
	}

	enroll := ask("two_factor_key", signed(management.Request{Action: "two_factor_enroll", Password: []byte(password)}))
	ask("two_factor_saved", signed(management.Request{Action: "two_factor_confirm", Code: appCode(t, enroll.Factor.Key, -1)}))
	lookup := signed(management.Request{Action: "image_lookup", Body: []byte(`{"image":"` + stageRepo + `:2.0"}`)})
	if out := ask("image_private", lookup); out.Registry != "ghcr.io" {
		t.Fatal(out.Registry)
	}

	p := ask("deployment_preview", add).Deployment
	form.Token, form.Draft = nil, p.Draft
	add = signed(management.Request{Action: "credential-add", Key: uuid.NewString(), Body: body(management.Confirmation{Selection: form, Plan: p.Plan})})
	ask("reauth_required", add)
	ask("verified", signed(management.Request{Action: "reauth", Key: add.Key, Password: []byte(password), Code: appCode(t, enroll.Factor.Key, 0),
		Verification: &management.Verification{Environment: p.ServerID, Operation: "credential-add", Plan: p.Plan}}))
	id := ask("accepted", add).Submission.JobID
	noToken(t, labRoot(x.SiteManager)) // It waits in the queue, sealed.

	a := agentLab{t, filepath.Join(t.TempDir(), "a.sock")}
	if len(a.path) > 100 {
		dir, err := os.MkdirTemp("/tmp", "ks-a-")
		must(t, err)
		t.Cleanup(func() { os.RemoveAll(dir) })
		a.path = filepath.Join(dir, "a.sock")
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- q.Serve(run, a.path) }()
	for range 500 {
		if _, err = os.Stat(a.path); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.wait(id, agent.Success)
	job := func(id string) management.JobStatus {
		t.Helper()
		out := ask("job", signed(management.Request{Action: "job", Target: id}))
		return *out.Job
	}
	job(id)
	list := ask("credentials", signed(management.Request{Action: "credentials"})).Registries.Items
	if len(list) != 1 || !slices.Equal(list[0].Sites, []string{s.Domain}) {
		t.Fatalf("%+v", list)
	}
	found := ask("image_lookup", lookup).Image
	if found.Digest != x.second || found.Credential == nil {
		t.Fatalf("%+v", found)
	}
	update := func(want string) string {
		t.Helper()
		in := management.Selection{Digest: x.second}
		p := ask("deployment_preview", signed(management.Request{Action: "update_preview", Target: s.ID, Body: body(in)})).Deployment
		if p.Credential == nil || p.Credential.ID != list[0].ID {
			t.Fatal(p.Credential)
		}
		id := ask("accepted", signed(management.Request{Action: "update", Target: s.ID, Key: uuid.NewString(), Body: body(management.Confirmation{Selection: in, Plan: p.Plan, Expected: p.Revision})})).Submission.JobID
		a.wait(id, want)
		return id
	}
	x.registry.Account(registryUser, "renewed")
	if got := job(update(agent.Failed)); got.ResultCode != "credential_refused" || got.Registry != "ghcr.io" {
		t.Fatalf("%+v", got)
	}
	x.registry.Account(registryUser, registryToken)
	job(update(agent.Success))
	// The saved login keeps working when two-factor login is turned off.
	ask("two_factor_saved", signed(management.Request{Action: "two_factor_off", Password: []byte(password), Code: appCode(t, enroll.Factor.Key, 1)}))
	if again := ask("image_lookup", lookup).Image; again.Digest != x.second || again.Credential == nil {
		t.Fatalf("%+v", again)
	}
	job(update(agent.Success))
	if s, err = x.recorded(s.Domain); err != nil || s.Active.Image != stageRepo+"@"+x.second {
		t.Fatal(s.Active, err)
	}
	remove := management.Selection{Credential: list[0].ID}
	p = ask("deployment_preview", signed(management.Request{Action: "credential-remove_preview", Body: body(remove)})).Deployment
	if len(p.Requires) != 0 || !slices.Equal(p.Sites, []string{s.Domain}) {
		t.Fatalf("%+v", p)
	}
	id = ask("accepted", signed(management.Request{Action: "credential-remove", Key: uuid.NewString(), Body: body(management.Confirmation{Selection: remove, Plan: p.Plan})})).Submission.JobID
	a.wait(id, agent.Success)
	ask("audit", signed(management.Request{Action: "audit"}))
	cancel()
	must(t, <-done)
	must(t, q.Close())
	admin, err = agent.OpenAdmin(queue)
	must(t, err)
	var audit bytes.Buffer
	must(t, admin.Export(ctx, &audit))
	must(t, admin.Close())
	if !strings.Contains(audit.String(), "credential-add") {
		t.Fatal("not in the audit")
	}
	noToken(t, labRoot(x.SiteManager), append(shown, audit.String())...)
}
