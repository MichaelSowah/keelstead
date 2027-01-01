// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/engine"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/wordpress"
)

// TestWordPressDocker is opt-in and runs through
// scripts/acceptance/wordpress/lab.sh in a disposable guest: the real WordPress
// with WooCommerce, our PHP image, real Docker and a real MySQL. Only Caddy, the
// registry, wordpress.org and the host's service checks are not real.

// savedWordPress answers as wordpress.org does, from a folder with its files.
type savedWordPress struct {
	folder   string
	releases []string
}

func (w *savedWordPress) RoundTrip(r *http.Request) (*http.Response, error) {
	q, name := r.URL.Query(), ""
	var data []byte
	switch p := r.URL.Path; {
	case p == "/core/version-check/1.7/":
		var offers []map[string]string
		for _, v := range w.releases {
			offers = append(offers, map[string]string{"response": "upgrade", "version": v, "locale": "en_US", "php_version": "7.4"})
		}
		data, _ = json.Marshal(map[string]any{"offers": offers})
	case p == "/translations/core/1.0/":
		data = []byte(`{"translations":[]}`)
	case p == "/core/checksums/1.0/":
		name = "core-" + q.Get("version") + ".json"
	case strings.HasSuffix(p, "s/info/1.2/"):
		name = strings.Split(p, "/")[1]
		name = strings.TrimSuffix(name, "s") + "-" + q.Get("request[slug]") + ".json"
	case strings.HasPrefix(p, "/plugin-checksums/"):
		name = "sums-" + strings.ReplaceAll(strings.TrimPrefix(p, "/plugin-checksums/"), "/", "-")
	default:
		name = filepath.Base(p)
	}
	code := http.StatusOK
	if name != "" {
		var err error
		if data, err = os.ReadFile(filepath.Join(w.folder, filepath.Base(name))); err != nil {
			code, data = http.StatusNotFound, []byte(`{"error":"Not found."}`)
		}
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: r}, nil
}

type wordpressDocker struct {
	*appLab
	org *savedWordPress
}

// php runs a few lines inside WordPress as visitors get it.
func (x *wordpressDocker) php(t *testing.T, code string) string {
	t.Helper()
	return x.docker("exec", x.now().Active.ContainerID, "php", "-r", `error_reporting(0); require "/app/wp-load.php"; `+code)
}

// ask sends one request as Caddy does, with the cookies of a browser.
func (x *wordpressDocker) ask(t *testing.T, method, address string, form url.Values, cookies map[string]string) (int, string) {
	t.Helper()
	code, _, text := x.answer(t, method, address, form, cookies)
	return code, text
}

func (x *wordpressDocker) answer(t *testing.T, method, address string, form url.Values, cookies map[string]string) (int, string, string) {
	t.Helper()
	return x.answerAt(t, strings.TrimPrefix(x.php(t, `echo WP_HOME;`), "https://"), method, address, "application/x-www-form-urlencoded", form.Encode(), cookies)
}

func (x *wordpressDocker) answerAt(t *testing.T, host, method, address, kind, body string, cookies map[string]string) (int, string, string) {
	t.Helper()
	s := x.now()
	r, err := http.NewRequestWithContext(t.Context(), method, fmt.Sprintf("http://127.0.0.1:%d%s", s.Active.Port, address), strings.NewReader(body))
	must(t, err)
	r.Host = host
	if body != "" {
		r.Header.Set("Content-Type", kind)
	}
	if nonce := cookies["nonce"]; nonce != "" {
		r.Header.Set("X-WP-Nonce", nonce)
	}
	for name, v := range cookies {
		r.Header.Add("Cookie", name+"="+v)
	}
	res, err := (&http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(r)
	must(t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	must(t, err)
	for _, c := range res.Cookies() {
		if cookies != nil {
			cookies[c.Name] = c.Value
		}
	}
	return res.StatusCode, res.Header.Get("Location"), string(data)
}

// admin logs in and returns the first page of wp-admin, or nothing.
func (x *wordpressDocker) admin(t *testing.T, password string) string {
	t.Helper()
	cookies := map[string]string{"wordpress_test_cookie": "WP%20Cookie%20check"}
	first, to, answer := x.answer(t, "POST", "/wp-login.php", url.Values{"log": {"ama"}, "pwd": {password}, "wp-submit": {"Log In"}, "testcookie": {"1"}}, cookies)
	code, next, text := x.answer(t, "GET", "/wp-admin/plugins.php", nil, cookies)
	if strings.Contains(next, "page=wc-admin") {
		// WooCommerce takes the first visit of an administrator to its own page.
		code, next, text = x.answer(t, "GET", "/wp-admin/plugins.php", nil, cookies)
	}
	if code != http.StatusOK || !strings.Contains(text, `id="the-list"`) {
		_, answer, _ = strings.Cut(answer, `id="login_error"`)
		t.Logf("login: %d to %q %.300q, then %d to %q with %d bytes and %d cookies", first, to, answer, code, next, len(text), len(cookies))
		return ""
	}
	return text
}

// logins uses the button of the dashboard, as a browser does and in wrong ways.
func (x *wordpressDocker) logins(t *testing.T, private bool) {
	t.Helper()
	const page, closed = "/wp-login.php?keelstead=login", "This login is no longer valid"
	entry := regexp.MustCompile(`data-challenge="([\w-]{43})"`)
	browser := func() (map[string]string, string) {
		cookies := map[string]string{}
		code, text := x.ask(t, "GET", page, nil, cookies)
		at := entry.FindStringSubmatch(text)
		if code != http.StatusOK || at == nil || len(cookies["__Host-keelstead_login"]) != 43 || strings.Contains(text, cookies["__Host-keelstead_login"]) {
			t.Fatal(code, len(text), len(cookies))
		}
		if private {
			return cookies, ""
		}
		return cookies, at[1]
	}
	use := func(pass string, cookies map[string]string) (int, string, string) {
		return x.answer(t, "POST", page, url.Values{"pass": {pass}}, cookies)
	}
	refused := func(what, pass string, cookies map[string]string) {
		t.Helper()
		if code, _, text := use(pass, cookies); code != http.StatusForbidden || !strings.Contains(text, closed) || len(cookies) > 1 {
			t.Error(what, "was not refused:", code, len(cookies))
		}
	}
	login := func(user, challenge string) string {
		pass, err := x.ManagementWordPressLogin(t.Context(), x.now().ID, user, challenge)
		must(t, err)
		return pass
	}
	cookies, challenge := browser()
	if !private {
		other, _ := browser()
		refused("another browser", login("", challenge), other)
	}
	refused("no browser", login("", challenge), map[string]string{})
	pass := login("", challenge)
	refused("another pass", strings.Repeat("a", len(pass)), maps.Clone(cookies))
	refused("nothing", "", maps.Clone(cookies))
	again := maps.Clone(cookies)
	if code, to, text := use(pass, cookies); code != http.StatusFound || !strings.HasSuffix(to, "/wp-admin/") {
		t.Fatal(code, to, len(text))
	}
	if code, text := x.ask(t, "GET", "/wp-admin/plugins.php", nil, cookies); code != http.StatusOK || !strings.Contains(text, `id="the-list"`) {
		t.Fatal("not logged in", code)
	}
	refused("a second use", pass, again)

	// Late, and with the row of another site.
	change := `global $wpdb; echo $wpdb->query("UPDATE {$wpdb->base_prefix}options SET option_value=%s WHERE option_name LIKE 'keelstead\\_login\\_%%'");`
	for what, value := range map[string]string{
		"a late one":   `CONCAT(UNIX_TIMESTAMP()-1, SUBSTRING(option_value, 11))`,
		"another site": `REPLACE(option_value, 'https://', 'https://other.')`,
	} {
		cookies, challenge := browser()
		pass := login("", challenge)
		if got := x.php(t, fmt.Sprintf(change, value)); got != "1" {
			t.Fatal(what, got)
		}
		refused(what, pass, cookies)
	}
	cookies, challenge = browser()
	if code, _, text := use(login("nobody", challenge), cookies); code != http.StatusForbidden || !strings.Contains(text, "no administrator named nobody") {
		t.Fatal(code, len(text))
	}
	if got := x.php(t, `global $wpdb; echo $wpdb->get_var("SELECT COUNT(*) FROM {$wpdb->base_prefix}options WHERE option_name LIKE 'keelstead\\_login\\_%'");`); got != "0" {
		t.Fatal("left", got)
	}
}

// second opens a private site below the public address of the dashboard: the login,
// wp-admin, the editor and the shop name that address everywhere, and the database
// never learns it.
func (x *wordpressDocker) second(t *testing.T) {
	t.Helper()
	own := strings.TrimPrefix(x.php(t, `echo WP_HOME;`), "https://")
	name, _, _ := strings.Cut(own, ".")
	host := name + ".panel.example.com"
	cookies := map[string]string{}
	ask := func(method, address, kind, body string) (int, string, string) {
		t.Helper()
		code, to, text := x.answerAt(t, host, method, address, kind, body, cookies)
		if at := strings.Index(text, name+".localhost"); at >= 0 || strings.Contains(to, ".localhost") {
			t.Errorf("%s names the other address: to %q, %.160q", address, to, text[max(0, at-40):])
		}
		return code, to, text
	}
	const form, page = "application/x-www-form-urlencoded", "/wp-login.php?keelstead=login"
	ask("GET", page, "", "")
	pass, err := x.ManagementWordPressLogin(t.Context(), x.now().ID, "", "")
	must(t, err)
	if code, to, _ := ask("POST", page, form, url.Values{"pass": {pass}}.Encode()); code != http.StatusFound || to != "https://"+host+"/wp-admin/" {
		t.Fatal(code, to)
	}
	pages := map[string]string{}
	for _, address := range []string{"/", "/shop/", "/wp-admin/", "/wp-admin/plugins.php", "/wp-admin/post-new.php", "/wp-admin/options-general.php", "/wp-admin/customize.php", "/wp-admin/upload.php", "/wp-json/", "/feed/"} {
		code, to, text := ask("GET", address, "", "")
		if strings.Contains(to, "page=wc-admin") {
			code, to, text = ask("GET", address, "", "")
		}
		pages[address] = text
		if code != http.StatusOK || !strings.Contains(text, host) && !strings.Contains(text, strings.ReplaceAll(host, ":", "%3A")) {
			t.Errorf("%s: %d to %q, %d bytes", address, code, to, len(text))
		}
	}
	// WordPress sends strangers to its login, and back.
	if code, to, _ := x.answerAt(t, host, "GET", "/wp-admin/", "", "", nil); code != http.StatusFound || to != "https://"+host+"/wp-login.php?redirect_to=https%3A%2F%2F"+host+"%2Fwp-admin%2F&reauth=1" {
		t.Error(code, to)
	}
	nonce := regexp.MustCompile(`createNonceMiddleware\(\s*"([0-9a-f]+)"`).FindStringSubmatch(pages["/wp-admin/post-new.php"])
	if nonce == nil {
		t.Fatal("no nonce in the editor")
	}
	cookies["nonce"] = nonce[1]
	code, to, text := ask("POST", "/wp-json/wp/v2/posts", "application/json", `{"title":"Second","slug":"second","status":"publish","content":"<a href=\"https://`+host+`/kept/\">kept</a>"}`)
	if code != http.StatusCreated || !strings.HasPrefix(to, "https://"+host+"/wp-json/") || !strings.Contains(text, `https:\/\/`+host) {
		t.Fatalf("%d %q %.300s", code, to, text)
	}
	if code, _, text = ask("GET", "/second/", "", ""); code != http.StatusOK && code != http.StatusMovedPermanently {
		t.Error(code, len(text))
	}
	got := x.php(t, `global $wpdb; $p = get_page_by_path("second", OBJECT, "post"); echo $p->post_content, "|", $p->guid, "|";
		foreach ($wpdb->get_col("SHOW TABLES") as $table) { foreach ($wpdb->get_results("SELECT * FROM `+"`$table`"+`", ARRAY_A) as $row) { if (str_contains(serialize($row), "panel.example.com")) echo $table, " "; } }
		wp_delete_post($p->ID, true);`)
	if content, rest, _ := strings.Cut(got, "|"); content != `<a href="https://`+own+`/kept/">kept</a>` || !strings.HasPrefix(rest, "https://"+own+"/") || !strings.HasSuffix(rest, "|") {
		t.Fatalf("the database knows the other address: %q", got)
	}
}

// good expects this version, the saved post, its shop and the administrator.
func (x *wordpressDocker) good(t *testing.T, version, home, password string) {
	t.Helper()
	x.ready(t)
	got := x.php(t, `echo get_bloginfo("version"), "|", home_url(), "|", get_option("siteurl"), "|", get_page_by_path("kept", OBJECT, "post")->post_content ?? "no post", "|", class_exists("WooCommerce") ? wc_get_page_id("shop") > 0 : "no shop";`)
	if want := version + "|" + home + "|" + home + "|see " + home + "/kept/|1"; got != want {
		t.Fatalf("%q\ninstead of\n%q", got, want)
	}
	if code, text := x.ask(t, "GET", "/", nil, nil); code != http.StatusOK || strings.Contains(text, "critical error") {
		t.Fatal(code, len(text))
	}
	if x.admin(t, password) == "" {
		t.Fatal("no login to wp-admin")
	}
}

// change checks and deploys. It returns how that ended.
func (x *wordpressDocker) change(t *testing.T, in management.CheckInput) agent.Result {
	t.Helper()
	in.Source = management.SourceWordPress
	c := x.checked(t, x.now().ID, in)
	if c.State != "ready" {
		t.Fatalf("%+v", c.Refusal)
	}
	begin := time.Now()
	j, r := reviewDeployment(t, x.SiteManager, x.now(), "update", management.Selection{Prepared: c.ID, Backup: true})
	out := x.Execute(t.Context(), j, r, func() bool { return true })
	t.Log("a change took", time.Since(begin).Round(time.Second), out)
	return out
}

func (x *wordpressDocker) own(t *testing.T, slug, code string) management.WordPressChange {
	t.Helper()
	return management.WordPressChange{Kind: "plugin", Action: "add", Activate: true,
		Upload: x.upload(t, zipFiles(t, map[string]string{slug + "/" + slug + ".php": pluginFile(slug, "1") + "\n" + code}))}
}

func TestWordPressDocker(t *testing.T) {
	folder, name := os.Getenv("KEELSTEAD_TEST_WORDPRESS"), os.Getenv("KEELSTEAD_TEST_PHP_IMAGE")
	if folder == "" || name == "" {
		t.Skip("requires a disposable Docker guest")
	}
	interfaces, err := net.Interfaces()
	must(t, err)
	for _, i := range interfaces {
		if own := i.Name == "docker0" || strings.HasPrefix(i.Name, "veth"); os.Geteuid() != 0 || !own && i.Flags&net.FlagLoopback == 0 {
			t.Fatal("run as root in a disposable guest without a network, not with", i.Name)
		}
	}
	previous := mysqlInstalled
	mysqlInstalled = func() bool { return true }
	t.Cleanup(func() { mysqlInstalled = previous })
	docker := dockerFor(t)
	id := docker("image", "inspect", "--format", "{{.Id}}", name)
	docker("tag", name, "ghcr.io/keelstead/php:lab")
	image := "ghcr.io/keelstead/php@" + id
	org := &savedWordPress{folder: folder, releases: []string{"7.1.5"}}
	x := &wordpressDocker{&appLab{newDockerLab(t, sourceLabAt(t, 39), loadedDocker{images: map[string]string{image: id}}), docker}, org}
	x.tools.wordpress = org
	x.tools.program = func() ([]byte, error) { return os.ReadFile(filepath.Join(folder, "wp-cli.phar")) }
	x.tools.images = func() []engine.OwnImage { return []engine.OwnImage{{PHP: "8.5", Image: image}} }

	begin := time.Now()
	j, out := x.run(t, uuid.NewString(), "setup", x.wordpressForm(t, management.WooCommerce, func(f *management.Setup) { f.Memory = 512 }))
	if out.State != agent.Success {
		_, tried, _ := x.ManagementRuntime(t.Context(), j.ID)
		t.Fatalf("%+v %+v", out, tried)
	}
	t.Log("a new shop took", time.Since(begin).Round(time.Second))
	x.domain = "shop.test"
	home, password := site.URL(x.domain), administratorPassword
	x.php(t, `wp_insert_post(["post_title" => "Kept", "post_name" => "kept", "post_status" => "publish", "post_content" => "see " . home_url("/kept/")]);`)
	x.good(t, "7.1.5", home, password)
	if text := x.admin(t, "a wrong password"); text != "" {
		t.Fatal("logged in with a wrong password")
	}
	x.logins(t, false)
	// WordPress itself is locked, and plugins are not.
	locked := func(want string) {
		t.Helper()
		got := x.php(t, `foreach (["/wp-config.php", "/wp-includes/x.php", "/wp-content/mu-plugins/x.php", "/wp-content/plugins/x.txt", "/wp-content/uploads/x.txt"] as $f) echo (int) (@file_put_contents(ABSPATH . $f, "x") === 1);`)
		if got != want {
			t.Fatal("may write", got, "instead of", want)
		}
	}
	locked("00011")
	x.php(t, `unlink(WP_PLUGIN_DIR . "/x.txt");`)

	// A new version across a release, together with a plugin and a theme.
	org.releases = []string{"7.2", "7.1.5"}
	if out = x.change(t, management.CheckInput{Changes: []management.WordPressChange{partChange("core", "", "update"),
		{Kind: "plugin", ID: "contact-form-7", Action: "add", Activate: true}, partChange("theme", "storefront", "add")}}); out.State != agent.Success {
		t.Fatal(out)
	}
	x.good(t, "7.2", home, password)
	if got := x.php(t, `echo (int) defined("WPCF7_VERSION"), (int) wp_get_theme("storefront")->exists();`); got != "11" {
		t.Fatal(got)
	}

	// A plugin that ends every page does not stay.
	if out = x.change(t, management.CheckInput{Changes: []management.WordPressChange{x.own(t, "ends-it", `if (!defined("WP_CLI")) { this_is_missing(); }`)}}); out.State != agent.Failed {
		t.Fatal(out)
	}
	t.Log("refused as", out.Info)
	x.good(t, "7.2", home, password)
	if got := x.php(t, `echo (int) is_dir(WP_PLUGIN_DIR . "/ends-it");`); got != "0" {
		t.Fatal("the plugin stayed")
	}

	// Managed keeps what is there, and locks it.
	if out = x.change(t, management.CheckInput{Mode: wordpress.Managed}); out.State != agent.Success {
		t.Fatal(out)
	}
	x.good(t, "7.2", home, password)
	locked("00001")
	if got := x.php(t, `echo (int) defined("WPCF7_VERSION"), (int) wp_get_theme("storefront")->exists(), (int) wp_is_file_mod_allowed("x");`); got != "110" {
		t.Fatal(got)
	}
	before := x.now().Active
	if out = x.change(t, management.CheckInput{Changes: []management.WordPressChange{x.own(t, "writes", `add_action("init", static fn() => @file_put_contents(__DIR__ . "/cache.css", "x"));`)}}); out.State != agent.Success {
		t.Fatal(out)
	}
	x.good(t, "7.2", home, password)
	if text := x.admin(t, password); !strings.Contains(text, "tried to write into wp-content/plugins/writes, but plugins and themes of this site are locked") {
		t.Fatal("nobody says which folder is locked")
	}
	must(t, x.Rollback(t.Context(), x.domain, x.now().Revision))
	if now := x.now().Active; now.Tree.Files != before.Tree.Files {
		t.Fatal("another version", now)
	}
	x.good(t, "7.2", home, password)

	// A new password, which the old one does not survive.
	password = "another battery staple"
	applyDeployment(t, x.SiteManager, x.now(), management.WordPressPassword, management.Selection{WithToken: true, Secret: []byte(password)})
	x.good(t, "7.2", home, password)
	if x.admin(t, administratorPassword) != "" {
		t.Fatal("the old password still opens wp-admin")
	}

	// A full copy has the data at its own address, and cannot change the shop.
	prod := x.now()
	in := management.Selection{StageDomain: filesStage}
	prod = applyDeployment(t, x.SiteManager, prod, "stage-prepare", in)
	facts, err := x.ManagementStaging(t.Context(), prod.ID)
	must(t, err)
	in.Baseline, in.Full = facts.BaselineID, true
	begin = time.Now()
	prod = applyDeployment(t, x.SiteManager, prod, "stage-seed", in)
	st, err := x.recorded(filesStage)
	must(t, err)
	st = applyDeployment(t, x.SiteManager, st, "stage-launch", liveVersion(prod))
	st = applyDeployment(t, x.SiteManager, st, "stage-activate", management.Selection{Candidate: st.Candidate.ID, Visibility: "local"})
	t.Log("a full copy took", time.Since(begin).Round(time.Second))
	x.domain = filesStage
	x.good(t, "7.2", site.PreviewURL(st.GuardedHost()), password)
	if got := x.php(t, `echo wp_get_environment_type(), "|", is_wp_error(wp_remote_get("https://api.wordpress.org/")) ? "blocked" : "open"; wp_delete_post(get_page_by_path("kept", OBJECT, "post")->ID, true);`); got != "staging|blocked" {
		t.Fatal(got)
	}
	x.logins(t, true)
	x.second(t)
	x.domain = "shop.test"
	x.good(t, "7.2", home, password)

	// Its backup becomes another site, at its own address.
	x.again(t, password)
	x.good(t, "7.2", home, password)
	x.volumes(t)
}

// again restores the shop from its backup as another one.
func (x *wordpressDocker) again(t *testing.T, password string) {
	t.Helper()
	one, _, data := openBackup(t, x.SiteManager, x.key, x.domain)
	path := filepath.Join(t.TempDir(), "site.tar")
	must(t, os.WriteFile(path, data, 0600))
	var plan ImportPlan
	var err error
	was, begin := x.domain, time.Now()
	for range 2 {
		plan, err = x.RestoreSite(t.Context(), one.ID, path, "copy-"+x.domain, plan.Confirmation, bytes.NewReader(read(t, x.host.key())))
		must(t, err)
	}
	x.domain = "copy-" + x.domain
	if s := x.now(); !s.Stopped {
		must(t, x.Lifecycle(t.Context(), x.domain, "stop", s.Revision))
	}
	must(t, x.Lifecycle(t.Context(), x.domain, "start", x.now().Revision))
	t.Log("a restore took", time.Since(begin).Round(time.Second))
	x.good(t, "7.2", site.PreviewURL(x.now().GuardedHost()), password)
	must(t, x.Lifecycle(t.Context(), x.domain, "stop", x.now().Revision))
	x.domain = was
}
