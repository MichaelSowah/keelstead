// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"fmt"
	"strings"
)

// Recovery copies keep their original scope for authenticated records,
// while sharing the network and integration restrictions of previews.
func (s Site) Isolated() bool { return s.Recovery || s.EnvironmentName == "staging" }

// Keep the original settings encrypted. Remove conflicting live adapter
// settings from the recovery runtime before injecting preview controls.
func (s Site) FilterRecovery(values map[string]Setting) {
	if !s.Recovery {
		return
	}
	controls := s.StagingControls()
	for k, v := range values {
		if checkIntegration(k, v.Value, controls) != nil {
			delete(values, k)
		}
	}
}

// StagingControls supplies the same application contract to web processes,
// CI releases, migrations and one-offs. The bridge policy and separate
// credentials enforce isolation even for images without an adapter.
func (s Site) StagingControls() map[string]string {
	if !s.Isolated() || s.Direct() {
		return nil
	}
	return map[string]string{
		"APP_ENV":                   "staging",
		"KEELSTEAD_ENVIRONMENT":     "staging",
		"KEELSTEAD_EMAIL":           "disabled",
		"KEELSTEAD_PAYMENTS":        "disabled",
		"KEELSTEAD_WEBHOOKS":        "disabled",
		"KEELSTEAD_QUEUE":           "disabled",
		"KEELSTEAD_QUEUE_NAMESPACE": "staging-" + s.ID,
		"KEELSTEAD_SCHEDULER":       "disabled",
		"MAIL_MAILER":               "array",
		"MAILER_DSN":                "null://null",
		"EMAIL_ENABLED":             "false",
		"PAYMENTS_ENABLED":          "false",
		"WEBHOOKS_ENABLED":          "false",
		"QUEUE_ENABLED":             "false",
		"SCHEDULER_ENABLED":         "false",
	}
}

// Refuse common live endpoints or credentials rather than guessing if they
// are sandbox values. This is an explicit list, not secret detection.
func checkIntegration(key, value string, controls map[string]string) error {
	k := strings.ToUpper(key)
	if expected, ok := controls[k]; ok && (key != k || value != expected) {
		return fmt.Errorf("%s conflicts with managed staging settings", k)
	}
	switch k {
	case "MAIL_URL", "MAIL_HOST", "SMTP_URL", "SMTP_HOST", "STRIPE_SECRET", "STRIPE_SECRET_KEY", "PAYPAL_CLIENT_SECRET", "WEBHOOK_URL", "WEBHOOK_SECRET", "QUEUE_URL", "REDIS_URL", "SQS_QUEUE":
		if value != "" {
			return fmt.Errorf("%s must be empty in staging", k)
		}
	}
	return nil
}

func (s Site) CheckIntegrations(batch map[string]Setting) error {
	controls := s.StagingControls()
	if controls == nil {
		return nil
	}
	for k, v := range batch {
		// An unset may be needed to repair a pre-policy configuration.
		if !v.Unset {
			// A link has its value once the site starts.
			if err := checkIntegration(k, v.Value+v.Link, controls); err != nil {
				return err
			}
		}
	}
	return nil
}

// Check the effective Docker configuration including defaults from the
// image. Reject ambiguous values before the application executes.
func (s Site) VerifyIntegrations(env []string) error {
	controls := s.StagingControls()
	if controls == nil {
		return nil
	}
	found := make(map[string]bool, len(controls))
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if err := checkIntegration(key, value, controls); err != nil {
			return err
		}
		if _, managed := controls[key]; managed {
			if found[key] {
				return errors.New("duplicate staging control")
			}
			found[key] = true
		}
	}
	if len(found) != len(controls) {
		return errors.New("missing staging controls; deploy a fresh candidate")
	}
	return nil
}
