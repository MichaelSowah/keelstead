// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate/certtest"
	"github.com/keelstead/keelstead/internal/management"
)

// factorNames also reviews names and certificates.
type factorNames struct {
	*factorHost
	names *namesFixture
}

func (h *factorNames) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	return h.names.ManagementDeployment(ctx, id, op, in)
}

// With two-factor login on, signing in asks for the code. The password actions
// for names, commands, cron jobs and workers follow the rule of every other
// one: they ask for the password again, and a code given with it must be right.
func TestPasswordActionsWithTwoFactor(t *testing.T) {
	type M = map[string]any
	const image = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	leaf := certtest.Leaf(t, nil, "one.test")
	for name, body := range map[string]M{
		"env-unset":           {"name": "MODE"}, // One from before, to compare.
		"commands-save":       {"commandSet": M{"migration": nil, "commands": []M{{"text": "php glueful cache:clear", "limit": 5}}}},
		"cron-save":           {"cron": M{"name": "Reports", "schedule": "0 6 * * *", "command": M{"text": "php glueful reports:send", "limit": 60}, "on": true}},
		"worker-save":         {"group": "default", "replicas": 1, "definitionId": "own", "command": "php glueful queue:work", "drainSeconds": 30},
		"domain-main":         {"names": []string{"www.one.test"}},
		"certificate-install": {"names": []string{"one.test"}, "key": string(leaf.Key(t)), "certificate": string(leaf.PEM())},
		"update":              {"digest": image, "backup": true, "migrate": true},
		"setup":               nil,
	} {
		t.Run(name, func(t *testing.T) {
			l, h, r := actionLab(t)
			host := &factorHost{actionFixture: h, schemaHost: schemaHost{schema: 32}}
			l.queue.host = &factorNames{host, &namesFixture{actionFixture: h}}
			f := &factorLab{authLab: l, host: &host.schemaHost}
			l.at = time.Unix(l.at.Unix()/codePeriod*codePeriod+10, 0)
			f.turnedOn()
			if res := l.handle(t.Context(), l.credentials()); res.Code == "login_ok" {
				t.Fatal("signed in without a code")
			}
			r.Session = f.signIn(f.code(0), "login_ok").Token
			r.Proof = l.proof("session", r.Session)

			preview := r
			preview.Action, preview.Key = name+"_preview", ""
			if preview.Body, _ = json.Marshal(body); name == "setup" {
				preview = setupReview(r, "shop.test")
				preview.Body = bytes.Replace(preview.Body, []byte(`"migrate":true`), []byte(`"migrate":false,"commandSet":{"migration":null,"commands":[{"text":"php glueful cache:clear","limit":5}]}`), 1)
			}
			p := l.check(preview, "deployment_preview").Deployment
			if !slices.Equal(p.Requires, []string{"password"}) {
				t.Fatal("asks for", p.Requires)
			}
			submit, target := r, r.Target
			submit.Action, submit.Key = name, uuid.NewString()
			if name == "setup" {
				submit, target = setupSubmit(r, p), p.Environment
			} else {
				plan := M{"expectedRevision": 3, "planDigest": testDigest}
				for k, v := range body {
					plan[k] = v
				}
				if p.Draft != "" {
					delete(plan, "key")
					delete(plan, "certificate")
					plan["draftId"] = p.Draft
				}
				submit.Body, _ = json.Marshal(plan)
			}
			l.check(submit, "reauth_required")
			v := submit
			v.Action, v.Target, v.Body = "reauth", "", nil
			v.Verification = &management.Verification{Environment: target, Operation: name, Plan: p.Plan}
			v.Password, v.Code = []byte(testPassword), f.wrongCode()
			l.check(v, "reauth_denied")
			l.check(submit, "reauth_required")
			l.at = l.at.Add(time.Second)
			v.Code = nil
			l.check(v, "verified")
			l.check(submit, "accepted")
		})
	}
}
