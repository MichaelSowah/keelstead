// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/site"
)

func (l *portLab) Networks(context.Context) ([]netip.Prefix, error) {
	return []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("192.168.96.0/20")}, nil
}

func TestCheckDestination(t *testing.T) {
	m, d := deploymentLab(t)
	_, err := m.Create(site.Spec{Domain: "shop.example.org", Type: "static", Health: "/"})
	must(t, err)
	l := &portLab{testDocker: d, ports: "32768 60999"}
	owner := "node"
	m.tools.reaches = ownPorts{
		addresses: func() ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.2")}, nil
		},
		listeners: func(port uint16) ([]string, error) {
			if port == 5999 {
				return nil, errors.New("cannot see")
			}
			return []string{owner}, nil
		},
	}
	check := func(url, address string) (err error) {
		t.Helper()
		must(t, m.withInventory(false, func(db *inventory.Store, _ inventory.Server) error {
			err = m.checkDestination(t.Context(), db, site.Origin{URL: url, Address: address})
			return nil
		}))
		return
	}
	// A public service needs no answer of Docker.
	if err := check("https://api.example.org", "93.184.216.35:443"); err != nil {
		t.Fatal(err)
	}
	if err := check("http://10.0.0.5:3000", "10.0.0.5:3000"); !errors.Is(err, agent.Refusal("unavailable")) {
		t.Fatal(err)
	}
	m.connect = func() (candidateEngine, error) { return l, nil }
	for url, address := range map[string]string{
		"http://10.0.0.5":               "10.0.0.5:80",
		"https://10.0.0.5:5432":         "10.0.0.5:5432", // Another server.
		"http://127.0.0.1:3000":         "127.0.0.1:3000",
		"http://localhost:15000":        "127.0.0.1:15000",
		"http://10.0.0.2:3000":          "10.0.0.2:3000",
		"https://app.example.org:9000":  "93.184.216.34:9000",
		"https://shop.example.org:9000": "93.184.216.35:9000",
	} {
		if err := check(url, address); err != nil {
			t.Error(url, err)
		}
	}
	for url, address := range map[string]string{
		"http://127.0.0.1:5432":         "127.0.0.1:5432",
		"http://10.0.0.2":               "10.0.0.2:80",
		"https://10.0.0.2:8443":         "10.0.0.2:8443",
		"https://api.example.org":       "93.184.216.34:443", // This server itself.
		"https://api.example.org:2222":  "93.184.216.34:2222",
		"https://shop.example.org":      "93.184.216.35:443", // A site of this server.
		"http://172.17.0.3:3000":        "172.17.0.3:3000",
		"http://nas.home.arpa:3000":     "192.168.100.4:3000",
		"http://169.254.169.254":        "169.254.169.254:80",
		"https://10.246.0.5":            "10.246.0.5:443",
		"http://metadata.example.org:8": "100.100.100.200:8",
	} {
		if err := check(url, address); err == nil {
			t.Error("accepted", url)
		} else if !errors.Is(err, site.OriginForbidden) {
			t.Error(url, err)
		}
	}
	if err := check("http://127.0.0.1:40000", "127.0.0.1:40000"); !errors.Is(err, site.OriginTemporary) {
		t.Fatal(err)
	}
	if err := check("http://127.0.0.1:5999", "127.0.0.1:5999"); !errors.Is(err, agent.Refusal("unavailable")) {
		t.Fatal(err)
	}
	for _, name := range []string{"sshd", "caddy", "postgres", "mysqld", "keelstead-api", "systemd", "dockerd"} {
		owner = name
		if err := check("http://127.0.0.1:3000", "127.0.0.1:3000"); !errors.Is(err, site.OriginForbidden) {
			t.Error(name, err)
		}
	}
	owner = "docker-proxy" // A container that the operator runs.
	if err := check("http://127.0.0.1:3000", "127.0.0.1:3000"); err != nil {
		t.Fatal(err)
	}
	l.conflictAt = l.calls + 1 // One of Keelstead's.
	if err := check("http://127.0.0.1:3000", "127.0.0.1:3000"); !errors.Is(err, site.OriginForbidden) {
		t.Fatal(err)
	}
}

func TestPortOwners(t *testing.T) {
	proc := t.TempDir()
	write := func(name, text string) {
		must(t, os.MkdirAll(filepath.Join(proc, filepath.Dir(name)), 0700))
		must(t, os.WriteFile(filepath.Join(proc, name), []byte(text), 0600))
	}
	const line = "   0: %s:%04X 00000000:0000 %s 00000000:00000000 00:00000000 00000000     0        0 %d 1 0 100 0 0 10 0\n"
	write("net/tcp", "  sl  local_address ...\n"+fmt.Sprintf(line, "0100007F", 3000, "0A", 11)+fmt.Sprintf(line, "0100007F", 4000, "01", 12)+fmt.Sprintf(line, "0100007F", 5000, "0A", 13))
	write("net/tcp6", fmt.Sprintf(line, "00000000000000000000000000000000", 22022, "0A", 14))
	for pid, v := range map[string][2]string{"10": {"node", "11"}, "11": {"node", "11"}, "20": {"sshd", "14"}, "30": {"curl", "12"}} {
		write(pid+"/comm", v[0]+"\n")
		must(t, os.MkdirAll(filepath.Join(proc, pid, "fd"), 0700))
		must(t, os.Symlink("socket:["+v[1]+"]", filepath.Join(proc, pid, "fd/3")))
	}
	for port, want := range map[uint16][]string{3000: {"node"}, 4000: nil, 22022: {"sshd"}, 9: nil} {
		if got, err := portOwners(proc, port); err != nil || !slices.Equal(got, want) {
			t.Error(port, got, err)
		}
	}
	if _, err := portOwners(proc, 5000); err == nil {
		t.Fatal("an unknown program")
	}
}
