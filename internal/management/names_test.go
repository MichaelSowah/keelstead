// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/certificate"
)

const pemKey = "-----BEGIN PRIVATE KEY-----\nVERYSECRET\n-----END PRIVATE KEY-----\n"

func body(t *testing.T, fields ...any) []byte {
	t.Helper()
	m := map[string]any{}
	for i := 0; i < len(fields); i += 2 {
		m[fields[i].(string)] = fields[i+1]
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseNames(t *testing.T) {
	plan, draft := strings.Repeat("a", 64), "00000000-0000-4000-8000-000000000000"
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("n%d.example.org", i)
	}
	for name, c := range map[string]struct {
		action string
		data   []byte
		ok     bool
	}{
		"add":                {"domain-add_preview", body(t, "names", []string{"www.a.test", "b.a.test"}, "mode", "serve"), true},
		"send":               {"domain-add", body(t, "names", []string{"www.a.test"}, "mode", "redirect", "expectedRevision", 2, "planDigest", plan), true},
		"twenty":             {"domain-add_preview", body(t, "names", many[:20], "mode", "redirect"), true},
		"remove":             {"domain-remove_preview", body(t, "names", []string{"www.a.test"}), true},
		"main":               {"domain-main_preview", body(t, "names", []string{"www.a.test"}), true},
		"automatic for all":  {"certificate-automatic_preview", body(t, "all", true), true},
		"install":            {"certificate-install_preview", body(t, "all", true, "key", pemKey, "certificate", "c"), true},
		"install with chain": {"certificate-install_preview", body(t, "names", many, "key", pemKey, "certificate", "c", "chain", "d"), true},
		"install, send":      {"certificate-install", body(t, "all", true, "draftId", draft, "expectedRevision", 1, "planDigest", plan), true},

		"nothing":            {"domain-add_preview", body(t, "names", []string{}, "mode", "serve"), false},
		"too many":           {"domain-add_preview", body(t, "names", many, "mode", "serve"), false},
		"twice":              {"domain-add_preview", body(t, "names", []string{"a.test", "a.test"}, "mode", "serve"), false},
		"wildcard":           {"domain-add_preview", body(t, "names", []string{"*.a.test"}, "mode", "serve"), false},
		"capitals":           {"domain-add_preview", body(t, "names", []string{"A.test"}, "mode", "serve"), false},
		"reserved":           {"domain-add_preview", body(t, "names", []string{"site-1.localhost"}, "mode", "serve"), false},
		"no mode":            {"domain-add_preview", body(t, "names", []string{"a.test"}), false},
		"other mode":         {"domain-edit_preview", body(t, "names", []string{"a.test"}, "mode", "proxy"), false},
		"mode for remove":    {"domain-remove_preview", body(t, "names", []string{"a.test"}, "mode", "serve"), false},
		"all aliases":        {"domain-remove_preview", body(t, "all", true), false},
		"all and names":      {"certificate-automatic_preview", body(t, "all", true, "names", []string{"a.test"}), false},
		"not all":            {"certificate-automatic_preview", body(t, "all", false), false},
		"two main names":     {"domain-main_preview", body(t, "names", many[:2]), false},
		"no key":             {"certificate-install_preview", body(t, "all", true, "certificate", "c"), false},
		"key null":           {"certificate-install_preview", []byte(`{"all":true,"key":null,"certificate":"c"}`), false},
		"key again":          {"certificate-install", body(t, "all", true, "key", pemKey, "draftId", draft, "expectedRevision", 1, "planDigest", plan), false},
		"key in another":     {"domain-add_preview", body(t, "names", []string{"a.test"}, "mode", "serve", "key", pemKey), false},
		"key twice":          {"certificate-install_preview", []byte(`{"all":true,"key":"a","key":"b","certificate":"c"}`), false},
		"too large":          {"certificate-install_preview", body(t, "all", true, "key", pemKey, "certificate", strings.Repeat("c", certificate.MaxInput)), false},
		"no draft":           {"certificate-install", body(t, "all", true, "expectedRevision", 1, "planDigest", plan), false},
		"no plan":            {"domain-add", body(t, "names", []string{"a.test"}, "mode", "serve", "expectedRevision", 1), false},
		"plan in the review": {"domain-add_preview", body(t, "names", []string{"a.test"}, "mode", "serve", "planDigest", plan), false},
	} {
		in, ok := ParseDeployment(c.action, c.data)
		if ok != c.ok {
			t.Errorf("%s: %v", name, ok)
		}
		if (in.Certificate != nil) != (ok && c.action == "certificate-install_preview") {
			t.Errorf("%s: certificate", name)
		}
	}
}

// Everything that is saved or logged is written from the selection.
func TestSelectionHidesTheKey(t *testing.T) {
	in, ok := ParseDeployment("certificate-install_preview", body(t, "all", true, "key", pemKey, "certificate", "c"))
	if !ok || !strings.Contains(string(in.Certificate.Key), "VERYSECRET") {
		t.Fatal("no key")
	}
	data, err := json.Marshal(in)
	if err != nil || strings.Contains(string(data), "VERYSECRET") || strings.Contains(string(in.Body()), "VERYSECRET") {
		t.Fatal("the key is in the saved form", err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if text := fmt.Sprintf(format, in.Certificate); strings.Contains(text, "VERYSECRET") || strings.Contains(text, "86 69 82") {
			t.Error(format, "shows the key")
		}
	}
}

// A certificate of the greatest size passes every limit on its way in.
func TestCertificateBodySize(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000000"
	largest := strings.Repeat(strings.Repeat("c", 64)+"\n", (certificate.MaxInput-len(pemKey))/65)
	r := httptest.NewRequest("POST", "http://keelstead.localhost/api/v1/environments/"+id+"/certificate-install/preview", strings.NewReader(string(body(t, "all", true, "key", pemKey, "certificate", largest))))
	r.Header.Set("Content-Type", "application/json")
	var q Request
	refused := parseAction(r, &q)
	if q.Action != "certificate-install_preview" || refused.Code != "" {
		t.Fatal(q.Action, refused)
	}
	if data, err := json.Marshal(hello{Request: &q}); err != nil || len(data) > MaxSettingFrame {
		t.Fatal("does not fit the frame", len(data), err)
	}
	for wrong, want := range map[string]SetupError{
		string(body(t, "all", true, "key", pemKey, "certificate", largest+largest)):       {Code: "value_too_large"},
		string(body(t, "names", []string{"*.a.test"}, "key", pemKey, "certificate", "c")): {Code: "invalid", Field: "names"},
	} {
		r = httptest.NewRequest("POST", "http://keelstead.localhost/api/v1/environments/"+id+"/certificate-install/preview", strings.NewReader(wrong))
		r.Header.Set("Content-Type", "application/json")
		q = Request{}
		if refused = parseAction(r, &q); q.Action != "" || refused != want {
			t.Error(q.Action, refused)
		}
	}
}

func TestNameConfirmations(t *testing.T) {
	for op, want := range map[string][]string{AddNames: nil, EditNames: nil, RemoveNames: nil, AutomaticCertificate: nil, ChangeMainName: {"password"}, InstallCertificate: {"password"}} {
		got := Requires(DeploymentPlan{Action: op, Type: "docker", Revision: 1})
		if !slices.Equal(got, want) {
			t.Error(op, got)
		}
	}
}
