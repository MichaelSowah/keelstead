// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"strings"
	"testing"
)

func TestStagingControls(t *testing.T) {
	s := Site{ID: "preview-a", Spec: Spec{Type: "go"}, EnvironmentName: "staging"}
	controls := s.StagingControls()
	for _, k := range []string{"EMAIL", "PAYMENTS", "WEBHOOKS", "QUEUE", "SCHEDULER"} {
		if controls["KEELSTEAD_"+k] != "disabled" {
			t.Fatal("enabled", k)
		}
	}
	if controls["APP_ENV"] != "staging" || controls["KEELSTEAD_QUEUE_NAMESPACE"] != "staging-preview-a" || controls["MAIL_MAILER"] != "array" || controls["MAILER_DSN"] != "null://null" {
		t.Fatal("unexpected defaults")
	}
	var env []string
	for k, v := range controls {
		env = append(env, k+"="+v)
		if s.CheckIntegrations(map[string]Setting{k: {Value: "conflicting"}}) == nil {
			t.Fatal(k)
		}
		if err := s.CheckIntegrations(map[string]Setting{k: {Value: v}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.VerifyIntegrations(env); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"MAIL_URL", "SMTP_HOST", "STRIPE_SECRET_KEY", "PAYPAL_CLIENT_SECRET", "WEBHOOK_URL", "QUEUE_URL", "REDIS_URL", "SQS_QUEUE", "scheduler_enabled"} {
		const secret = "private-fixture"
		if err := s.CheckIntegrations(map[string]Setting{k: {Value: secret, Secret: true}}); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("setting guard", k)
		}
		if s.CheckIntegrations(map[string]Setting{k: {Link: "DATABASE_URL", Secret: true}}) == nil {
			t.Fatal("link guard", k)
		}
		if err := s.VerifyIntegrations(append(env, k+"="+secret)); err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("image guard", k)
		}
		if err := s.CheckIntegrations(map[string]Setting{k: {Unset: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if s.VerifyIntegrations(env[1:]) == nil || s.VerifyIntegrations(append(env, env[0])) == nil {
		t.Fatal("accepted incomplete or duplicate controls")
	}
	s.ID = "preview-b"
	if s.VerifyIntegrations(env) == nil {
		t.Fatal("reused old queue namespace")
	}
	s.EnvironmentName = "production"
	if s.StagingControls() != nil || s.VerifyIntegrations([]string{"MAIL_HOST=fixture"}) != nil || s.CheckIntegrations(map[string]Setting{"APP_ENV": {Value: "production"}}) != nil {
		t.Fatal("changed production settings")
	}
}
