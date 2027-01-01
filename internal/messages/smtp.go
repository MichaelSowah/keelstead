// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package messages

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tlsPort is encrypted from the first byte. Every other port has to offer
// STARTTLS before it gets the password.
const tlsPort = 465

func (s Sender) smtp(ctx context.Context, to Service, m Message) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(to.Server, strconv.Itoa(to.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	return s.talk(conn, to, m, to.Port == tlsPort)
}

func (s Sender) talk(conn net.Conn, to Service, m Message, encrypted bool) error {
	cfg := &tls.Config{ServerName: to.Server, RootCAs: s.Roots, MinVersion: tls.VersionTLS12}
	if encrypted {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, to.Server)
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return NoEncryption
	}
	if err != nil {
		return refusal(err, Refused)
	}
	if !encrypted {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return NoEncryption
		}
		if err = c.StartTLS(cfg); err != nil {
			return refusal(err, NoEncryption)
		}
	}
	if err = login(c, to); err != nil {
		return err
	}
	if err = c.Mail(to.From); err != nil {
		return refusal(err, SenderRefused)
	}
	if err = c.Rcpt(m.To); err != nil {
		return refusal(err, Refused)
	}
	w, err := c.Data()
	if err != nil {
		return refusal(err, Refused)
	}
	if _, err = w.Write(letter(to.From, m)); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return refusal(err, Refused)
	}
	// The server has the message. How it says goodbye does not matter.
	_ = c.Quit()
	return nil
}

func login(c *smtp.Client, to Service) error {
	_, kinds := c.Extension("AUTH")
	var auth smtp.Auth
	switch list := strings.Fields(strings.ToUpper(kinds)); {
	case slices.Contains(list, "PLAIN"):
		auth = smtp.PlainAuth("", to.User, string(to.Secret), to.Server)
	case slices.Contains(list, "LOGIN"):
		auth = &loginAuth{to.User, to.Secret}
	default:
		return NoLogin
	}
	if err := c.Auth(auth); err != nil {
		return refusal(err, KeyRefused)
	}
	return nil
}

// loginAuth is the older way that some mail servers offer alone.
type loginAuth struct {
	user     string
	password []byte
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, NoEncryption
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(challenge []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if strings.HasPrefix(strings.ToLower(string(challenge)), "user") {
		return []byte(a.user), nil
	}
	return a.password, nil
}

// refusal reads the answer of a mail server. Many servers refuse the sender only
// with the recipient or after the text, so their words decide then.
func refusal(err error, what Problem) error {
	e, ok := errors.AsType[*textproto.Error](err)
	switch {
	case !ok:
		return err
	case e.Code < 500:
		return Busy
	case what == Refused && aboutSender(e.Msg):
		return SenderRefused
	}
	return what
}

func letter(from string, m Message) []byte {
	var b bytes.Buffer
	_, domain, _ := strings.Cut(from, "@")
	fmt.Fprintf(&b, "From: %s\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\n", sender(from), m.To, mime.QEncoding.Encode("utf-8", m.Subject),
		time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 -0700"), m.ID, domain)
	b.WriteString("Auto-Submitted: auto-generated\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	w := quotedprintable.NewWriter(&b)
	_, _ = w.Write([]byte(strings.ReplaceAll(m.Text, "\n", "\r\n")))
	_ = w.Close()
	return b.Bytes()
}
