// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/keelstead/keelstead/internal/site"
)

// Description is what an image says about itself. All of it comes from whoever
// made the image, so it only fills in a form. The checks before the first start
// look at the image itself.
type Description struct {
	// Ports are the TCP ports that it names.
	Ports []int
	// Folders are those it declares for data.
	Folders []string
	// Start is its own command as one line, to look at.
	Start string
	// Administrator says that it starts as root by itself.
	Administrator bool
}

const (
	maxManifest = 4 << 20
	maxConfig   = 1 << 20
	maxListed   = 16
	maxHops     = 4
)

var manifestTypes = strings.Join([]string{ocispec.MediaTypeImageIndex, ocispec.MediaTypeImageManifest,
	"application/vnd.docker.distribution.manifest.list.v2+json", "application/vnd.docker.distribution.manifest.v2+json"}, ", ")

// Describe reads the description of an image from its registry. Docker itself
// cannot do that without the whole image. Digest is what Lookup returned, and
// every byte that is read here belongs to it.
func (d *Docker) Describe(ctx context.Context, repository, digest string) (out Description, err error) {
	if site.Image(repository+"@"+digest) != nil {
		return out, ErrRegistry
	}
	login, _, err := d.login(ctx, repository)
	if err != nil {
		return out, err
	}
	r := newReader(repository, login)
	defer r.client.CloseIdleConnections()
	config, err := r.config(ctx, digest)
	if err != nil {
		return out, err
	}
	return config.describe()
}

// imageConfig is the part of an image that Describe reads.
type imageConfig struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Config       struct {
		User         string
		ExposedPorts map[string]struct{}
		Volumes      map[string]struct{}
		Entrypoint   []string
		Cmd          []string
	} `json:"config"`
}

var shownFolder = regexp.MustCompile(`^/[!-~]{1,199}$`)

func (c imageConfig) describe() (out Description, err error) {
	if c.OS != target.OS || c.Architecture != target.Architecture {
		return out, ErrImagePlatform
	}
	for name := range c.Config.ExposedPorts {
		number, protocol, _ := strings.Cut(name, "/")
		port, err := strconv.ParseUint(number, 10, 16)
		if err == nil && port != 0 && (protocol == "" || protocol == "tcp") {
			out.Ports = append(out.Ports, int(port))
		}
	}
	for name := range c.Config.Volumes {
		if shownFolder.MatchString(name) {
			out.Folders = append(out.Folders, strings.TrimSuffix(name, "/"))
		}
	}
	slices.Sort(out.Ports)
	slices.Sort(out.Folders)
	out.Ports, out.Folders = slices.Compact(out.Ports), slices.Compact(out.Folders)
	out.Ports, out.Folders = out.Ports[:min(len(out.Ports), maxListed)], out.Folders[:min(len(out.Folders), maxListed)]
	// A label is one line of visible text. What is longer is not worth showing.
	words := slices.Concat(c.Config.Entrypoint, c.Config.Cmd)
	if line := site.CommandLine(words); len(words) > 0 && len(line) <= site.MaxCommand && !strings.ContainsFunc(line, func(r rune) bool { return !strconv.IsPrint(r) }) {
		out.Start = line
	}
	user, _, _ := strings.Cut(c.Config.User, ":")
	number, err := strconv.ParseUint(user, 10, 32)
	out.Administrator = user == "" || user == "root" || err == nil && number == 0
	return out, nil
}

// registryReader reads small JSON files of one repository. It sends the login
// to the registry and to the token service that this registry names, and to
// nobody else.
type registryReader struct {
	client *http.Client
	base   url.URL
	path   string
	login  Login
	bearer string
	basic  bool
}

// registryDoor decides which addresses a registry can send us to.
type registryDoor struct {
	// open says that the registry itself has a private address. Only then can it
	// send us to another one.
	open, known atomic.Bool
}

// sharedNetwork is private for a provider and its customers.
var sharedNetwork = netip.MustParsePrefix("100.64.0.0/10")

func privateAddress(ip netip.Addr) bool { return ip.IsPrivate() || sharedNetwork.Contains(ip) }

// allow is asked before every connection. The first one can go to any address
// that DNS gives for the registry.
func (d *registryDoor) allow(ip netip.Addr) error {
	ip = ip.Unmap()
	if d.open.Load() || ip.IsGlobalUnicast() && (!d.known.Load() || !privateAddress(ip)) {
		return nil
	}
	return errors.New("a public registry names a private address")
}

// reached gets the address of a connection. The first says where the registry is.
func (d *registryDoor) reached(ip netip.Addr) {
	if d.known.CompareAndSwap(false, true) && privateAddress(ip.Unmap()) {
		d.open.Store(true)
	}
}

func newReader(repository string, l Login) *registryReader {
	host, path, _ := strings.Cut(repository, "/")
	if host == DockerHub || host == "index.docker.io" {
		host = "registry-1.docker.io"
	}
	door := &registryDoor{}
	r := &registryReader{path: path, login: l, base: url.URL{Scheme: "https", Host: host}}
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	// Docker does the same for a registry on this server.
	if ip, err := netip.ParseAddr(strings.Trim(name, "[]")); name == "localhost" || err == nil && ip.IsLoopback() {
		r.base.Scheme = "http"
		door.open.Store(true)
	}
	dial := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return door.allow(at.Addr())
	}}
	r.client = &http.Client{Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// No proxy from the environment, which could point elsewhere.
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := dial.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if at, ok := c.RemoteAddr().(*net.TCPAddr); ok {
				door.reached(at.AddrPort().Addr())
			}
			return c, nil
		}, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second, MaxResponseHeaderBytes: 64 << 10, MaxConnsPerHost: 1}}
	return r
}

func (r *registryReader) config(ctx context.Context, digest string) (c imageConfig, err error) {
	// An index names one manifest for each processor. There is none in another.
	for range 2 {
		raw, err := r.read(ctx, "manifests/"+digest, digest, maxManifest)
		if err != nil {
			return c, err
		}
		var m struct {
			Manifests []ocispec.Descriptor `json:"manifests"`
			Config    ocispec.Descriptor   `json:"config"`
		}
		if json.Unmarshal(raw, &m) != nil {
			return c, ErrRegistry
		}
		if len(m.Manifests) == 0 {
			if raw, err = r.read(ctx, "blobs/"+m.Config.Digest.String(), m.Config.Digest.String(), maxConfig); err != nil {
				return c, err
			}
			if json.Unmarshal(raw, &c) != nil {
				return c, ErrRegistry
			}
			return c, nil
		}
		i := slices.IndexFunc(m.Manifests, func(v ocispec.Descriptor) bool {
			return v.Platform != nil && v.Platform.OS == target.OS && v.Platform.Architecture == target.Architecture
		})
		if i < 0 {
			return c, ErrImagePlatform
		}
		digest = m.Manifests[i].Digest.String()
	}
	return c, ErrRegistry
}

// read returns a file whose digest is known before.
func (r *registryReader) read(ctx context.Context, name, digest string, limit int64) ([]byte, error) {
	if !imageID.MatchString(digest) {
		return nil, ErrRegistry
	}
	at := r.base
	at.Path = "/v2/" + r.path + "/" + name
	asked := false
	for range maxHops {
		res, err := r.get(ctx, at)
		if err != nil {
			return nil, ErrRegistry
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized && !asked && at.Host == r.base.Host:
			asked = true
			if err = r.authorize(ctx, res.Header.Get("WWW-Authenticate")); err != nil {
				return nil, err
			}
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return nil, r.login.denial()
		case res.StatusCode == http.StatusNotFound:
			return nil, ErrImageMissing
		case res.StatusCode >= 300 && res.StatusCode < 400:
			next, err := at.Parse(res.Header.Get("Location"))
			if err != nil || !r.allowed(next) {
				return nil, ErrRegistry
			}
			at = *next
		case res.StatusCode == http.StatusOK:
			sum := sha256.Sum256(raw)
			if err != nil || int64(len(raw)) > limit || digest != "sha256:"+hex.EncodeToString(sum[:]) {
				return nil, ErrRegistry
			}
			return raw, nil
		default:
			return nil, ErrRegistry
		}
	}
	return nil, ErrRegistry
}

// allowed keeps an answer from sending us to an address without encryption.
func (r *registryReader) allowed(at *url.URL) bool {
	return at.Host != "" && at.User == nil && (at.Scheme == "https" || at.Scheme == "http" && r.base.Scheme == "http")
}

func (r *registryReader) get(ctx context.Context, at url.URL) (*http.Response, error) {
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return nil, err
	}
	q.Header.Set("Accept", manifestTypes)
	// The storage of a registry is often elsewhere and has its own signature.
	if at.Host == r.base.Host && at.Scheme == r.base.Scheme {
		if r.bearer != "" {
			q.Header.Set("Authorization", "Bearer "+r.bearer)
		} else if r.basic {
			q.SetBasicAuth(r.login.Username, r.login.Token)
		}
	}
	return r.client.Do(q)
}

var challengePart = regexp.MustCompile(`([a-z]+)="([^"]*)"`)

// authorize does what the registry asked for: a token of its service, or the
// login itself.
func (r *registryReader) authorize(ctx context.Context, challenge string) error {
	kind, rest, _ := strings.Cut(challenge, " ")
	if strings.EqualFold(kind, "Basic") && r.login.ID != "" {
		r.basic = true
		return nil
	}
	if !strings.EqualFold(kind, "Bearer") {
		return r.login.denial()
	}
	parts := map[string]string{}
	for _, m := range challengePart.FindAllStringSubmatch(rest, 8) {
		parts[m[1]] = m[2]
	}
	at, err := url.Parse(parts["realm"])
	if err != nil || !r.allowed(at) {
		return ErrRegistry
	}
	query := at.Query()
	query.Set("service", parts["service"])
	query.Set("scope", "repository:"+r.path+":pull")
	at.RawQuery = query.Encode()
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return ErrRegistry
	}
	if r.login.ID != "" {
		q.SetBasicAuth(r.login.Username, r.login.Token)
	}
	res, err := r.client.Do(q)
	if err != nil {
		return ErrRegistry
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return r.login.denial()
	}
	var answer struct {
		Token  string `json:"token"`
		Access string `json:"access_token"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(raw, &answer) != nil {
		return ErrRegistry
	}
	if r.bearer = answer.Token; r.bearer == "" {
		r.bearer = answer.Access
	}
	if r.bearer == "" {
		return r.login.denial()
	}
	return nil
}
