// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func answers(list ...string) Lookup {
	return func(context.Context, string) (out []netip.Addr, err error) {
		for _, v := range list {
			out = append(out, netip.MustParseAddr(v))
		}
		return
	}
}

// What an operator may type, and what each address turns into.
func TestDestinations(t *testing.T) {
	for _, v := range []struct {
		raw            string
		dns            []string
		address        string
		local, private bool
		follow         bool
	}{
		{"https://app.example.org", []string{"93.184.216.34", "93.184.216.35", "2606:2800:220:1::1"}, "93.184.216.34:443", false, false, true},
		{"https://app.example.org:8444", []string{"93.184.216.34"}, "93.184.216.34:8444", false, false, true},
		{"https://app.example.org", []string{"93.184.216.34", "64:ff9b::5db8:d822"}, "93.184.216.34:443", false, false, true},
		{" HTTPS://App.Example.org:443 ", []string{"::ffff:93.184.216.34"}, "93.184.216.34:443", false, false, true},
		{"https://10.1.2.3", nil, "10.1.2.3:443", false, true, false},
		{"http://10.1.2.3", nil, "10.1.2.3:80", false, true, false},
		{"http://192.168.1.20:3000", nil, "192.168.1.20:3000", false, true, false},
		{"http://100.64.3.2:9000", nil, "100.64.3.2:9000", false, true, false},
		{"http://nas.home.arpa:5000", []string{"172.16.4.4", "fd12:3456::1"}, "172.16.4.4:5000", false, true, false},
		{"https://nas.home.arpa", []string{"172.16.4.4"}, "172.16.4.4:443", false, true, false},
		{"http://127.0.0.1:3000", nil, "127.0.0.1:3000", true, false, false},
		{"http://localhost:3000", nil, "127.0.0.1:3000", true, false, false},
		{"https://localhost:5001", nil, "127.0.0.1:5001", true, false, false},
		{"http://127.0.0.1:17432", nil, "127.0.0.1:17432", true, false, false},
	} {
		list, err := answers(v.dns...).Resolve(t.Context(), "site.test", CleanOrigin(v.raw))
		if err != nil || len(list) == 0 {
			t.Error(v.raw, list, err)
			continue
		}
		o := list[0]
		if o.Address != v.address || o.Local() != v.local || o.Private() != v.private || o.CanFollow() != v.follow || o.Validate("site.test") != nil {
			t.Errorf("%s: %+v local %v private %v follow %v", v.raw, o, o.Local(), o.Private(), o.CanFollow())
		}
	}
}

// Nothing here may ever be asked, however it is written.
func TestForbiddenDestinations(t *testing.T) {
	refused := func(want error, raw string, dns ...string) {
		t.Helper()
		asked := false
		find := Lookup(func(ctx context.Context, name string) ([]netip.Addr, error) {
			asked = true
			return answers(dns...)(ctx, name)
		})
		list, err := find.Resolve(t.Context(), "site.test", CleanOrigin(raw))
		if !errors.Is(err, want) || len(list) > 0 {
			t.Errorf("%s %v: %v %v, expected %v", raw, dns, list, err, want)
		}
		if len(dns) == 0 && asked {
			t.Errorf("%s: asked DNS", raw)
		}
	}
	for _, port := range []string{"22", "80", "443", "2019", "2222", "2375", "3306", "5432", "8080", "8443", "9443", "33060"} {
		for _, host := range []string{"127.0.0.1", "localhost"} {
			for _, scheme := range []string{"http", "https"} {
				refused(OriginForbidden, scheme+"://"+host+":"+port)
			}
		}
	}
	for _, raw := range []string{
		"http://169.254.169.254", "http://169.254.1.1:3000", "http://100.100.100.200", "https://168.63.129.16", "http://0.0.0.0:3000", "http://127.0.0.2:3000",
		"http://127.0.0.53:3000", "http://224.0.0.1:3000", "http://255.255.255.255:3000", "http://192.0.2.1:3000", "http://198.18.0.1:3000", "http://203.0.113.9:3000",
		"http://240.0.0.1:3000", "http://10.246.0.2:3000", "http://app.localhost:3000", "http://127.0.0.1", "https://127.0.0.1", "http://localhost",
	} {
		refused(OriginForbidden, raw)
	}
	for _, raw := range []string{
		"http://2130706433:3000", "http://0x7f000001:3000", "http://017700000001:3000", "http://0177.0.0.1:3000", "http://127.1:3000", "http://127.0.1:3000",
		"http://127.0.0.0x1:3000", "http://0x7f.0.0.0x1:3000", "http://127.0.0.01:3000", "http://127.0.0.1.:3000", "http://%31%32%37.0.0.1:3000", "http://127。0。0。1:3000",
		"http://user@10.0.0.1", "http://10.0.0.1/path", "http://10.0.0.1?x=1", "http://10.0.0.1#x", "http://10.0.0.1:0", "http://10.0.0.1:65536", "http://10.0.0.1:080",
		"http://10.0.0.1:", "https://93.184.216.34", "ftp://10.0.0.1", "//10.0.0.1", "10.0.0.1", "", "https://intranet", "http://10.0.0.1:8000\n.example.org", "https://" + strings.Repeat("a", 300),
	} {
		refused(OriginInvalid, raw)
	}
	for _, raw := range []string{"http://[::1]:3000", "http://[::ffff:127.0.0.1]:3000", "https://[64:ff9b::7f00:1]", "http://[fd00:ec2::254]", "http://[::ffff:a9fe:a9fe]"} {
		refused(OriginIPv6, raw)
	}
	refused(OriginInsecure, "http://93.184.216.34")
	refused(OriginInsecure, "http://app.example.org", "93.184.216.34")
	refused(OriginInsecure, "http://app.example.org:8000", "93.184.216.34")
	for _, bad := range []string{
		"127.0.0.1", "127.0.0.53", "169.254.169.254", "100.100.100.200", "168.63.129.16", "10.246.1.1", "0.0.0.0", "224.0.0.1", "192.0.2.1", "198.18.0.1", "::1", "::", "fe80::1", "ff02::1",
		"fd00:ec2::254", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "64:ff9b::a00:1", "64:ff9b:1::1", "2001:db8::1", "2001::1", "2002:7f00:1::1", "::127.0.0.1",
	} {
		refused(OriginForbidden, "https://app.example.org", bad)
		// One of many is enough, wherever it stands.
		refused(OriginForbidden, "https://app.example.org", "93.184.216.34", bad)
		refused(OriginForbidden, "https://app.example.org", bad, "93.184.216.34")
	}
	refused(OriginMixed, "https://app.example.org", "93.184.216.34", "10.0.0.1")
	refused(OriginMixed, "https://app.example.org", "10.0.0.1", "2606:2800:220:1::1")
	refused(OriginIPv6, "https://app.example.org", "2606:2800:220:1::1")
	refused(OriginInvalid, "https://site.test", "93.184.216.34") // The site itself.
	for want, err := range map[error]error{OriginDNS: errors.New("timeout"), OriginUnknown: &net.DNSError{IsNotFound: true}} {
		_, got := Lookup(func(context.Context, string) ([]netip.Addr, error) { return nil, err }).Resolve(t.Context(), "site.test", "https://app.example.org")
		if !errors.Is(got, want) {
			t.Error(got, want)
		}
	}
}

// A saved address is checked again before each use, without DNS.
func TestSavedDestinations(t *testing.T) {
	for url, addresses := range map[string][]string{
		"https://app.example.org":      {"127.0.0.1:443", "169.254.169.254:443", "93.184.216.34:80", "93.184.216.34", "10.246.0.9:443", "[2606:2800:220:1::1]:443", "93.184.216.034:443", ""},
		"http://app.example.org:8000":  {"93.184.216.34:8000", "10.0.0.1:80"},
		"http://10.0.0.1:8000":         {"10.0.0.2:8000", "10.0.0.1:8001"},
		"http://127.0.0.1:3000":        {"127.0.0.1:3001", "127.0.0.2:3000"},
		"http://127.0.0.1:5432":        {"127.0.0.1:5432"},
		"http://169.254.169.254":       {"169.254.169.254:80"},
		"https://app.example.org:8444": {"93.184.216.34:443"},
	} {
		for _, address := range addresses {
			if err := (Origin{url, address}).Validate("site.test"); err == nil {
				t.Error("accepted", url, address)
			}
		}
	}
}

// A version from before the choices has the digest it always had, and cannot
// have a destination that did not exist then.
func TestForwardDigest(t *testing.T) {
	spec := Spec{Domain: "site.test", Type: "proxy", Health: "/"}
	old := Origin{"https://one.example.org", "11.22.33.44:443"}
	c := Candidate{}.Forwards(old, "/")
	if c.Digest != old.Digest("/") || spec.ValidForward(c, "/") != nil {
		t.Fatal(c)
	}
	seen := map[string]bool{c.Digest: true}
	for _, host := range []string{SendsUpstream, SendsVisitor} {
		next := Candidate{Host: host}.Forwards(old, "/")
		if seen[next.Digest] || spec.ValidForward(next, "/") != nil || next.SameRelease(c) {
			t.Fatal(next)
		}
		seen[next.Digest] = true
	}
	for _, o := range []Origin{{"https://one.example.org:8444", "11.22.33.44:8444"}, {"http://10.0.0.1", "10.0.0.1:80"}, {"http://127.0.0.1:3000", "127.0.0.1:3000"}, {"http://localhost:15000", "127.0.0.1:15000"}, {"https://one.example.org", "10.0.0.1:443"}} {
		if c := (Candidate{}).Forwards(o, "/"); spec.ValidForward(c, "/") == nil {
			t.Error("old form accepted", o)
		}
		if c := (Candidate{Host: SendsUpstream}).Forwards(o, "/"); spec.ValidForward(c, "/") != nil {
			t.Error("refused", o)
		}
	}
	if spec.ValidForward(Candidate{Host: "other"}.Forwards(old, "/"), "/") == nil {
		t.Fatal("unknown choice")
	}
}

// The check sends what Caddy will send, follows nothing and reads no body.
func TestForwardProbe(t *testing.T) {
	var host, proto string
	status := http.StatusOK
	hidden := false
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal" {
			hidden = true
		}
		host, proto = r.Host, r.Header.Get("X-Forwarded-Proto")
		w.Header().Set("Location", "/internal")
		w.WriteHeader(status)
	}))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = listener
	srv.Start()
	defer srv.Close()
	address := listener.Addr().String()
	s := Site{Spec: Spec{Domain: "site.test", Type: "proxy", Health: "/up"}}
	o := Origin{"http://" + address, address}
	if err := o.Probe(t.Context(), s); err != nil || host != address || proto != "" {
		t.Fatal(err, host, proto)
	}
	if err := (Candidate{Host: SendsUpstream, Origin: o}).ProbeForward(t.Context(), s); err != nil || host != address || proto != "https" {
		t.Fatal(err, host, proto)
	}
	if err := (Candidate{Host: SendsVisitor, Origin: o}).ProbeForward(t.Context(), s); err != nil || host != "site.test" {
		t.Fatal(err, host)
	}
	status = http.StatusFound
	var answer *StatusError
	if err := o.Probe(t.Context(), s); !errors.As(err, &answer) || !errors.Is(err, OriginStatus) || answer.Status != 302 || answer.Path != "/up" || hidden {
		t.Fatal(err, hidden)
	}
	srv.Close()
	if err := o.Probe(t.Context(), s); !errors.Is(err, OriginUnreachable) {
		t.Fatal(err)
	}
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	address = secure.Listener.Addr().String()
	if err := (Origin{"https://localhost:" + address[strings.LastIndex(address, ":")+1:], address}).Probe(t.Context(), s); !errors.Is(err, OriginCertificate) {
		t.Fatal(err)
	}
}
