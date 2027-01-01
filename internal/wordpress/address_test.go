// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	ownHost  = "site-3f9a1c20.localhost:9443"
	panelTwo = "site-3f9a1c20.panel.example.com"
)

// What stands in for WordPress here: it says what it was asked, and answers with
// its own address in every way in which WordPress writes one.
const standIn = `<?php
$own = WP_HOME;
switch ($_GET['do'] ?? '') {
case 'seen':
    $raw = $HTTP_RAW_POST_DATA ?? file_get_contents('php://input');
    exit(bin2hex(json_encode(['home' => WP_HOME, 'host' => $_SERVER['HTTP_HOST'], 'uri' => $_SERVER['REQUEST_URI'], 'query' => $_SERVER['QUERY_STRING'],
        'referer' => $_SERVER['HTTP_REFERER'] ?? '', 'origin' => $_SERVER['HTTP_ORIGIN'] ?? '', 'get' => $_GET, 'post' => $_POST, 'request' => $_REQUEST, 'raw' => $raw])));
case 'page':
    header('Content-Length: 1');
    header('Link: <' . $own . '/wp-json/>; rel="https://api.w.org/"');
    header('Link: <' . $own . '/?p=1>; rel=shortlink', false);
    exit("<a href='$own/a'>" . json_encode($own . '/b') . rawurlencode($own . '/c') . rawurlencode(rawurlencode($own . '/d')) . '//' . substr($own, 8) . '/e');
case 'long':
    for ($i = 0; $i < 90000; $i++) echo $own, '/', $i, str_repeat('x', $i % 7), "\n", substr($own, 0, -5), '/', $i, "\n";
    exit;
case 'port': // WooCommerce forgets the port in some links.
    $short = substr($own, 0, -5);
    exit("$short/shop/ $short:8080/ $short.evil.test/ x$short " . $short);
case 'go':
    http_response_code(301);
    header('Location: ' . $own . '/wp-login.php?redirect_to=' . rawurlencode($own . '/wp-admin/'));
    setcookie('kept', $own);
    exit;
case 'made':
    http_response_code(201);
    header('Location: ' . $own . '/wp-json/wp/v2/posts/7');
    header('Content-Type: application/json; charset=UTF-8');
    exit(json_encode($own));
case 'file':
    header('Content-Type: application/octet-stream');
    header('Content-Length: ' . strlen($own));
    exit($own);
case 'download':
    header('Content-Type: text/xml');
    header('Content-Disposition: attachment; filename=export.xml');
    exit($own);
case 'clean':
    echo 'wrong ', $own, substr($own, 0, 20);
    ob_clean();
    exit('right ' . $own);
case 'mail':
    while (ob_get_level()) ob_end_clean();
    exit('x');
}
`

// wordpressAt serves the real settings file with the stand-in behind it.
func wordpressAt(t *testing.T, address string) func(host, method, path, kind, body string, more ...string) (*http.Response, string) {
	t.Helper()
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("requires PHP")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"wp-config.php": string(Config), "wp-settings.php": standIn, "index.php": "<?php require __DIR__ . '/wp-config.php';"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := l.Addr().String()
	l.Close()
	c := exec.Command(php, "-n", "-d", "display_errors=1", "-d", "error_reporting=-1", "-d", "output_buffering=4096", "-d", "pcre.jit=0", "-S", at, "-t", dir, filepath.Join(dir, "index.php"))
	c.Env = append(os.Environ(), "APP_URL="+address, "WORDPRESS_KEY="+strings.Repeat("k", 32))
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	for range 100 {
		if conn, err := net.Dial("tcp", at); err == nil {
			conn.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(host, method, path, kind, body string, more ...string) (*http.Response, string) {
		t.Helper()
		r, err := http.NewRequest(method, "http://"+at+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		if kind != "" {
			r.Header.Set("Content-Type", kind)
		}
		for i := 0; i+1 < len(more); i += 2 {
			r.Header.Set(more[i], more[i+1])
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		text, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(text)
	}
}

func seen(t *testing.T, text string) (got map[string]any) {
	t.Helper()
	data, err := hex.DecodeString(text)
	if err == nil {
		err = json.Unmarshal(data, &got)
	}
	if err != nil {
		t.Fatalf("%v: %.300s", err, text)
	}
	return got
}

// WordPress and its database know one address only, whichever one was opened.
func TestSecondAddressComesIn(t *testing.T) {
	ask := wordpressAt(t, "https://"+ownHost)
	const form = "application/x-www-form-urlencoded"
	path := func(host string) string {
		return "/?do=seen&redirect_to=https%3A%2F%2F" + strings.ReplaceAll(host, ":", "%3A") + "%2Fwp-admin%2F"
	}
	_, text := ask(panelTwo, "POST", path(panelTwo), form, "a[b]=see+https%3A%2F%2F"+panelTwo+"%2Fkept&c=next%3Dhttps%253A%252F%252F"+panelTwo+"%252Fx",
		"Referer", "https://"+panelTwo+"/wp-admin/post.php", "Origin", "https://"+panelTwo)
	got := seen(t, text)
	_, text = ask(ownHost, "POST", path(ownHost), form, "a[b]=see+https%3A%2F%2F"+strings.ReplaceAll(ownHost, ":", "%3A")+"%2Fkept&c=next%3Dhttps%253A%252F%252F"+strings.ReplaceAll(ownHost, ":", "%253A")+"%252Fx",
		"Referer", "https://"+ownHost+"/wp-admin/post.php", "Origin", "https://"+ownHost)
	want := seen(t, text)
	delete(got, "raw") // PHP has read this form already.
	delete(want, "raw")
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w || strings.Contains(g, "panel") || got["home"] != "https://"+ownHost {
		t.Fatalf("\n%s\n%s", g, w)
	}
	// The editor of WordPress sends JSON.
	_, text = ask(panelTwo, "POST", "/?do=seen", "application/json", `{"content":"<img src=\"https://`+panelTwo+`/a.png\">","x":"https:\/\/`+panelTwo+`\/b"}`)
	if raw := seen(t, text)["raw"]; raw != `{"content":"<img src=\"https://`+ownHost+`/a.png\">","x":"https:\/\/`+ownHost+`\/b"}` {
		t.Fatal(raw)
	}
	// A longer name is not this address.
	_, text = ask(panelTwo, "POST", "/?do=seen", form, "a=https%3A%2F%2F"+panelTwo+".evil.test")
	if a := seen(t, text)["post"].(map[string]any)["a"]; a != "https://"+panelTwo+".evil.test" {
		t.Fatal(a)
	}
}

// The browser only ever sees the address that it opened.
func TestSecondAddressGoesOut(t *testing.T) {
	ask := wordpressAt(t, "https://"+ownHost)
	for _, do := range []string{"page", "long", "go", "made", "clean"} {
		own, text := ask(ownHost, "GET", "/?do="+do, "", "")
		if do != "go" && do != "page" && !strings.Contains(text, "site-3f9a1c20.localhost") {
			t.Fatalf("%s: %.200s", do, text)
		}
		res, got := ask(panelTwo, "GET", "/?do="+do, "", "")
		want := strings.NewReplacer(ownHost, panelTwo, strings.ReplaceAll(ownHost, ":", "%3A"), panelTwo, strings.ReplaceAll(ownHost, ":", "%253A"), panelTwo, "site-3f9a1c20.localhost/", panelTwo+"/").Replace(text)
		if do == "page" {
			// The stand-in gave a wrong length, so the other answer was cut.
			want = "<a href='https://P/a'>\"https:\\/\\/P\\/b\"https%3A%2F%2FP%2Fchttps%253A%252F%252FP%252Fd//P/e"
			want = strings.ReplaceAll(want, "P", panelTwo)
		}
		if got != want {
			t.Errorf("%s: %d bytes, not %d: %.300s", do, len(got), len(want), got)
		}
		if res.StatusCode != own.StatusCode {
			t.Error(do, res.Status, own.Status)
		}
		for _, name := range []string{"Location", "Link"} {
			g, w := strings.Join(res.Header[name], "|"), strings.Join(own.Header[name], "|")
			w = strings.NewReplacer(ownHost, panelTwo, strings.ReplaceAll(ownHost, ":", "%3A"), panelTwo).Replace(w)
			if g != w {
				t.Error(do, name, g, w)
			}
		}
	}
	at := "https://" + panelTwo
	if _, text := ask(panelTwo, "GET", "/?do=port", "", ""); text != at+"/shop/ https://site-3f9a1c20.localhost:8080/ https://site-3f9a1c20.localhost.evil.test/ x"+at+" "+at {
		t.Error(text)
	}
	for _, do := range []string{"file", "download"} {
		if _, text := ask(panelTwo, "GET", "/?do="+do, "", ""); text != "https://"+ownHost {
			t.Error(do, text)
		}
	}
	if _, text := ask(panelTwo, "GET", "/?do=mail", "", ""); text != "x" {
		t.Error(text)
	}
}

// Only a private site has a second address, and only below its own name.
func TestNoOtherSecondAddress(t *testing.T) {
	for address, hosts := range map[string][]string{
		"https://" + ownHost: {"evil.test", "site-00000000.panel.example.com", "site-3f9a1c20", "site-3f9a1c20.localhost", "site-3f9a1c20.a b", "xsite-3f9a1c20.example.com"},
		"https://shop.test":  {"shop.example.com", "evil.test"},
		"https://copy-0b0e1f0c-9a55-4d0e-8a3e-0a1b2c3d4e5f.localhost:9443": {"copy-0b0e1f0c-9a55-4d0e-8a3e-0a1b2c3d4e50.panel.example.com"},
	} {
		ask := wordpressAt(t, address)
		for _, host := range hosts {
			if host == "site-3f9a1c20.a b" {
				host = "site-3f9a1c20.-_.com"
			}
			_, text := ask(host, "GET", "/?do=seen", "", "")
			if got := seen(t, text); got["host"] != host || got["home"] != address {
				t.Error(host, got)
			}
			if _, text = ask(host, "GET", "/?do=clean", "", ""); text != "right "+address {
				t.Error(host, text)
			}
		}
	}
	copied := "copy-0b0e1f0c-9a55-4d0e-8a3e-0a1b2c3d4e5f."
	if _, text := wordpressAt(t, "https://"+copied+"localhost:9443")(copied+"panel.example.com", "GET", "/?do=clean", "", ""); text != "right https://"+copied+"panel.example.com" {
		t.Error(text)
	}
}
