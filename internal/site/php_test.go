// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	_ "embed"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The names that PHP 8.4, 8.5 and 8.6 in Keelstead's own images know.
//
//go:embed testdata/php-directives.txt
var everyDirective string

func withDirective(name string, value any) PHPSettings {
	v := DefaultPHP()
	v.Directives = []Directive{{name, value}}
	return v
}

func TestPHPDirectives(t *testing.T) {
	allowed := map[string][]any{
		"display_errors": {true, false}, "log_errors": {true}, "short_open_tag": {false}, "opcache.validate_timestamps": {false},
		"session.cookie_secure": {true}, "session.cookie_httponly": {true},
		"error_reporting": {0, 32767}, "max_file_uploads": {1, 100}, "output_buffering": {0, 65536}, "precision": {-1, 17}, "serialize_precision": {-1, 17},
		"realpath_cache_size": {16, 16384}, "realpath_cache_ttl": {0, 86400}, "session.gc_maxlifetime": {0, 31536000}, "session.cookie_lifetime": {0, 31536000},
		"opcache.memory_consumption": {16, 512}, "opcache.max_accelerated_files": {1000, 100000}, "opcache.interned_strings_buffer": {4, 64},
		"date.timezone": {"UTC", "Africa/Accra", "America/Port-au-Prince"}, "default_charset": {"UTF-8", "ISO-8859-1", "Windows-1252"},
		"session.name": {"shop", "None", "1a"}, "session.cookie_samesite": {"Lax", "Strict", "None"},
	}
	names := strings.Fields(everyDirective)
	if len(names) < 200 || len(allowed) != len(AllowedDirectives()) {
		t.Fatal(len(names), len(allowed), len(AllowedDirectives()))
	}
	for name, values := range allowed {
		if !slices.Contains(names, name) {
			t.Error(name, "is no directive")
		}
		for _, value := range values {
			if err := withDirective(name, value).Valid(); err != nil {
				t.Error(name, value, err)
			}
			if n, ok := value.(int); ok && (value == values[0] && withDirective(name, n-1).Valid() == nil || value == values[1] && withDirective(name, n+1).Valid() == nil) {
				t.Error(name, value, "has no limit")
			}
		}
		// Neither another type nor another way to write the name.
		for _, bad := range []PHPSettings{withDirective(name, nil), withDirective(name, 1.5), withDirective(name, ""), withDirective(name, []any{}),
			withDirective(strings.ToUpper(name), values[0]), withDirective(" "+name, values[0]), withDirective(name+"\n", values[0]), withDirective(name+"=1\nauto_prepend_file", values[0]),
			withDirective(name, "1\nauto_prepend_file=/app/evil.php"), withDirective(name, "UTC\r"), withDirective(name, `UTC"`), withDirective(name, "${HOME}"), withDirective(name, "UTC;"), withDirective(name, `UTC\`), withDirective(name, "UTC\x00"), withDirective(name, "[PATH=/]"), withDirective(name, "utc")} {
			if name == "session.name" && bad.Directives[0].Value == "utc" {
				continue
			}
			if bad.Valid() == nil {
				t.Errorf("%s accepts %#v", name, bad.Directives[0])
			}
		}
	}
	for _, name := range append(names, "extension", "zend_extension", "disable_classes", "", "[PATH=/app]", "php_admin_value") {
		if allowed[name] != nil {
			continue
		}
		for _, value := range []any{true, false, 0, 1, 64, "UTC", "UTF-8", "Lax", "a1"} {
			if withDirective(name, value).Valid() == nil {
				t.Errorf("%q can be set to %v", name, value)
			}
		}
	}
	twice := DefaultPHP()
	twice.Directives = []Directive{{"precision", 1}, {"precision", 1}}
	if withDirective("session.name", "123").Valid() == nil || withDirective("session.name", "a-b").Valid() == nil || twice.Valid() == nil {
		t.Fatal("accepted")
	}
}

func TestPHPSettings(t *testing.T) {
	d := DefaultPHP()
	if err := d.Valid(); err != nil {
		t.Fatal(err)
	}
	if d.MemoryMiB() != 48+128+2*64+32 {
		t.Fatal(d.MemoryMiB())
	}
	limits := map[string]struct {
		field    func(*PHPSettings) *int
		min, max int
	}{
		"threads":       {func(v *PHPSettings) *int { return &v.Threads }, 1, 32},
		"scriptMemory":  {func(v *PHPSettings) *int { return &v.ScriptMemory }, 32, 2048},
		"executionTime": {func(v *PHPSettings) *int { return &v.ExecutionTime }, 1, 900},
		"inputTime":     {func(v *PHPSettings) *int { return &v.InputTime }, 1, 900},
		"inputVars":     {func(v *PHPSettings) *int { return &v.InputVars }, 100, 100000},
		"uploadLimit":   {func(v *PHPSettings) *int { return &v.UploadLimit }, 1, 1024},
		"postLimit":     {func(v *PHPSettings) *int { return &v.PostLimit }, 2, 2048},
	}
	if len(limits) != len(PHPRows()) {
		t.Fatal(PHPRows())
	}
	for _, row := range PHPRows() {
		limit := limits[row.Name]
		if row.Kind != "number" || *row.Min != limit.min || *row.Max != limit.max {
			t.Fatalf("%+v", row)
		}
		for n, ok := range map[int]bool{limit.min: true, limit.max: true, limit.min - 1: false, limit.max + 1: false} {
			v := DefaultPHP()
			if row.Name == "uploadLimit" {
				v.PostLimit = 2048
			} else {
				v.UploadLimit = 1
			}
			*limit.field(&v) = n
			if (v.Valid() == nil) != ok {
				t.Error(row.Name, n, v.Valid())
			}
		}
	}
	v := d
	v.UploadLimit, v.PostLimit = 8, 8
	if v.Valid() == nil {
		t.Fatal("no room for the form around the file")
	}
	v = PHPSettings{Threads: 4, ScriptMemory: 256, ExecutionTime: 120, InputTime: 90, InputVars: 5000, UploadLimit: 100, PostLimit: 110,
		Directives: []Directive{{"session.cookie_samesite", "None"}, {"opcache.memory_consumption", 256}, {"display_errors", true}, {"date.timezone", "Africa/Accra"}, {"realpath_cache_size", 512}, {"precision", -1}}}
	want := `memory_limit=256M
max_execution_time=120
max_input_time=90
max_input_vars=5000
upload_max_filesize=100M
post_max_size=110M
upload_tmp_dir=/keelstead/tmp
opcache.enable=0
date.timezone="Africa/Accra"
display_errors=1
opcache.memory_consumption=256
precision=-1
realpath_cache_size=512K
session.cookie_samesite="None"
`
	a, err := v.Addition()
	if err != nil || string(a.Text) != want || a.Validate() != nil || a.Temporary != "/keelstead/tmp" || !slices.Equal(a.Values, []string{"PHP_INI_SCAN_DIR=:" + a.Folder, "FRANKENPHP_CONFIG=num_threads 4"}) {
		t.Fatalf("%v\n%s\n%+v", err, a.Text, a)
	}
	// Without page optimization its memory is not used.
	if v.MemoryMiB() != 48+4*256+32 {
		t.Fatal(v.MemoryMiB())
	}
	if v.OPcache = true; v.MemoryMiB() != 48+256+4*256+32 {
		t.Fatal(v.MemoryMiB())
	}
	text := v.Encode()
	again, err := ReadPHP(text)
	if err != nil || again.Encode() != text || !strings.HasPrefix(text, `{"threads":4,"scriptMemory":256,`) || !strings.Contains(text, `"directives":[{"name":"date.timezone","value":"Africa/Accra"},`) {
		t.Fatal(text, err)
	}
	slices.Reverse(v.Directives)
	if v.Encode() != text {
		t.Fatal("the order of directives makes another version")
	}
	if none, err := ReadPHP(""); err != nil || !reflect.DeepEqual(none, DefaultPHP()) {
		t.Fatal(none, err)
	}
	bad := v
	bad.Directives = []Directive{{"auto_prepend_file", "x"}}
	if _, err = bad.Addition(); err == nil {
		t.Fatal("made a file")
	}
	for _, s := range []string{"{}", "null", "[]", text + " ", strings.Replace(text, `"threads"`, `"Threads"`, 1), strings.Replace(text, `:4,`, `:4.0,`, 1), strings.Replace(text, "256,", "99999,", 1), bad.Encode(), strings.Replace(text, "{", `{"more":1,`, 1)} {
		if _, err = ReadPHP(s); err == nil {
			t.Error("accepted", s)
		}
	}
}

func TestPHPBelongsToAVersion(t *testing.T) {
	c := Candidate{Image: "a", Tree: Tree{Files: "a", PHP: DefaultPHP().Encode(), Key: "k", Contents: "c"}}
	o := c
	o.Tree.PHP = ""
	if c.SameRelease(o) || !c.SameCode(o) || c.Release().Tree.PHP != c.Tree.PHP {
		t.Fatal(c.Release())
	}
	s := Site{Active: c}
	// New files take over the settings. A version that is repeated keeps its own.
	if got := s.Inherit(Release{Tree: Tree{Files: "b"}}); got.Tree.PHP != c.Tree.PHP {
		t.Fatal(got)
	}
	if got := s.Inherit(o.Release()); got.Tree.PHP != "" {
		t.Fatal(got)
	}
	other := DefaultPHP()
	other.Threads = 3
	if got := s.Inherit(Release{Tree: Tree{Files: "b", PHP: other.Encode()}}); got.Tree.PHP != other.Encode() {
		t.Fatal(got)
	}
	if got := s.Inherit(Release{Image: "b"}); got.Tree != (Tree{}) {
		t.Fatal(got)
	}
}

func TestDirectiveValues(t *testing.T) {
	for text, want := range map[string]any{`true`: true, `false`: false, `5`: 5, `-1`: -1, `"5"`: "5", `"a"`: "a"} {
		var d Directive
		if err := json.Unmarshal([]byte(`{"name":"x","value":`+text+`}`), &d); err != nil || d.Value != want {
			t.Error(text, d, err)
		}
	}
	for _, text := range []string{`1.0`, `1e3`, `null`, `[]`, `{}`, `99999999999999999999`} {
		var d Directive
		if err := json.Unmarshal([]byte(`{"name":"x","value":`+text+`}`), &d); err == nil {
			t.Error("accepted", text, d)
		}
	}
}
