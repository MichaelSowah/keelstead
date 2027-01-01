// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package testutil

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Letter is a message that a stand-in accepted.
type Letter struct{ Service, From, To, Subject, Text string }

// Post answers for Brevo, Resend, Postmark, Slack and a mail server, without a
// network. It accepts only its key and its sender address.
type Post struct {
	Key, From string
	Roots     *x509.CertPool
	URL       string
	mu        sync.Mutex
	letters   []Letter
	tries     map[string]int
	modes     map[string]string
	held      chan struct{}
	tls       *tls.Config
}

// What a service does besides its work.
const (
	PostDown    = "down"    // It answers with 503.
	PostSlow    = "slow"    // It never answers.
	PostBusy    = "busy"    // It has too much to do.
	PostAddress = "address" // It does not know this server.
	PostPlain   = "plain"   // The mail server has no encryption.
	PostNoLogin = "nologin" // It does not say how to log in.
	PostOld     = "old"     // It knows only the older login.
	PostLate    = "late"    // It refuses the sender after the recipient.
)

func NewPost(t testing.TB) *Post {
	p := &Post{Key: "post-office-key", From: "ops@example.com", tries: map[string]int{}, modes: map[string]string{}, held: make(chan struct{})}
	s := httptest.NewTLSServer(http.HandlerFunc(p.serve))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(p.held) })
	p.URL, p.Roots, p.tls = s.URL, x509.NewCertPool(), &tls.Config{Certificates: s.TLS.Certificates}
	p.Roots.AddCert(s.Certificate())
	return p
}

func (p *Post) Hook() string { return "https://hooks.slack.com/services/" + p.Key }

func (p *Post) Set(service, mode string) { p.mu.Lock(); defer p.mu.Unlock(); p.modes[service] = mode }
func (p *Post) mode(service string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.modes[service]
}

// Letters are all of them, or only those of one service.
func (p *Post) Letters(service string) (list []Letter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.letters {
		if service == "" || l.Service == service {
			list = append(list, l)
		}
	}
	return
}

func (p *Post) Forget() { p.mu.Lock(); defer p.mu.Unlock(); p.letters = nil; clear(p.tries) }

// Tries counts also what was refused.
func (p *Post) Tries(service string) int { p.mu.Lock(); defer p.mu.Unlock(); return p.tries[service] }

func (p *Post) try(service string) { p.mu.Lock(); defer p.mu.Unlock(); p.tries[service]++ }
func (p *Post) take(l Letter)      { p.mu.Lock(); defer p.mu.Unlock(); p.letters = append(p.letters, l) }

func (p *Post) serve(w http.ResponseWriter, r *http.Request) {
	service, hook, _ := strings.Cut(strings.Trim(r.URL.Path, "/"), "/")
	p.try(service)
	reply := func(status int, text string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	}
	var body struct {
		From, To, Subject, Text, TextBody, TextContent json.RawMessage
		Sender                                         struct{ Email string }
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil {
		reply(400, "{}")
		return
	}
	text := func(raw json.RawMessage) (s string) { _ = json.Unmarshal(raw, &s); return }
	switch p.mode(service) {
	case PostDown:
		reply(503, "<html>")
		return
	case PostBusy:
		reply(429, `{"message":"Too many requests"}`)
		return
	case PostAddress:
		reply(401, `{"message":"We have detected you are using an unrecognised IP address","code":"unauthorized"}`)
		return
	case PostSlow:
		select {
		case <-r.Context().Done():
		case <-p.held:
		}
		return
	}
	plain := func(from string) string {
		if a, err := mail.ParseAddress(from); err == nil {
			return a.Address
		}
		return from
	}
	// Each one repeats the key in its refusal, as a service might.
	switch service {
	case "brevo":
		var to []struct{ Email string }
		if r.Header.Get("api-key") != p.Key {
			reply(401, `{"message":"Key not found `+r.Header.Get("api-key")+`","code":"unauthorized"}`)
		} else if body.Sender.Email != p.From {
			reply(400, `{"code":"invalid_parameter","message":"Sending has been rejected because the sender you used is not valid."}`)
		} else if json.Unmarshal(body.To, &to) != nil || len(to) != 1 {
			reply(400, `{"code":"invalid_parameter","message":"to is not valid"}`)
		} else {
			p.take(Letter{service, body.Sender.Email, to[0].Email, text(body.Subject), text(body.TextContent)})
			reply(201, `{"messageId":"<1@relay>"}`)
		}
	case "resend":
		var to []string
		if r.Header.Get("Authorization") != "Bearer "+p.Key {
			reply(401, `{"statusCode":401,"name":"invalid_api_key","message":"API key is invalid `+r.Header.Get("Authorization")+`"}`)
		} else if plain(text(body.From)) != p.From {
			reply(403, `{"statusCode":403,"name":"validation_error","message":"The example.org domain is not verified. Please, add and verify your domain"}`)
		} else if json.Unmarshal(body.To, &to) != nil || len(to) != 1 {
			reply(422, `{"name":"missing_required_field"}`)
		} else {
			p.take(Letter{service, plain(text(body.From)), to[0], text(body.Subject), text(body.Text)})
			reply(200, `{"id":"49a3999c-0ce1-4ea6-ab68-afcd6dc2e794"}`)
		}
	case "postmark":
		if r.Header.Get("X-Postmark-Server-Token") != p.Key {
			reply(401, `{"ErrorCode":10,"Message":"No Account or Server API tokens were supplied `+r.Header.Get("X-Postmark-Server-Token")+`"}`)
		} else if plain(text(body.From)) != p.From {
			reply(422, `{"ErrorCode":400,"Message":"The 'From' address you supplied is not a Sender Signature on your account."}`)
		} else {
			p.take(Letter{service, plain(text(body.From)), text(body.To), text(body.Subject), text(body.TextBody)})
			reply(200, `{"ErrorCode":0,"Message":"OK","MessageID":"b7bc2f4a"}`)
		}
	case "slack":
		if hook != "services/"+p.Key {
			reply(404, "no_service")
			return
		}
		p.take(Letter{Service: service, Text: text(body.Text)})
		_, _ = io.WriteString(w, "ok")
	default:
		reply(404, "{}")
	}
}

// Mail starts a mail server on 127.0.0.1 and returns its port. Its user is ops.
// With encrypted, it speaks TLS from the first byte.
func (p *Post) Mail(t testing.TB, encrypted bool) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if encrypted {
					p.converse(tls.Server(conn, p.tls), true)
				} else {
					p.converse(conn, false)
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func (p *Post) converse(conn net.Conn, encrypted bool) {
	p.try("smtp")
	if p.mode("smtp") == PostSlow {
		<-p.held
		return
	}
	in := bufio.NewReader(conn)
	say := func(text string) { fmt.Fprintf(conn, "%s\r\n", text) }
	line := func() (string, bool) {
		s, err := in.ReadString('\n')
		return strings.TrimRight(s, "\r\n"), err == nil
	}
	say("220 post ready")
	known, from, to := false, "", ""
	for {
		s, ok := line()
		if !ok {
			return
		}
		mode := p.mode("smtp")
		word, rest, _ := strings.Cut(s, " ")
		switch strings.ToUpper(word) {
		case "EHLO":
			offers := []string{"post"}
			if !encrypted && mode != PostPlain {
				offers = append(offers, "STARTTLS")
			}
			switch mode {
			case PostNoLogin:
			case PostOld:
				offers = append(offers, "AUTH LOGIN")
			default:
				offers = append(offers, "AUTH PLAIN LOGIN")
			}
			for i, o := range offers {
				say("250" + map[bool]string{true: " ", false: "-"}[i == len(offers)-1] + o)
			}
		case "STARTTLS":
			say("220 go on")
			secure := tls.Server(conn, p.tls)
			if secure.Handshake() != nil {
				return
			}
			conn, in, encrypted = secure, bufio.NewReader(secure), true
		case "AUTH":
			if !encrypted {
				p.take(Letter{Service: "without encryption", Text: s})
			}
			decode := func(s string) string { b, _ := base64.StdEncoding.DecodeString(s); return string(b) }
			if kind, first, _ := strings.Cut(rest, " "); kind == "PLAIN" {
				known = decode(first) == "\x00ops\x00"+p.Key
			} else {
				say("334 VXNlcm5hbWU6")
				user, _ := line()
				say("334 UGFzc3dvcmQ6")
				password, _ := line()
				known = decode(user) == "ops" && decode(password) == p.Key
			}
			if !known {
				say("535 5.7.8 Authentication failed for " + rest)
				continue
			}
			say("235 welcome")
		case "MAIL":
			from = between(rest)
			if from != p.From && mode != PostLate {
				say("553 5.7.1 not yours")
				continue
			}
			say("250 ok")
		case "RCPT":
			to = between(rest)
			if from != p.From {
				say("553 5.7.1 <" + from + ">: Sender address rejected: not owned by user ops")
				continue
			}
			say("250 ok")
		case "DATA":
			say("354 go on")
			var lines []string
			for s, ok = line(); ok && s != "."; s, ok = line() {
				lines = append(lines, strings.TrimPrefix(s, "."))
			}
			if m, err := mail.ReadMessage(strings.NewReader(strings.Join(lines, "\r\n"))); err == nil && known {
				text, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
				subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
				p.take(Letter{"smtp", from, to, subject, strings.ReplaceAll(string(text), "\r\n", "\n")})
			}
			say("250 taken")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("502 what")
		}
	}
}

func between(s string) string {
	_, s, _ = strings.Cut(s, "<")
	s, _, _ = strings.Cut(s, ">")
	return s
}

// Texts are everything that left, for a search.
func (p *Post) Texts() []string {
	var out []string
	for _, l := range p.Letters("") {
		out = append(out, l.Subject, l.Text)
	}
	return slices.Clip(out)
}
