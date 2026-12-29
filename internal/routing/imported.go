// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/site"
)

// RenewByHand is how long before its end an imported certificate asks for
// attention. Nothing renews it.
const RenewByHand = 30 * 24 * time.Hour

// caddyGroup is the only group that may read the keys.
func caddyGroup() (int, error) {
	g, err := user.LookupGroup("caddy")
	if err != nil {
		return 0, errors.New("Caddy's group is missing")
	}
	return strconv.Atoi(g.Gid)
}

// importedDir is certificateDir, next to the startup file.
func (c Caddy) importedDir() string {
	return filepath.Join(filepath.Dir(c.path), "keelstead", filepath.Base(certificateDir))
}

func (c Caddy) groupID() (int, error) {
	if c.group != nil {
		return c.group()
	}
	return caddyGroup()
}

// certificateFolder creates the folder on the first import.
func (c Caddy) certificateFolder(gid int, create bool) error {
	return c.caddyFolder(c.importedDir(), gid, create)
}

// caddyFolder creates a folder that only root and Caddy can read. Afterwards it
// must be exactly as it was made, or somebody else could read a key.
func (c Caddy) caddyFolder(path string, gid int, create bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && create {
		if err = c.targetDir(filepath.Dir(path), true); err != nil {
			return err
		}
		tmp, err := os.MkdirTemp(filepath.Dir(c.path), ".keelstead-dir-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if err = os.Lchown(tmp, os.Geteuid(), gid); err != nil {
			return err
		}
		if err = os.Chmod(tmp, 0750); err != nil {
			return err
		}
		if err = os.Rename(tmp, path); err != nil {
			return err
		}
		return syncTargetDir(filepath.Dir(path))
	}
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0750 || int(st.Uid) != os.Geteuid() || int(st.Gid) != gid {
		return errors.New("unexpected owner or permissions of " + filepath.Base(path))
	}
	return nil
}

// WriteCertificate gives Caddy an imported certificate with its key. The name
// is new for every import, so no earlier file is ever changed.
func (c Caddy) WriteCertificate(id string, p *certificate.Pair) error {
	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		return errors.New("invalid certificate identity")
	}
	gid, err := c.groupID()
	if err != nil {
		return err
	}
	if err = c.certificateFolder(gid, true); err != nil {
		return err
	}
	chain, key := p.Files()
	if len(chain) == 0 || len(key) == 0 {
		return errors.New("a certificate needs its key")
	}
	for end, data := range map[string][]byte{".crt": chain, ".key": key} {
		if err = writeForCaddy(filepath.Join(c.importedDir(), id+end), data, gid); err != nil {
			return err
		}
	}
	return syncTargetDir(c.importedDir())
}

// RepairCertificate writes the files of a certificate in use again if they are
// missing or not what was imported. Good files stay as they are.
func (c Caddy) RepairCertificate(id string, p *certificate.Pair) error {
	if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
		return errors.New("invalid certificate identity")
	}
	gid, err := c.groupID()
	if err != nil {
		return err
	}
	if err = c.certificateFolder(gid, true); err != nil {
		return err
	}
	chain, key := p.Files()
	if len(chain) == 0 || len(key) == 0 {
		return errors.New("a certificate needs its key")
	}
	wrote := false
	for end, data := range map[string][]byte{".crt": chain, ".key": key} {
		path := filepath.Join(c.importedDir(), id+end)
		if sameForCaddy(path, data, gid) {
			continue
		}
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err = writeForCaddy(path, data, gid); err != nil {
			return err
		}
		wrote = true
	}
	if !wrote {
		return nil
	}
	return syncTargetDir(c.importedDir())
}

func sameForCaddy(path string, want []byte, gid int) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != 0640 || info.Size() != int64(len(want)) {
		return false
	}
	if st := info.Sys().(*syscall.Stat_t); int(st.Uid) != os.Geteuid() || int(st.Gid) != gid {
		return false
	}
	got, err := os.ReadFile(path)
	defer clear(got)
	return err == nil && bytes.Equal(got, want)
}

// writeForCaddy opens the file to the group only when it is complete.
func writeForCaddy(path string, data []byte, gid int) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".keelstead-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chown(os.Geteuid(), gid); err != nil {
		return err
	}
	if err = f.Chmod(0640); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Never over a file that is there. Link refuses that and Rename does not.
	return os.Link(f.Name(), path)
}

// SweepCertificates deletes the files of all certificates that nothing uses,
// and what a stopped import left behind.
func (c Caddy) SweepCertificates(used map[string]bool) error {
	gid, err := c.groupID()
	if err != nil && len(used) == 0 {
		return nil // Without Caddy's group nothing was ever imported.
	}
	if err != nil {
		return err
	}
	if err = c.certificateFolder(gid, false); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(c.importedDir())
	if err != nil {
		return err
	}
	removed := false
	for _, e := range entries {
		id, isChain := strings.CutSuffix(e.Name(), ".crt")
		if !isChain {
			id = strings.TrimSuffix(e.Name(), ".key")
		}
		if used[id] && id != e.Name() {
			continue
		}
		if err = os.Remove(filepath.Join(c.importedDir(), e.Name())); err != nil {
			return err
		}
		removed = true
	}
	if !removed {
		return nil
	}
	return syncTargetDir(c.importedDir())
}

// HasCertificate reports whether both files of a certificate are there.
func (c Caddy) HasCertificate(id string) bool {
	for _, end := range []string{".crt", ".key"} {
		if info, err := os.Lstat(filepath.Join(c.importedDir(), id+end)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// StoredCertificate reports whether Caddy's own storage holds a valid automatic
// certificate for a name, with its key. A handshake cannot tell that as long as
// an imported one is loaded. The key is never opened.
func (c Caddy) StoredCertificate(s site.Site, name string) bool {
	if clean, err := site.Domain(name); err != nil || clean != name {
		return false
	}
	// The authority of local certificates is in the same storage.
	storage := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(c.ca))))
	root, err := os.OpenRoot(filepath.Join(storage, "certificates"))
	if err != nil {
		return false
	}
	defer root.Close()
	issuers := []string{"local"}
	var roots *x509.CertPool // nil: the system's public roots
	if s.Mode == "local" {
		pem, err := os.ReadFile(c.ca)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return false
		}
	} else {
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			return false
		}
		issuers = nil
		for _, e := range entries {
			if e.Name() != "local" {
				issuers = append(issuers, e.Name())
			}
		}
	}
	return slices.ContainsFunc(issuers, func(issuer string) bool {
		at := filepath.Join(issuer, name, name)
		if info, err := root.Lstat(at + ".key"); err != nil || !info.Mode().IsRegular() {
			return false
		}
		chain := storedChain(root, at+".crt")
		if len(chain) == 0 {
			return false
		}
		now := time.Now()
		got := describe(chain, name, roots, now)
		// Caddy renews in the last third. An older certificate that is due does
		// not show that a new one can still be fetched, so wait for that one.
		life := chain[0].NotAfter.Sub(chain[0].NotBefore)
		return got.Status != "invalid" && got.NotAfter.Sub(now) > life/3
	})
}

func storedChain(root *os.Root, path string) (chain []*x509.Certificate) {
	if info, err := root.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	data, err := root.ReadFile(path)
	if err != nil {
		return nil
	}
	for {
		var b *pem.Block
		if b, data = pem.Decode(data); b == nil {
			return chain
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if b.Type != "CERTIFICATE" || err != nil {
			return nil
		}
		chain = append(chain, c)
	}
}

// NameCertificate is what local Caddy presents for one name of a site. Next to
// the statuses of Certificate it can be "waiting", when an automatic one has
// not arrived, or "renew_by_hand" for an imported one near its end.
func (c Caddy) NameCertificate(ctx context.Context, s site.Site, name string) Certificate {
	unknown := Certificate{Status: "unknown"}
	var roots *x509.CertPool // nil: the system's public roots
	if s.Mode == "local" {
		pem, err := os.ReadFile(c.ca)
		roots = x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return unknown
		}
	}
	// Verification happens below, so an invalid chain can still be described.
	dialer := tls.Dialer{Config: &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}}
	conn, err := dialer.DialContext(ctx, "tcp", c.listener(s))
	if err != nil {
		// Caddy ends the handshake with an alert while it has no certificate.
		var remote *net.OpError
		if errors.As(err, &remote) && remote.Op == "remote error" {
			return Certificate{Status: "waiting"}
		}
		return unknown
	}
	defer conn.Close()
	chain := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return unknown
	}
	if imported, ok := s.Route.Certificate(name); ok {
		return describeImported(chain[0], imported, time.Now())
	}
	return describe(chain, name, roots, time.Now())
}

// describeImported does not ask who signed the certificate. The operator
// accepted that when it came in.
func describeImported(leaf *x509.Certificate, want site.Certificate, now time.Time) Certificate {
	out := Certificate{Status: "issued", Issuer: "other", NotAfter: leaf.NotAfter, Fingerprint: fingerprint(leaf)}
	switch {
	case out.Fingerprint != want.Fingerprint, now.Before(leaf.NotBefore), now.After(leaf.NotAfter):
		out.Status = "invalid"
	case leaf.NotAfter.Sub(now) <= RenewByHand:
		out.Status = "renew_by_hand"
	}
	return out
}

func fingerprint(c *x509.Certificate) string { return fmt.Sprintf("%x", sha256.Sum256(c.Raw)) }

// ReservedCovers reports whether a certificate would answer for the dashboard
// or for a private preview. Those have names of their own on this server.
func ReservedCovers(covers []string) bool {
	return slices.ContainsFunc(covers, func(name string) bool {
		name = strings.TrimSuffix(strings.ToLower(name), ".")
		return name == "localhost" || strings.HasSuffix(name, ".localhost")
	})
}
