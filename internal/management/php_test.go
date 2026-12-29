// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/site"
)

const phpBody = `{"threads":4,"scriptMemory":128,"executionTime":60,"inputTime":60,"inputVars":2000,"uploadLimit":100,"postLimit":110,"opcache":true,"directives":[{"name":"date.timezone","value":"Africa/Accra"},{"name":"precision","value":-1},{"name":"display_errors","value":false}]}`

func TestParsePHP(t *testing.T) {
	want := site.PHPSettings{Threads: 4, ScriptMemory: 128, ExecutionTime: 60, InputTime: 60, InputVars: 2000, UploadLimit: 100, PostLimit: 110, OPcache: true,
		Directives: []site.Directive{{Name: "date.timezone", Value: "Africa/Accra"}, {Name: "precision", Value: -1}, {Name: "display_errors", Value: false}}}
	for _, action := range []string{"runtime", "stage-runtime"} {
		in, ok := ParseDeployment(action+"_preview", []byte(`{"php":`+phpBody+`,"restart":true}`))
		if !ok || !reflect.DeepEqual(*in.PHP, want) {
			t.Fatalf("%v %+v", ok, in.PHP)
		}
		// The page and the queue send the same body again.
		again, ok := ParseDeployment(action+"_preview", in.Selection.Body())
		if !ok || !reflect.DeepEqual(again, in) {
			t.Fatalf("%s", in.Selection.Body())
		}
		submit := `{"expectedRevision":1,"planDigest":"` + strings.Repeat("a", 64) + `","php":` + phpBody + `,"restart":true}`
		if in, ok = ParseDeployment(action, []byte(submit)); !ok || in.PHP == nil {
			t.Fatal(submit)
		}
	}
	change := func(old, new string) string {
		return `{"php":` + strings.Replace(phpBody, old, new, 1) + `,"restart":true}`
	}
	for name, body := range map[string]string{
		"no restart":          `{"php":` + phpBody + `}`,
		"another change too":  `{"php":` + phpBody + `,"restart":true,"memoryMiB":512}`,
		"null":                `{"php":null,"restart":true}`,
		"empty":               `{"php":{},"restart":true}`,
		"a list":              `{"php":[],"restart":true}`,
		"one left out":        change(`"inputVars":2000,`, ""),
		"no directives":       change(`,"directives":[{"name":"date.timezone","value":"Africa/Accra"},{"name":"precision","value":-1},{"name":"display_errors","value":false}]`, ""),
		"null directives":     change(`[{"name":"date.timezone","value":"Africa/Accra"},{"name":"precision","value":-1},{"name":"display_errors","value":false}]`, "null"),
		"one too many":        change(`{"threads"`, `{"more":1,"threads"`),
		"twice":               change(`{"threads":4`, `{"threads":2,"threads":4`),
		"capital letters":     change(`"threads"`, `"Threads"`),
		"text for a number":   change(`"threads":4`, `"threads":"4"`),
		"half a thread":       change(`"threads":4`, `"threads":4.5`),
		"too many threads":    change(`"threads":4`, `"threads":33`),
		"upload over POST":    change(`"uploadLimit":100`, `"uploadLimit":110`),
		"a forbidden one":     change(`"precision","value":-1`, `"auto_prepend_file","value":"/app/x"`),
		"its name in caps":    change(`"precision"`, `"PRECISION"`),
		"a second line":       change(`Africa/Accra`, `UTC\nauto_prepend_file=/app/x`),
		"a line in the name":  change(`"precision"`, `"precision=1\nextension"`),
		"a quote":             change(`Africa/Accra`, `UTC\"`),
		"a variable":          change(`Africa/Accra`, `${HOME}`),
		"a comment":           change(`Africa/Accra`, `UTC;`),
		"a directive twice":   change(`"display_errors","value":false`, `"precision","value":1`),
		"no value":            change(`"precision","value":-1`, `"precision"`),
		"null value":          change(`"value":-1`, `"value":null`),
		"value twice":         change(`"value":-1`, `"value":-1,"value":2`),
		"key in capitals":     change(`"value":-1`, `"Value":-1`),
		"more in a directive": change(`"value":-1`, `"value":-1,"x":1`),
	} {
		if in, ok := ParseDeployment("runtime_preview", []byte(body)); ok {
			t.Errorf("%s: accepted %+v", name, in.PHP)
		}
	}
	if _, ok := ParseDeployment("update_preview", []byte(`{"digest":"sha256:`+strings.Repeat("a", 64)+`","php":`+phpBody+`}`)); ok {
		t.Error("accepted beside a deployment")
	}
	for _, op := range []string{"runtime", "stage-runtime"} {
		if got := Requires(DeploymentPlan{Action: op, PHP: &PHPReview{}}); len(got) != 0 {
			t.Error(op, "asks for", got)
		}
	}
}

func TestPHPModel(t *testing.T) {
	s := site.Site{Revision: 1, Spec: site.Spec{Type: "php"}, Active: site.Candidate{Tree: site.Tree{Files: "a"}}}
	m, err := PHPFor(s, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m)
	var page struct {
		Rows map[string]struct {
			Active   any
			Editable bool
			Kind     string
			Min, Max *int
		}
		Allowed []struct {
			Name, Kind string
			Min        *int
			Options    []string
		}
	}
	if err = json.Unmarshal(b, &page); err != nil || len(page.Rows) != 9 || len(page.Allowed) != 22 {
		t.Fatal(string(b))
	}
	threads, list := page.Rows["threads"], page.Rows["directives"]
	if threads.Active != 2.0 || !threads.Editable || *threads.Max != 32 || page.Rows["opcache"].Active != true || list.Kind != "list" || !reflect.DeepEqual(list.Active, []any{}) {
		t.Fatal(string(b))
	}
	for _, text := range []string{`"serverMemory":48,"opcacheMemory":128,"tmpMemory":32,"siteMemory":`, `"routePath":"/","routeLimitBytes":null}`, `{"name":"error_reporting","kind":"number","min":0,"max":32767}`, `{"name":"realpath_cache_size","kind":"number","unit":"KiB","min":16,"max":16384}`} {
		if !strings.Contains(string(b), text) {
			t.Error("missing", text)
		}
	}
	s.Route = &site.Route{Rules: &site.Routing{MaxBody: 10}}
	if m, err = PHPFor(s, false); err != nil || *m.RouteLimit != 10_000_000 || m.Rows["threads"].Editable || m.Rows["threads"].Reason != "upgrade_required" || m.UpgradeCommand != "keelstead inventory upgrade --to=34" {
		t.Fatalf("%+v %v", m, err)
	}
	image := s
	image.Active.Tree = site.Tree{}
	if m, err = PHPFor(image, true); err != nil || m.Reason != "image" || m.Rows != nil {
		t.Fatalf("%+v %v", m, err)
	}
	image.Revision = 0
	if m, err = PHPFor(image, true); err != nil || m.Reason != "deployment_required" || m.Rows != nil {
		t.Fatalf("%+v %v", m, err)
	}
}
