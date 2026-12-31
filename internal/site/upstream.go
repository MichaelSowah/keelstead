// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// OriginError says why a site cannot forward to an address.
type OriginError string

const (
	OriginInvalid     OriginError = "upstream_invalid"
	OriginInsecure    OriginError = "upstream_insecure"
	OriginForbidden   OriginError = "upstream_forbidden"
	OriginCertificate OriginError = "upstream_certificate"
	OriginIPv6        OriginError = "upstream_ipv6"
	OriginUnknown     OriginError = "upstream_unknown"
	OriginDNS         OriginError = "dns_unavailable"
	OriginMixed       OriginError = "upstream_mixed"
	OriginUnreachable OriginError = "upstream_unreachable"
	OriginStatus      OriginError = "upstream_status"
	OriginChanged     OriginError = "upstream_changed"
	OriginTemporary   OriginError = "upstream_port"
	OriginFollow      OriginError = "upstream_follow"
	OriginAddress     OriginError = "upstream_address"
	OriginStaging     OriginError = "upstream_shared"
	OriginUnsteady    OriginError = "upstream_unsteady"
	OriginNetwork     OriginError = "upstream_network"
	// OriginUpgrade is for everything that an older inventory cannot hold.
	OriginUpgrade OriginError = "proxy_upgrade"
)

var originTexts = map[OriginError]string{
	OriginInvalid:     "expected https://hostname, or http:// or https:// with a private address or 127.0.0.1 and a port, without a path",
	OriginInsecure:    "HTTP is not encrypted; use HTTPS, or a private address",
	OriginForbidden:   "this address belongs to Keelstead, to another site or to a reserved network",
	OriginCertificate: "the certificate of this service does not fit its name",
	OriginIPv6:        "this service has only an IPv6 address, which is not supported yet",
	OriginUnknown:     "no address was found for this name",
	OriginDNS:         "DNS did not answer; try again",
	OriginMixed:       "this name has public and private addresses at the same time",
	OriginUnreachable: "the service does not answer at this address",
	OriginStatus:      "the health path of the service did not answer 200",
	OriginChanged:     "the approved address of this service changed; approve the new one",
	OriginTemporary:   "this server gives this port to other programs by itself; let the service use one below that range",
	OriginFollow:      "only a public HTTPS name can be followed",
	OriginAddress:     "DNS does not give this address for the upstream",
	OriginStaging:     "staging requires a dedicated test upstream with a separate URL and pinned address",
	OriginUnsteady:    "DNS keeps giving other addresses, so the address in use stays for now",
	OriginNetwork:     "this name moved from the internet to a private network or back; approve the destination again if that is right",
	OriginUpgrade:     "these settings of a reverse proxy need inventory schema 39",
}

func (e OriginError) Error() string {
	if text := originTexts[e]; text != "" {
		return text
	}
	return string(e)
}

// StatusError is an answer of the health path other than 200.
type StatusError struct {
	Status int
	Path   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("the service answered %d at %s; choose a health path that answers 200", e.Status, e.Path)
}

func (e *StatusError) Is(target error) bool { return target == OriginStatus }

// Which name a version of a proxy sends to its service. An empty one is a
// version from before inventory 39: it sends the name of the service, and its
// digest and its files have the old form.
const (
	SendsUpstream = "upstream"
	SendsVisitor  = "visitor"
)

// Forwards gives a version its destination, and the digest that names all of it.
func (c Candidate) Forwards(o Origin, health string) Candidate {
	c.Origin = o
	c.Digest = c.ForwardDigest(health)
	return c
}

// ForwardDigest covers everything that decides where requests go, and as whom.
func (c Candidate) ForwardDigest(health string) string {
	if c.Host == "" {
		return c.Origin.Digest(health)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(c.Origin.URL+"\n"+c.Origin.Address+"\n"+health+"\nhost "+c.Host)))
}

// ValidForward checks a version of a proxy. The old form has only the
// destinations that existed then.
func (s Spec) ValidForward(c Candidate, health string) error {
	switch c.Host {
	case "":
		if !c.Origin.Plain() {
			return OriginInvalid
		}
	case SendsUpstream, SendsVisitor:
	default:
		return OriginInvalid
	}
	if err := c.Origin.Validate(s.Domain); err != nil {
		return err
	}
	if c.Digest != c.ForwardDigest(health) {
		return errors.New("invalid proxy artifact")
	}
	return nil
}

// HasForwards reports whether the route reads the choices of each version of a
// proxy, see Candidate.Host.
func (s Site) HasForwards() bool { return s.Forwarded || s.Active.Host != "" }

// UsualHost is what a new proxy sends if nobody chose: a service on this server
// is part of the site and wants its name, any other one has its own.
func (o Origin) UsualHost() string {
	if o.Local() {
		return SendsVisitor
	}
	return SendsUpstream
}

// Plain is a destination that every version since v0.3 can have.
func (o Origin) Plain() bool {
	u, err := OriginURL(o.URL)
	if err != nil {
		return false
	}
	port, _ := strconv.Atoi(u.Port())
	if u.Scheme == "http" {
		return u.Hostname() == "127.0.0.1" && port >= 10000 && port <= 19999
	}
	ip := o.addr()
	return u.Port() == "" && addressKind(ip) == publicAddress
}

// Local is a service on this server, and Private one in a private network.
func (o Origin) Local() bool   { return addressKind(o.addr()) == localAddress }
func (o Origin) Private() bool { return addressKind(o.addr()) == privateAddress }

// CanFollow is true for a public HTTPS name. Its certificate proves who answers
// at a new address, and nothing proves that in a private network.
func (o Origin) CanFollow() bool {
	return strings.HasPrefix(o.URL, "https://") && addressKind(o.addr()) == publicAddress
}

// SameNetwork is false if a name moved from the internet to a private network or
// back. Nobody approved that, so nothing connects to it by itself.
func (o Origin) SameNetwork(to Origin) bool { return addressKind(o.addr()) == addressKind(to.addr()) }

// Name is the name that a certificate has to fit, and Port where the service
// listens.
func (o Origin) Name() string {
	u, err := OriginURL(o.URL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
func (o Origin) Port() uint16 { return o.pin().Port() }

func (o Origin) pin() netip.AddrPort {
	p, _ := netip.ParseAddrPort(o.Address)
	return p
}
func (o Origin) addr() netip.Addr { return o.pin().Addr() }

// CleanOrigin turns what a person typed into the one form that is saved. It
// changes nothing that could mean another address.
func CleanOrigin(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	for _, end := range [][2]string{{"https://", ":443"}, {"http://", ":80"}} {
		if strings.HasPrefix(raw, end[0]) {
			raw = strings.TrimSuffix(raw, end[1])
		}
	}
	return raw
}

func defaultPort(scheme string) uint16 {
	if scheme == "http" {
		return 80
	}
	return 443
}

// OriginURL reads an address in the form that CleanOrigin gives. A name can
// still lead to a forbidden address. See Origin.Validate.
func OriginURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Host == "" || raw != u.Scheme+"://"+u.Host {
		return nil, OriginInvalid
	}
	if strings.HasPrefix(u.Host, "[") {
		return nil, OriginIPv6
	}
	host, port := u.Hostname(), u.Port()
	number := defaultPort(u.Scheme)
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != port || uint16(n) == number {
			return nil, OriginInvalid
		}
		number = uint16(n)
	} else if u.Host != host {
		return nil, OriginInvalid
	}
	if host == "localhost" {
		host = loopbackAddress.String()
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		switch addressKind(ip) {
		case publicAddress:
			if u.Scheme == "http" {
				return nil, OriginInsecure
			}
			return nil, OriginInvalid // Its certificate needs a name.
		case forbiddenAddress:
			return nil, OriginForbidden
		case localAddress:
			if ReservedPort(number) {
				return nil, OriginForbidden
			}
		}
		return u, nil
	}
	if name, err := Domain(host); err != nil || name != host || numeric(host) {
		return nil, OriginInvalid
	}
	// Every name below localhost means this server, whatever DNS says.
	if strings.HasSuffix(host, ".localhost") {
		return nil, OriginForbidden
	}
	return u, nil
}

// numeric finds a name that some programs read as an address: 127.0.0.0x1.
func numeric(host string) bool {
	last := host[strings.LastIndex(host, ".")+1:]
	hex, found := strings.CutPrefix(last, "0x")
	return found && strings.Trim(hex, "0123456789abcdef") == ""
}

// ReservedPort lists the ports of this server that no site may forward to, also
// if nothing listens there now: SSH and SFTP, the web server and its private
// listeners, databases and Docker. The server adds the ones it uses itself.
func ReservedPort(port uint16) bool {
	switch port {
	case 22, 80, 443, 2019, 2222, 2375, 2376, 3306, 5432, 6379, 8080, 8443, 9443, 27017, 33060:
		return true
	}
	return false
}

type kind int

const (
	forbiddenAddress kind = iota
	publicAddress
	privateAddress // Also the shared range of providers and VPNs, 100.64.0.0/10.
	localAddress
)

var (
	loopbackAddress = netip.MustParseAddr("127.0.0.1")
	sharedNetwork   = netip.MustParsePrefix("100.64.0.0/10")
	embeddedIPv4    = netip.MustParsePrefix("64:ff9b::/96")
	globalIPv6      = netip.MustParsePrefix("2000::/3")
	privateIPv6     = netip.MustParsePrefix("fc00::/7")
)

// excluded are addresses that no operator can approve: reserved, documentation
// and benchmarking ranges, the servers of cloud providers that hand out
// passwords of a machine, and the networks of the containers of the sites.
var excluded = prefixes("0.0.0.0/8", "100.100.100.200/32", "168.63.129.16/32", "192.0.0.0/24", "192.0.2.0/24",
	"192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "10.246.0.0/16",
	"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "fd00:ec2::/32")

func prefixes(list ...string) (out []netip.Prefix) {
	for _, v := range list {
		out = append(out, netip.MustParsePrefix(v))
	}
	return
}

// addressKind sorts one address. Everything that is not known to be allowed is
// forbidden. IPv6 only counts as an answer of DNS: nothing connects to it.
func addressKind(ip netip.Addr) kind {
	ip = ip.Unmap()
	if ip == loopbackAddress {
		return localAddress
	}
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || slices.ContainsFunc(excluded, func(p netip.Prefix) bool { return p.Contains(ip) }) {
		return forbiddenAddress
	}
	if ip.Is4() {
		if ip.IsPrivate() || sharedNetwork.Contains(ip) {
			return privateAddress
		}
		return publicAddress
	}
	switch {
	case embeddedIPv4.Contains(ip):
		b := ip.As16()
		if addressKind(netip.AddrFrom4([4]byte(b[12:]))) == publicAddress {
			return publicAddress
		}
	case privateIPv6.Contains(ip):
		return privateAddress
	case globalIPv6.Contains(ip):
		return publicAddress
	}
	return forbiddenAddress
}

// Validate checks an address that was resolved before, without asking DNS.
func (o Origin) Validate(domain string) error {
	u, err := OriginURL(o.URL)
	if err != nil {
		return err
	}
	pin, err := netip.ParseAddrPort(o.Address)
	if err != nil || !pin.Addr().Is4() || pin.String() != o.Address {
		return OriginInvalid
	}
	port := defaultPort(u.Scheme)
	if u.Port() != "" {
		n, _ := strconv.ParseUint(u.Port(), 10, 16)
		port = uint16(n)
	}
	if pin.Port() != port || u.Hostname() == domain {
		return OriginInvalid
	}
	host := u.Hostname()
	if host == "localhost" {
		host = loopbackAddress.String()
	}
	if literal, err := netip.ParseAddr(host); err == nil {
		if literal != pin.Addr() {
			return OriginInvalid
		}
		return nil // OriginURL knows the rules on it.
	}
	switch addressKind(pin.Addr()) {
	case publicAddress:
		if u.Scheme == "http" {
			return OriginInsecure
		}
		return nil
	case privateAddress:
		return nil
	}
	// Also a name that leads to this server: only its address says so clearly.
	return OriginForbidden
}

// Lookup returns every address of a name. Nil asks the DNS of this server.
type Lookup func(ctx context.Context, name string) ([]netip.Addr, error)

func askDNS(ctx context.Context, name string) ([]netip.Addr, error) {
	// The final dot keeps the search domains of this server out of it.
	return net.DefaultResolver.LookupNetIP(ctx, "ip", name+".")
}

// Resolve returns the destinations that an address stands for now. One answer of
// DNS that breaks a rule refuses all of them.
func (find Lookup) Resolve(ctx context.Context, domain, raw string) ([]Origin, error) {
	u, err := OriginURL(raw)
	if err != nil {
		return nil, err
	}
	port := defaultPort(u.Scheme)
	if u.Port() != "" {
		n, _ := strconv.ParseUint(u.Port(), 10, 16)
		port = uint16(n)
	}
	host := u.Hostname()
	if host == "localhost" {
		host = loopbackAddress.String()
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		o := Origin{raw, netip.AddrPortFrom(ip, port).String()}
		return []Origin{o}, o.Validate(domain)
	}
	if find == nil {
		find = askDNS
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	ips, err := find(ctx, host)
	var missing *net.DNSError
	if errors.As(err, &missing) && missing.IsNotFound || err == nil && len(ips) == 0 {
		return nil, OriginUnknown
	}
	if err != nil {
		return nil, errors.Join(OriginDNS, err)
	}
	return validatedOrigins(domain, raw, port, ips)
}

func validatedOrigins(domain, raw string, port uint16, ips []netip.Addr) ([]Origin, error) {
	var out []Origin
	kinds := map[kind]bool{}
	for _, ip := range ips {
		k := addressKind(ip)
		if k != publicAddress && k != privateAddress {
			return nil, OriginForbidden
		}
		kinds[k] = true
		if ip = ip.Unmap(); !ip.Is4() {
			continue
		}
		o := Origin{raw, netip.AddrPortFrom(ip, port).String()}
		if err := o.Validate(domain); err != nil {
			return nil, err
		}
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	if len(kinds) > 1 {
		return nil, OriginMixed
	}
	if len(out) == 0 {
		return nil, OriginIPv6
	}
	return out, nil
}
