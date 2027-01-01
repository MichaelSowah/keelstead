// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/site"
)

const (
	// Caddy asks before every request to a private site. A page with many
	// files must leave connections to the agent for the dashboard.
	previewChecks = 4
	previewWait   = 3 * time.Second

	// previewSite is the ID of the site Caddy is about to serve.
	previewSite = "X-Keelstead-Site"

	previewClosed = "This private preview is closed. Open it again from Keelstead."
	previewBusy   = "Keelstead cannot check your access right now. Try again in a moment."
	previewStyle  = `body{font:16px/1.5 system-ui,sans-serif;margin:20vh auto;max-width:30rem;padding:0 1.5rem;color-scheme:light dark}`
	// The page lets go of the dashboard before it says anything. It shows the
	// dashboard the digest, and goes on once the dashboard answers. On the way
	// no address, page or script holds anything that opens the site.
	previewScript = `
const from = window.opener
window.opener = null
const say = (text) => { document.querySelector('p').textContent = text }
if (!from) say('` + previewClosed + `')
else {
  addEventListener('message', (e) => {
    if (e.source !== from) return
    if (e.data === 'open') location.replace('/')
    if (e.data === 'open wp-admin') location.replace('/wp-admin/')
    if (/^login [\w.-]+$/.test(e.data)) location.replace('/wp-login.php?keelstead=login#' + e.data.slice(6))
    if (e.data === 'close') window.close()
  })
  from.postMessage({ challenge: document.querySelector('p').dataset.challenge }, '*')
}
`
)

var (
	previewToken = regexp.MustCompile(`\A[A-Za-z0-9_-]{43}\z`)
	previewCSP   = "default-src 'none'; script-src " + sourceHash(previewScript) + "; style-src " + sourceHash(previewStyle) +
		"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
)

func sourceHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// previewPage shows text, or starts the entry page for one browser.
func previewPage(w http.ResponseWriter, status int, text, challenge string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", previewCSP)
	w.WriteHeader(status)
	p, script := "<p>", ""
	if challenge != "" {
		p, script = `<p data-challenge="`+challenge+`">`, "<script>"+previewScript+"</script>"
	}
	io.WriteString(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Private preview</title><style>`+
		previewStyle+`</style>`+p+text+`</p>`+script+"</html>\n")
}

// previewHTTP answers for private sites, and only through Caddy's block for
// that one address. Every other host name goes to the dashboard, which knows
// nothing of the check. The two never share a path, a cookie or an answer.
func previewHTTP(call func(*Request) Response, next http.Handler) http.Handler {
	both := newPlaces(previewChecks)
	ask := func(r *http.Request, req Request) Response {
		wait := time.NewTimer(previewWait)
		defer wait.Stop()
		slots := both.of(r)
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			req.Host = r.Host
			describeVisitor(r, &req)
			return call(&req)
		case <-wait.C:
		case <-r.Context().Done():
		}
		return Response{Code: "unavailable"}
	}
	refuse := func(w http.ResponseWriter, code string) {
		if code == "session" || code == "origin" {
			previewPage(w, http.StatusUnauthorized, previewClosed, "")
			return
		}
		previewPage(w, http.StatusServiceUnavailable, previewBusy, "")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := strings.CutSuffix(r.Host, ":"+site.PreviewPort)
		if !ok && fromPublic(r) {
			// Below the public address. The agent compares the rest of the name.
			label, _, below := strings.Cut(r.Host, ".")
			name, ok = label+".localhost", below
		}
		if !ok || !site.GuardedHost(name) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Caddy keeps the visitor's query when it asks for a check.
		path, _, query := strings.Cut(r.URL.RequestURI(), "?")
		if query && path != "/check" {
			path = ""
		}
		switch r.Method + " " + path {
		case "GET " + site.PreviewPath:
			// Always a new secret: the application may have set one it knows.
			// Lax, so that a link from an email opens a signed-in preview.
			var b [32]byte
			rand.Read(b[:])
			secret := base64.RawURLEncoding.EncodeToString(b[:])
			sum := sha256.Sum256([]byte(secret))
			http.SetCookie(w, &http.Cookie{Name: PreviewCookie, Value: secret, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, Path: "/"})
			previewPage(w, http.StatusOK, "Opening the private preview…", base64.RawURLEncoding.EncodeToString(sum[:]))
		case "GET /check":
			access, at := previewAccess(r), r.Header.Values(previewSite)
			if access == "" || len(at) != 1 || !backup.ValidID(at[0]) {
				refuse(w, "session")
				return
			}
			if res := ask(r, Request{Action: "preview_check", Target: at[0], Session: access}); res.Code != "preview_ok" {
				refuse(w, res.Code)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

// previewAccess reads the one access cookie. Whatever it accepts, Caddy
// removes before the application sees the request. See routing.privateBlock.
func previewAccess(r *http.Request) (access string) {
	for _, line := range r.Header.Values("Cookie") {
		for part := range strings.SplitSeq(line, ";") {
			value, ok := strings.CutPrefix(strings.TrimLeft(part, " \t"), PreviewCookie+"=")
			if !ok {
				continue
			}
			if access != "" || !previewToken.MatchString(value) {
				return ""
			}
			access = value
		}
	}
	return
}
