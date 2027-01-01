// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package messages

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/keelstead/keelstead/internal/testutil"
)

func standIn(p *testutil.Post) Sender {
	return Sender{p.URL + "/brevo", p.URL + "/resend", p.URL + "/postmark", p.URL + "/slack/", p.Roots}
}

var greeting = Message{ID: "one", To: "ada@example.com", Subject: "Läden · down", Text: "shop.example.com is down.\n.\n<b>&</b> since 10:00"}

func TestServices(t *testing.T) {
	p := testutil.NewPost(t)
	s, ctx := standIn(p), t.Context()
	port := p.Mail(t, false)
	for _, name := range []string{Brevo, Resend, Postmark, SMTP, Slack} {
		t.Run(name, func(t *testing.T) {
			p.Forget()
			good := Service{Name: name, From: p.From, Secret: []byte(p.Key)}
			want := testutil.Letter{Service: name, From: p.From, To: greeting.To, Subject: greeting.Subject, Text: greeting.Text}
			switch name {
			case SMTP:
				good.Server, good.Port, good.User = "127.0.0.1", port, "ops"
			case Slack:
				good.Secret = []byte(p.Hook())
				want = testutil.Letter{Service: name, Text: "shop.example.com is down.\n.\n&lt;b&gt;&amp;&lt;/b&gt; since 10:00"}
			}
			refused := func(to Service, want Problem) {
				t.Helper()
				err := s.Send(ctx, to, greeting)
				if err != want {
					t.Fatalf("got %v, want %v", err, want)
				}
				if strings.Contains(fmt.Sprintf("%#v %v", err, err), string(to.Secret)) {
					t.Fatal("the error has the key")
				}
			}
			if err := s.Send(ctx, good, greeting); err != nil {
				t.Fatal(err)
			}
			if got := p.Letters(""); len(got) != 1 || strings.TrimSuffix(got[0].Text, "\n") != want.Text || got[0].From != want.From || got[0].To != want.To || got[0].Subject != want.Subject && name != Slack {
				t.Fatalf("%q", got)
			}
			bad := good
			bad.Secret = []byte("https://hooks.slack.com/services/wrong")
			refused(bad, KeyRefused)
			if name == Slack {
				bad.Secret = []byte(p.URL + "/slack/services/" + p.Key)
				refused(bad, KeyRefused)
			} else {
				bad = good
				bad.From = "someone@example.org"
				refused(bad, SenderRefused)
			}
			if name != SMTP {
				p.Set(name, testutil.PostDown)
				refused(good, Unreachable)
				p.Set(name, testutil.PostBusy)
				refused(good, Busy)
			}
			p.Set(name, testutil.PostSlow)
			quick, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			if err := s.Send(quick, good, greeting); err != Unreachable || time.Since(start) > 5*time.Second {
				t.Fatal(err, time.Since(start))
			}
			if n := len(p.Letters("")); n != 1 {
				t.Fatal(n)
			}
		})
	}
	p.Set(Brevo, testutil.PostAddress)
	if err := s.Send(ctx, Service{Name: Brevo, From: p.From, Secret: []byte(p.Key)}, greeting); err != AddressRefused {
		t.Fatal(err)
	}
}

func TestMailServer(t *testing.T) {
	p := testutil.NewPost(t)
	s, ctx := standIn(p), t.Context()
	open, closed := p.Mail(t, false), p.Mail(t, true)
	to := Service{Name: SMTP, From: p.From, Server: "127.0.0.1", Port: open, User: "ops", Secret: []byte(p.Key)}
	for _, x := range []struct {
		mode, server, from string
		want               Problem
	}{
		{testutil.PostPlain, "", "", NoEncryption},
		{testutil.PostNoLogin, "", "", NoLogin},
		{testutil.PostLate, "", "other@example.com", SenderRefused},
		{"", "localhost", "", WrongName},
	} {
		p.Set(SMTP, x.mode)
		bad := to
		if x.server != "" {
			bad.Server = x.server
		}
		if x.from != "" {
			bad.From = x.from
		}
		if err := s.Send(ctx, bad, greeting); err != x.want {
			t.Errorf("%+v: %v", x, err)
		}
	}
	// A server on port 465 that answers without encryption gets nothing either.
	for _, port := range []int{open, closed} {
		conn, err := net.Dial("tcp", fmt.Sprint("127.0.0.1:", port))
		if err != nil {
			t.Fatal(err)
		}
		err = s.talk(conn, to, greeting, true)
		if port == open && (err == nil || ProblemOf(err) != NoEncryption) || port == closed && err != nil {
			t.Error(port, err)
		}
		conn.Close()
	}
	if got := p.Letters(""); len(got) != 1 || got[0].Service != SMTP {
		t.Fatal("sent without encryption", got)
	}
	p.Set(SMTP, testutil.PostOld)
	if err := s.Send(ctx, to, greeting); err != nil {
		t.Fatal(err)
	}
	to.Secret = []byte("wrong")
	if err := s.Send(ctx, to, greeting); err != KeyRefused {
		t.Fatal(err)
	}
	// A certificate nobody knows is refused, too.
	s.Roots = nil
	if err := s.Send(ctx, to, greeting); err != WrongName {
		t.Fatal(err)
	}
	if err := s.Send(ctx, Service{Name: SMTP, Server: "127.0.0.1", Port: 1}, greeting); err != Unreachable {
		t.Fatal(err)
	}
}

func TestLetter(t *testing.T) {
	text := string(letter("ops@example.com", Message{ID: "x", To: "ada@example.com", Subject: "a\r\nBcc: eve@example.org", Text: strings.Repeat("long ", 400) + "\n.\n"}))
	head, _, _ := strings.Cut(text, "\r\n\r\n")
	if strings.Contains(head, "\r\nBcc") || !strings.Contains(head, "Message-ID: <x@example.com>") {
		t.Fatal(head)
	}
	for line := range strings.SplitSeq(text, "\r\n") {
		if len(line) > 200 {
			t.Fatal("line of", len(line))
		}
	}
	if len(Fixed().Brevo) == 0 || ProblemOf(errors.New("x")) != Unreachable {
		t.Fatal("no default")
	}
}
