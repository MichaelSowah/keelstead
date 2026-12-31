// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
)

const coverageMember = "host/coverage-v1.json"

// Format 1 is frozen. Keep evolving application and inventory types out of
// both projections. The ciphertext and completion time are bound separately.
type CoverageV1 struct {
	Format, Schema                                     int
	Archive, Server, Inventory, Started, Snapshot, HBA string
	Targets                                            []TargetV1
}

type TargetV1 struct {
	Environment, Application, Domain, Kind, Type, Retirement, Archived string
	Uploads                                                            bool
	Static                                                             []string
	DatabaseID, Database, AppRole, MigrationRole, DatabaseSnapshot     string
	Major                                                              int
	DatabaseOID, AppOID, DDLOID                                        uint32
	HBABlock, Timer, Service, Members                                  string
	Incomplete                                                         bool
	// Only a site from files has these two. Without them a record keeps the
	// bytes that earlier versions wrote. Files is the digest of its active
	// version, Kept that of its kept folders with what each leaves out. What is
	// in a kept folder is part of Members.
	Files, Kept string `json:",omitempty"`
}

func coverageHash(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // Only fixed primitive fields and slices.
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (c CoverageV1) Digest() string    { return coverageHash(c) }
func (t TargetV1) Fingerprint() string { return coverageHash(t) }

func (c CoverageV1) matches(m *Manifest) bool {
	return c.Format == 1 && c.Schema == m.Schema && c.Archive == m.ID && c.Server == m.ServerID && ValidID(c.Inventory) && c.Started == m.Started.UTC().Format(time.RFC3339Nano)
}

// Reconstruct everything derived from captured members, including empty
// directories and exact file names. Build the index once for all targets.
func (c *CoverageV1) project(m *Manifest, entries []Entry) error {
	bad := errors.New("retirement coverage does not match archive")
	if !c.matches(m) {
		return bad
	}
	bySite := make(map[string][]Entry)
	index := make(map[string]Entry)
	for _, e := range entries {
		index[e.Name] = e
		if rest, ok := strings.CutPrefix(e.Name, "sites/"); ok {
			id, _, _ := strings.Cut(rest, "/")
			bySite[id] = append(bySite[id], e)
		}
	}
	c.Snapshot = index["host/inventory.db"].SHA256
	c.HBA = index["host/pg_hba.conf"].SHA256
	if c.Snapshot == "" || index["host/inventory.db"].Directory {
		return bad
	}
	i := 0
	seen := map[string]bool{}
	for _, e := range m.Environments {
		s := e.Site
		if seen[s.ID] {
			return bad
		}
		seen[s.ID] = true
		if !e.Retired {
			continue
		}
		if i >= len(c.Targets) {
			return bad
		}
		t := &c.Targets[i]
		if t.Environment != s.ID || i > 0 && c.Targets[i-1].Environment >= s.ID || !ValidID(t.Retirement) || t.Archived == "" || !ValidID(s.ApplicationID) {
			return bad
		}
		i++
		t.Application, t.Domain, t.Kind, t.Type, t.Uploads = s.ApplicationID, s.Domain, s.EnvironmentName, s.Type, s.Uploads
		prefix := "sites/" + s.ID + "/"
		members := bySite[s.ID]
		t.Members = memberDigest(prefix, members)
		if index[prefix+"records.json"].Size == 0 || s.Uploads != index[prefix+"uploads"].Directory {
			return bad
		}
		for j, d := range t.Static {
			if !s.Direct() || len(d) != 64 || strings.Trim(d, "0123456789abcdef") != "" || j > 0 && t.Static[j-1] >= d {
				return bad
			}
			if index[prefix+"static/"+d+"/manifest.json"].Size == 0 {
				t.Incomplete = true
			}
		}
		for _, r := range e.Revisions {
			if digest := s.Bundle(r.Release); digest != "" && !e.WithoutFiles(digest) {
				if _, ok := slices.BinarySearch(t.Static, digest); !ok {
					return bad
				}
			}
		}
		if e.Files != "" && index[filesFolder+e.Files].Size == 0 {
			return bad
		}
		t.Files, t.Kept = e.Files, keptDigest(e.Kept)
		if e.Named != nil {
			t.Incomplete = true
		}
		for _, f := range e.Kept {
			if !index[KeptMember(s.ID, f.Path)].Directory {
				return bad
			}
			if f.Count > 0 {
				t.Incomplete = true // It does not hold everything, see Named.
			}
		}
		if (t.Timer == "") != (t.Service == "") {
			return bad
		}
		t.DatabaseID, t.Database, t.AppRole, t.MigrationRole, t.Major = s.Database.ID, e.Database, e.AppRole, e.MigrationRole, e.PostgreSQLMajor
		if t.DatabaseID != "" {
			t.DatabaseSnapshot = e.DatabaseSnapshot.UTC().Format(time.RFC3339Nano)
			// This version of the record describes a first database only on
			// PostgreSQL. The list of the site has every one.
			if s.Database.MySQL() {
				t.DatabaseSnapshot = ""
				if t.Database+t.AppRole+t.MigrationRole+t.HBABlock != "" || t.Major != 0 || t.DatabaseOID != 0 || t.AppOID != 0 || t.DDLOID != 0 {
					return bad
				}
			} else if e.DatabaseSnapshot.IsZero() || t.Major != 16 || e.Database != s.Database.Physical() || e.AppRole != s.Database.Role(false) || e.MigrationRole != s.Database.Role(true) {
				return bad
			}
			for _, d := range s.Databases() {
				if index[prefix+DumpName(s, d)].Size == 0 {
					return bad
				}
			}
			// A dump binds the snapshot, but v1 has no subsequent write fence.
			// Conservatively withhold a local proof even with all OIDs present.
			t.Incomplete = true
		} else if t.DatabaseOID != 0 || t.AppOID != 0 || t.DDLOID != 0 || t.HBABlock != "" || t.DatabaseSnapshot != "" {
			return bad
		}
	}
	if i != len(c.Targets) {
		return bad
	}
	return nil
}

func (w *Writer) WriteCoverage(m *Manifest, lineage string, targets []TargetV1) error {
	if m.Schema < inventory.PurgeSchemaVersion || m.Scope != "host" {
		return errors.New("invalid coverage scope")
	}
	c := &CoverageV1{Format: 1, Schema: m.Schema, Archive: m.ID, Server: m.ServerID, Inventory: lineage, Started: m.Started.UTC().Format(time.RFC3339Nano), Targets: targets}
	if err := c.project(m, w.entries); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil || len(data) > maxManifest {
		return errors.New("invalid coverage size")
	}
	m.Coverage = c
	return w.Bytes(coverageMember, data)
}

func (m *Manifest) checkCoverage(data []byte) error {
	if m.Schema < inventory.PurgeSchemaVersion || m.Scope != "host" {
		if data != nil {
			return errors.New("unexpected retirement coverage")
		}
		return nil
	}
	var c CoverageV1
	if err := inspect.FewValues(data, maxValues); err != nil {
		return fmt.Errorf("malformed retirement coverage: %w", err)
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return errors.New("missing or malformed retirement coverage")
	}
	if err := c.project(m, m.Entries); err != nil {
		return err
	}
	canonical, err := json.Marshal(c)
	if err != nil || !bytes.Equal(data, canonical) {
		return errors.New("retirement coverage differs from backup manifest")
	}
	m.Coverage = &c
	return nil
}

func memberDigest(prefix string, members []Entry) string {
	slices.SortFunc(members, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	projection := make([][]any, 0, len(members))
	for _, f := range members {
		member := []any{strings.TrimPrefix(f.Name, prefix), f.Directory, f.UID, f.GID, f.Mode, f.Size, f.SHA256}
		if f.Holes {
			member = append(member, "holes")
		}
		projection = append(projection, member)
	}
	return coverageHash(projection)
}

// Reproduce the exact v1 records and node member hashes without staging
// files, encrypting a new archive or modifying the preview target.
func (t *TargetV1) CompareMembers(env Environment, records any, entries []Entry) error {
	s := env.Site
	prefix := "sites/" + s.ID + "/"
	appendJSON := func(name string, data []byte) {
		entries = append(entries, Entry{Name: prefix + name, Mode: 0600, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))})
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	appendJSON("records.json", raw)
	if s.Type == "node" {
		b, e := env.nodeRecord()
		if e != nil {
			return e
		}
		appendJSON("node.json", b)
	}
	t.Application, t.Domain, t.Kind, t.Type, t.Uploads = s.ApplicationID, s.Domain, s.EnvironmentName, s.Type, s.Uploads
	t.Files, t.Kept = env.Files, keptDigest(env.Kept)
	t.Members = memberDigest(prefix, entries)
	return nil
}

func keptDigest(kept []KeptFolder) string {
	if len(kept) == 0 {
		return ""
	}
	var list [][]any
	for _, f := range kept {
		list = append(list, []any{f.Path, append([]string{}, f.LeaveOut...)})
	}
	return coverageHash(list)
}
