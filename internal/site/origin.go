// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

// Origin is the approved URL and the exact address both the health check and
// Caddy must dial. A DNS change never silently retargets an active release.
type Origin struct{ URL, Address string }

func (o Origin) Digest(health string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(o.URL+"\n"+o.Address+"\n"+health)))
}
func OriginURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	invalid := errors.New("expected https://hostname or http://127.0.0.1:PORT (10000–19999), without a path")
	if err != nil || u.User != nil || u.Host == "" || raw != u.Scheme+"://"+u.Host {
		return nil, invalid
	}
	if u.Scheme == "http" {
		port, e := strconv.Atoi(u.Port())
		if e != nil || port < 10000 || port > 19999 || u.Host != "127.0.0.1:"+strconv.Itoa(port) {
			return nil, invalid
		}
	} else if domain, e := Domain(u.Host); u.Scheme != "https" || e != nil || domain != u.Host {
		return nil, invalid
	}
	return u, nil
}

var excluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("168.63.129.16/32"),
}

func (o Origin) Validate(domain string) error {
	u, err := OriginURL(o.URL)
	if err != nil {
		return err
	}
	invalid := errors.New("invalid proxy destination")
	if u.Scheme == "http" {
		if o.Address != u.Host {
			return invalid
		}
		return nil
	}
	addr, err := netip.ParseAddrPort(o.Address)
	ip := addr.Addr()
	if err != nil || domain == u.Host || addr.Port() != 443 || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || addr.String() != o.Address {
		return invalid
	}
	for _, prefix := range excluded {
		if prefix.Contains(ip) {
			return invalid
		}
	}
	return nil
}

func ResolveOrigin(ctx context.Context, domain, raw string) (Origin, error) {
	origins, err := ResolveOrigins(ctx, domain, raw)
	if err != nil {
		return Origin{}, err
	}
	return origins[0], nil
}

// ResolveOrigins validates the entire answer before a caller can select a pin.
func ResolveOrigins(ctx context.Context, domain, raw string) ([]Origin, error) {
	u, err := OriginURL(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "http" {
		o := Origin{raw, u.Host}
		return []Origin{o}, o.Validate(domain)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", u.Host+".")
	if err != nil || len(ips) == 0 {
		return nil, errors.New("upstream requires a public IPv4 address")
	}
	return validatedOrigins(domain, raw, ips)
}

func validatedOrigins(domain, raw string, ips []netip.Addr) ([]Origin, error) {
	result := make([]Origin, 0, len(ips))
	for _, ip := range ips {
		o := Origin{raw, netip.AddrPortFrom(ip.Unmap(), 443).String()}
		if err := o.Validate(domain); err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	return result, nil
}

func (o Origin) Probe(ctx context.Context, s Site) error {
	if err := o.Validate(s.Domain); err != nil {
		return err
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", o.Address)
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL+s.Health, nil)
	if err != nil {
		return err
	}
	s.markPreview(req)
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upstream check: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("upstream health returned HTTP %d", res.StatusCode)
	}
	return nil
}
