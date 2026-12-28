// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package composer

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func lock(packages string) []byte { return []byte(`{"packages":[` + packages + `]}`) }

func pkg(name, dist string) string {
	return fmt.Sprintf(`{"name":%q,"version":"1.0.0","dist":%s}`, name, dist)
}

func TestProgram(t *testing.T) {
	if Program.Version != "2.11.4" || len(Program.SHA256) != 64 || !strings.HasPrefix(Program.Address, "https://getcomposer.org/download/"+Program.Version+"/") {
		t.Fatalf("%+v", Program)
	}
}

func TestReadProject(t *testing.T) {
	p, err := Read([]byte(`{
		"repositories": [{"type":"composer","url":"https://Repo.Example.com/x"},{"type":"vcs","url":"git@git.example.com:a/b.git"},{"packagist.org":false},
			{"type":"package","package":{"name":"a/b","dist":{"type":"zip","url":"https://inline.example.com/b.zip"}}}],
		"scripts": {"post-autoload-dump":["x"],"test":"y","post-update-cmd":"z","pre-install-cmd":"w","post-install-cmd":[]}
	}`), []byte(`{"packages":[
		{"name":"acme/one","version":"v1","dist":{"type":"zip","url":"https://api.github.com/repos/acme/one/zipball/1","shasum":""},"source":{"type":"git","url":"https://git.example.org/acme/one.git"}},
		{"name":"acme/two","dist":{"type":"zip","url":"https://user:pw@files.example.com:443/two.zip","shasum":"da39a3ee5e6b4b0d3255bfef95601890afd80709","mirrors":[{"url":"https://mirror.example.com/%package%.zip","preferred":true}]}},
		{"name":"acme/meta","type":"metapackage"},
		{"name":"acme/plugin","type":"composer-plugin","dist":{"type":"path","url":"./packages/plugin/"},"transport-options":{"symlink":false,"relative":true,"reference":"none","versions":{"acme/plugin":"1.0.0"}}},
		{"name":"acme/file","dist":{"type":"zip","url":"artifacts/file.zip"},"transport-options":[]}
	],"packages-dev":[{"name":"dev/only","type":"composer-plugin","source":{"type":"git","url":"https://dev.example.com/x"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Project{
		Packages: 5, Plugins: []string{"acme/plugin"}, Scripts: []string{"post-autoload-dump", "pre-install-cmd"},
		Needed:    []string{"api.github.com", "files.example.com", "mirror.example.com"},
		Named:     []string{"git.example.org", "inline.example.com", "repo.example.com"},
		Local:     []string{"artifacts/file.zip", "packages/plugin"},
		Checksums: map[string][]string{"acme/two": {"da39a3ee5e6b4b0d3255bfef95601890afd80709"}},
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("\n%+v\n%+v", p, want)
	}
}

// PHP writes an empty list where an object is empty.
const scaffold = `{"name":"Drupal/core-composer-scaffold","type":"composer-plugin","dist":{"type":"zip","url":"https://a.example.com/x"}}`

func TestReadScaffold(t *testing.T) {
	for root, want := range map[string]string{
		`{}`: "",
		`{"extra":{"drupal-scaffold":{"locations":{"web-root":"web/"}}}}`:       "web/",
		`{"extra":{"drupal-scaffold":{"locations":{"web-root":"./docs/web"}}}}`: "docs/web/",
	} {
		if p, err := Read([]byte(root), lock(scaffold)); err != nil || !slices.Equal(p.Front, []string{want + "index.php", want + "autoload.php"}) || len(p.Plugins) != 1 {
			t.Error(root, p.Front, err)
		}
	}
	if p, err := Read([]byte(`{}`), lock(public("acme/one", "1"))); err != nil || p.Front != nil {
		t.Error(p.Front, err)
	}
}

func TestReadEmptyParts(t *testing.T) {
	p, err := Read([]byte(`{"scripts":[],"config":{"disable-tls":false,"cafile":null,"capath":""},"repositories":{"private":{"type":"composer","url":"https://repo.example.com"}}}`), []byte(`{"packages":[],"packages-dev":[],"platform":[]}`))
	if err != nil || p.Packages != 0 || !slices.Equal(p.Named, []string{"repo.example.com"}) {
		t.Fatal(p, err)
	}
}

func TestReadRefuses(t *testing.T) {
	zip := func(url string) string { return pkg("acme/x", `{"type":"zip","url":"`+url+`"}`) }
	for name, c := range map[string]struct {
		json string
		lock []byte
		want Refusal
	}{
		"no TLS":           {`{"config":{"disable-tls":true}}`, lock(""), Refusal{Code: Failed, Reason: "disable-tls"}},
		"no TLS, as text":  {`{"config":{"disable-tls":"true"}}`, lock(""), Refusal{Code: Failed, Reason: "disable-tls"}},
		"own authority":    {`{"config":{"cafile":"ca.pem"}}`, lock(""), Refusal{Code: Failed, Reason: "config.cafile"}},
		"authority folder": {`{"config":{"capath":"certs"}}`, lock(""), Refusal{Code: Failed, Reason: "config.capath"}},
		"Drupal outside":   {`{"extra":{"drupal-scaffold":{"locations":{"web-root":"../web"}}}}`, lock(scaffold), Refusal{Code: Failed, Package: "drupal/core-composer-scaffold", Reason: "vendor folder"}},
		"options":          {`{}`, lock(`{"name":"acme/x","dist":{"type":"zip","url":"https://a.example.com/x"},"transport-options":{"ssl":{"verify_peer":false}}}`), Refusal{Code: Failed, Package: "acme/x", Reason: "transport-options"}},
		"Symfony":          {`{}`, lock(`{"name":"Symfony/runtime","type":"composer-plugin","dist":{"type":"zip","url":"https://a.example.com/x"}}`), Refusal{Code: Failed, Package: "Symfony/runtime", Reason: "vendor folder"}},
		"git only":         {`{}`, lock(`{"name":"acme/tool","source":{"type":"git","url":"https://github.com/acme/tool"}}`), Refusal{Code: NeedsGit, Package: "acme/tool"}},
		"null dist":        {`{}`, lock(`{"name":"acme/tool","dist":null}`), Refusal{Code: NeedsGit, Package: "acme/tool"}},
		"http":             {`{}`, lock(zip("http://files.example.com/x.zip")), Refusal{Code: HostBlocked, Host: "files.example.com", Package: "acme/x"}},
		"another port":     {`{}`, lock(zip("https://files.example.com:8443/x.zip")), Refusal{Code: HostBlocked, Host: "files.example.com:8443", Package: "acme/x"}},
		"address":          {`{}`, lock(zip("https://169.254.169.254/x.zip")), Refusal{Code: HostBlocked, Host: "169.254.169.254", Package: "acme/x"}},
		"IPv6":             {`{}`, lock(zip("https://[::1]/x.zip")), Refusal{Code: HostBlocked, Host: "[::1]", Package: "acme/x"}},
		"number":           {`{}`, lock(zip("https://2130706433/x.zip")), Refusal{Code: HostBlocked, Host: "2130706433", Package: "acme/x"}},
		"short name":       {`{}`, lock(zip("https://localhost/x.zip")), Refusal{Code: HostBlocked, Host: "localhost", Package: "acme/x"}},
		"another kind":     {`{}`, lock(zip("ssh2://files.example.com/x.zip")), Refusal{Code: HostBlocked, Host: "files.example.com", Package: "acme/x"}},
		"outside":          {`{}`, lock(pkg("acme/x", `{"type":"path","url":"../other"}`)), Refusal{Code: Failed, Package: "acme/x"}},
		"absolute":         {`{}`, lock(pkg("acme/x", `{"type":"path","url":"/etc"}`)), Refusal{Code: Failed, Package: "acme/x"}},
		"in vendor":        {`{}`, lock(pkg("acme/x", `{"type":"path","url":"vendor/x"}`)), Refusal{Code: Failed, Package: "acme/x"}},
		"file":             {`{}`, lock(zip("file:///etc/passwd")), Refusal{Code: Failed, Package: "acme/x"}},
		"whole project":    {`{}`, lock(pkg("acme/x", `{"type":"path","url":"."}`)), Refusal{Code: Failed, Package: "acme/x"}},
		"folder":           {`{"config":{"vendor-dir":"lib"}}`, lock(""), Refusal{Code: Failed}},
		"bad name":         {`{}`, lock(zip("https://a.example.com/x")[:0] + `{"name":"../x","dist":{"type":"zip","url":"https://a.example.com/x"}}`), Refusal{Code: Failed}},
		"no JSON":          {`{`, lock(""), Refusal{Code: Failed}},
		"no JSON in lock":  {`{}`, []byte(`[`), Refusal{Code: Failed}},
		"no packages":      {`{}`, []byte(`{}`), Refusal{Code: Failed}},
	} {
		_, err := Read([]byte(c.json), c.lock)
		var got *Refusal
		if !errors.As(err, &got) || got.Code != c.want.Code || got.Host != c.want.Host || got.Package != c.want.Package || !strings.Contains(got.Reason, c.want.Reason) || got.Error() == "" {
			t.Errorf("%s: %+v", name, err)
		}
	}
	var many strings.Builder
	for i := range maxHosts + 1 {
		fmt.Fprintf(&many, "%s,", zip(fmt.Sprintf("https://h%d.example.com/x", i)))
	}
	if _, err := Read([]byte(`{}`), lock(strings.TrimSuffix(many.String(), ","))); err == nil {
		t.Error("too many hosts accepted")
	}
}

// Every event that Composer 2.11.4 dispatches while it checks or installs.
func TestReadScripts(t *testing.T) {
	all := []string{"command", "init", "post-autoload-dump", "post-file-download", "post-install-cmd", "post-package-install", "pre-autoload-dump", "pre-command-run",
		"pre-file-download", "pre-install-cmd", "pre-operations-exec", "pre-package-install", "pre-pool-create"}
	p, err := Read([]byte(`{"scripts":{"`+strings.Join(all, `":"x","`)+`":"x","test":"x","post-update-cmd":"x"}}`), lock(""))
	if err != nil || !slices.Equal(p.Scripts, all) {
		t.Fatal(p.Scripts, err)
	}
}

// Another spelling of a key is another key for Composer.
func TestReadExactKeys(t *testing.T) {
	p, err := Read([]byte(`{}`), []byte(`{"packages":[`+pkg("acme/x", `{"type":"zip","url":"https://a.example.com/x"}`)+`],"Packages":[]}`))
	if err != nil || p.Packages != 1 || !slices.Equal(p.Needed, []string{"a.example.com"}) {
		t.Fatal(p, err)
	}
}

func TestPlatform(t *testing.T) {
	row := func(name, status, constraint string) string {
		return fmt.Sprintf(`{"name":%q,"version":"1","status":%q,"failed_requirement":{"source":"acme/x","type":"requires","target":%q,"constraint":"%s"},"provider":null}`, name, status, name, constraint)
	}
	fine := `{"name":"php","version":"8.5.1","status":"success","failed_requirement":null,"provider":null}`
	for name, c := range map[string]struct {
		out  string
		code int
		want *Refusal
	}{
		"fine":        {"[" + fine + "]", 0, nil},
		"nothing":     {"[]", 0, nil},
		"php":         {"[" + row("ext-imap", "missing", "*") + "," + row("php", "failed", "^8.3 <8.4") + "]", 2, &Refusal{Code: PHPUnsupported, Needs: "^8.3 <8.4", Package: "acme/x"}},
		"64 bit":      {"[" + row("php-64bit", "missing", ">=9") + "]", 2, &Refusal{Code: PHPUnsupported, Needs: ">=9", Package: "acme/x"}},
		"extension":   {"[" + fine + "," + row("ext-imap", "missing", "*") + "]", 2, &Refusal{Code: ExtensionMissing, Extension: "imap", Needs: "*", Package: "acme/x"}},
		"old version": {"[" + row("ext-redis", "failed", "^9") + "]", 1, &Refusal{Code: ExtensionMissing, Extension: "redis", Needs: "^9", Package: "acme/x"}},
		"strange":     {"[" + row("php", "failed", "^8\\u202e\\u001b[31m") + "]", 1, &Refusal{Code: PHPUnsupported, Needs: "^8[31m", Package: "acme/x"}},
		"library":     {"[" + row("lib-icu", "failed", "^99") + "]", 1, &Refusal{Code: ExtensionMissing, Extension: "lib-icu", Needs: "^99", Package: "acme/x"}},
	} {
		err := Platform([]byte(c.out), c.code)
		var got *Refusal
		if c.want == nil {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else if !errors.As(err, &got) || got.Code != c.want.Code || got.Needs != c.want.Needs || got.Extension != c.want.Extension || got.Package != c.want.Package {
			t.Errorf("%s: %+v", name, err)
		}
	}
	// What cannot be read is no success, whatever the status says.
	for _, out := range []string{"", "oops", "{}"} {
		if Platform([]byte(out), 0) == nil {
			t.Errorf("accepted %q", out)
		}
	}
	if Platform([]byte("["+fine+"]"), 1) == nil {
		t.Error("accepted a failed check")
	}
}

func TestExplain(t *testing.T) {
	for name, c := range map[string]struct {
		out, code, host string
	}{
		"redirect":     {"curl error 6 while downloading https://cdn.example.com/x.zip: Could not resolve host: cdn.example.com", HostBlocked, "cdn.example.com"},
		"address":      {"curl error 7 while downloading https://93.184.215.9/x: Failed to connect to 93.184.215.9 port 443 after 1 ms: Could not connect to server", HostBlocked, "93.184.215.9"},
		"port":         {"curl error 7 while downloading https://a.example.com:8443/x: Failed to connect to a.example.com port 8443 after 1 ms: x", HostBlocked, "a.example.com:8443"},
		"down":         {"curl error 7 while downloading https://a.example.com/x: Failed to connect to a.example.com port 443 after 1 ms: x", Failed, ""},
		"no secret":    {"The 'https://repo.example.com/x.zip' URL required authentication (HTTP 401).", PackageAccess, "repo.example.com"},
		"wrong secret": {"Invalid credentials (HTTP 401) for 'https://repo.example.com/x.zip', aborting.", PackageAccess, "repo.example.com"},
		"no right":     {"The 'https://repo.example.com/x.zip' URL could not be accessed (HTTP 403): HTTP/2 403", PackageAccess, "repo.example.com"},
		"GitHub":       {`The "https://api.github.com/repos/acme/x/zipball/1" file could not be downloaded (HTTP/2 404 )`, PackageAccess, "github.com"},
		"GitHub limit": {"Could not authenticate against github.com: GitHub API limit (60 calls/hr) is exhausted, could not fetch https://api.github.com/repos/a/b", PackageAccess, "github.com"},
		"missing file": {`The "https://repo.example.com/x.zip" file could not be downloaded (HTTP/2 404 )`, Failed, ""},
		"PHP memory":   {"PHP Fatal error:  Allowed memory size of 469762048 bytes exhausted (tried to allocate 1 bytes)", TooLarge, ""},
		"full":         {"file_put_contents(): Write of 8192 bytes failed with errno=28 No space left on device", TooLarge, ""},
		"other":        {"Your lock file does not contain a compatible set of packages.", Failed, ""},
		"no host":      {"Failed to connect to <script>alert(1)</script> port 8443 after 1 ms: x", Failed, ""},
		"no host, 443": {"Failed to connect to a_b/../c port 443 after 1 ms: x", Failed, ""},
		"IPv6":         {"Failed to connect to 2606:4700::50 port 8443 after 1 ms: x", HostBlocked, "[2606:4700::50]:8443"},
		"not a name":   {"Could not resolve host: <script>", Failed, ""},
	} {
		if r := Explain(c.out); r.Code != c.code || r.Host != c.host || r.Error() == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestCheckSecret(t *testing.T) {
	for secret, ok := range map[string]bool{"": false, "1234567": false, "ééééééé": false, "12345678": true, "ghp_0123456789": true} {
		if err := CheckSecret([]byte(secret)); (err == nil) != ok {
			t.Errorf("%q: %v", secret, err)
		}
	}
}

func TestLast(t *testing.T) {
	if got := Last("one\n\n  two  \nthree\n\ninstall [--dev] [--] [<packages>...]\n\n", 2); got != "  two\nthree" {
		t.Fatalf("%q", got)
	}
}
