// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package messages hands one text to an email service or to Slack.
package messages

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

const (
	Brevo    = "brevo"
	Resend   = "resend"
	Postmark = "postmark"
	SMTP     = "smtp"
	Slack    = "slack"
)

// SlackHooks is the only address that a webhook may have.
const SlackHooks = "https://hooks.slack.com/"

const sendTime = 30 * time.Second

// Service is where a message goes. Secret is the API key, the password or the
// webhook.
type Service struct {
	Name, From, Server string
	Port               int
	User               string
	Secret             []byte
}

// Message has no recipient for Slack. An email with the same ID is the same one.
type Message struct{ ID, To, Subject, Text string }

// Problem is why a service did not take a message. It never has an answer of the
// service, because that can repeat a key or an address.
type Problem string

const (
	KeyRefused     Problem = "key_refused"
	SenderRefused  Problem = "sender_refused"
	AddressRefused Problem = "address_refused"
	Refused        Problem = "message_refused"
	Busy           Problem = "service_busy"
	Unreachable    Problem = "unreachable"
	NoEncryption   Problem = "no_encryption"
	WrongName      Problem = "certificate_wrong"
	NoLogin        Problem = "no_login"
)

func (p Problem) Error() string {
	switch p {
	case KeyRefused:
		return "the service refused the key or password; replace it"
	case SenderRefused:
		return "the service refused the sender address; confirm it there first"
	case AddressRefused:
		return "the service does not accept this server's IP address; allow it there first"
	case Refused:
		return "the service did not accept the message; check the account there"
	case Busy:
		return "the service accepts no more messages at the moment; check its limits"
	case NoEncryption:
		return "the mail server offers no encryption, so nothing was sent; use another port or server"
	case WrongName:
		return "the certificate of the service is not valid for its name; check the server name"
	case NoLogin:
		return "the mail server offers no login with a password; use another port or server"
	}
	return "the service did not answer; check its address and the connection of this server"
}

// ProblemOf names every failure, also one that the network caused.
func ProblemOf(err error) Problem {
	if p, ok := errors.AsType[Problem](err); ok {
		return p
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return WrongName
	}
	return Unreachable
}

// Sender has the addresses of the services. Only a test uses others than Fixed.
type Sender struct {
	Brevo, Resend, Postmark, Slack string
	Roots                          *x509.CertPool
}

func Fixed() Sender {
	return Sender{"https://api.brevo.com/v3/smtp/email", "https://api.resend.com/emails", "https://api.postmarkapp.com/email", SlackHooks, nil}
}

// Send returns once the service took the message. Every error is a Problem.
func (s Sender) Send(ctx context.Context, to Service, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, sendTime)
	defer cancel()
	var err error
	switch to.Name {
	case Brevo:
		err = s.brevo(ctx, to, m)
	case Resend:
		err = s.resend(ctx, to, m)
	case Postmark:
		err = s.postmark(ctx, to, m)
	case SMTP:
		err = s.smtp(ctx, to, m)
	case Slack:
		err = s.slack(ctx, to, m)
	default:
		err = Refused
	}
	if err != nil {
		return ProblemOf(err)
	}
	return nil
}

func sender(address string) string {
	return (&mail.Address{Name: "Keelstead", Address: address}).String()
}

type person struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

func (s Sender) brevo(ctx context.Context, to Service, m Message) error {
	status, body, err := s.post(ctx, s.Brevo, http.Header{"Api-Key": {string(to.Secret)}}, struct {
		Sender  person   `json:"sender"`
		To      []person `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"textContent"`
	}{person{to.From, "Keelstead"}, []person{{Email: m.To}}, m.Subject, m.Text})
	if err != nil || status == http.StatusCreated {
		return err
	}
	return judge(status, body, status == http.StatusUnauthorized)
}

func (s Sender) resend(ctx context.Context, to Service, m Message) error {
	status, body, err := s.post(ctx, s.Resend, http.Header{"Authorization": {"Bearer " + string(to.Secret)}}, struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
	}{sender(to.From), []string{m.To}, m.Subject, m.Text})
	if err != nil {
		return err
	}
	if status == http.StatusOK && answer(body).ID != "" {
		return nil
	}
	return judge(status, body, strings.HasSuffix(answer(body).Name, "_api_key") || status == http.StatusUnauthorized)
}

func (s Sender) postmark(ctx context.Context, to Service, m Message) error {
	status, body, err := s.post(ctx, s.Postmark, http.Header{"X-Postmark-Server-Token": {string(to.Secret)}}, struct{ From, To, Subject, TextBody string }{
		sender(to.From), m.To, m.Subject, m.Text})
	if err != nil {
		return err
	}
	code := answer(body).ErrorCode
	switch {
	case status == http.StatusOK && code != nil && *code == 0:
		return nil
	case code != nil && (*code == 400 || *code == 401):
		return SenderRefused
	}
	return judge(status, body, status == http.StatusUnauthorized)
}

func (s Sender) slack(ctx context.Context, to Service, m Message) error {
	path, ok := strings.CutPrefix(string(to.Secret), SlackHooks)
	if !ok {
		return KeyRefused
	}
	status, body, err := s.post(ctx, s.Slack+path, nil, struct {
		Text string `json:"text"`
	}{strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(m.Text)})
	if err != nil {
		return err
	}
	if status == http.StatusOK && string(bytes.TrimSpace(body)) == "ok" {
		return nil
	}
	return judge(status, nil, status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusGone)
}

type reply struct {
	ID, Name, Message string
	ErrorCode         *int
}

func answer(body []byte) (r reply) {
	_ = json.Unmarshal(body, &r)
	return
}

// judge tells a refused sender apart from a refused key. The services say it in
// words, so the words decide only between two refusals.
func judge(status int, body []byte, key bool) error {
	text := strings.ToLower(answer(body).Message)
	switch {
	case strings.Contains(text, "ip address"):
		return AddressRefused
	case key:
		return KeyRefused
	case status == http.StatusTooManyRequests:
		return Busy
	case status >= 500:
		return Unreachable
	case aboutSender(text):
		return SenderRefused
	}
	return Refused
}

func aboutSender(text string) bool {
	for _, word := range []string{"sender", "from address", "not verified", "verify a domain", "`from`"} {
		if strings.Contains(strings.ToLower(text), word) {
			return true
		}
	}
	return false
}

// post follows no redirect, because it would take the key along.
func (s Sender) post(ctx context.Context, address string, header http.Header, body any) (int, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	maps.Copy(r.Header, header)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	client := http.Client{
		Transport: &http.Transport{DisableKeepAlives: true, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, MaxResponseHeaderBytes: 64 << 10,
			TLSClientConfig: &tls.Config{RootCAs: s.Roots, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(r)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res.StatusCode, answer, err
}
