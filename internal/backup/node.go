// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/keelstead/keelstead/internal/site"
)

// Archive format 1 fixes the names, order and encoding of every node.json
// field. Never embed evolving site or inventory types here. New formats
// must retain this projection for verifying older archives.
type nodeRecordV1 struct {
	ID   string
	Spec struct {
		Domain, Type string
		Port         int
		Health       string
		SPA          bool
	}
	Revisions []nodeRevisionV1
}

// Format 2 adds the folder of each release. Write it only for a site with a
// saved folder, so every other archive keeps its format 1 bytes.
type nodeRecordV2 struct {
	Version   int
	ID        string
	Spec      any
	Revisions []nodeRevisionV2
}

type nodeRevisionV2 struct {
	nodeRevisionV1
	Folder string
}

// Format 3 adds the port, health path and limits of each release and the
// grace period of the site. Write it only for a site that has one of them.
type nodeRecordV3 struct {
	Version      int
	ID           string
	Spec         any
	GraceSeconds int
	Revisions    []nodeRevisionV3
}

type nodeRevisionV3 struct {
	nodeRevisionV2
	Serving nodeServingV3
}

type nodeServingV3 struct {
	Port         int
	Health       string
	MemoryMiB    int64
	GraceSeconds int
}

type nodeRevisionV1 struct {
	Number  int64
	Mode    string
	Release struct {
		Digest, IndexHash                                         string
		Origin                                                    struct{ URL, Address string }
		Config                                                    int64
		Runtime                                                   string
		ID, Image, Step, Failure, ContainerID, ReleaseID, ImageID string
		Port                                                      uint16
	}
}

// Site archives have no inventory.db. Bind the manifest to an independent
// member from the captured inventory, including the ordered runtime history.
// Whole-host restores also compare the manifest with SQLite before rebind.
func (env Environment) nodeRecord() ([]byte, error) {
	s := env.Site
	if s.Revision != int64(len(env.Revisions)) {
		return nil, errors.New("incomplete Node.js release history")
	}
	var active site.Candidate
	var mode string
	if s.Revision > 0 {
		last := env.Revisions[len(env.Revisions)-1]
		active, mode = last.Release, last.Mode
	}
	if s.Active != active || s.Mode != mode {
		return nil, errors.New("Node.js active deployment mismatch")
	}
	record := nodeRecordV1{ID: s.ID}
	record.Spec.Domain, record.Spec.Type = s.Domain, s.Type
	record.Spec.Port, record.Spec.Health, record.Spec.SPA = s.Port, s.Health, s.SPA
	// Preserve the original distinction between null and [].
	if env.Revisions != nil {
		record.Revisions = make([]nodeRevisionV1, len(env.Revisions))
	}
	for i, r := range env.Revisions {
		c := r.Release
		if !ValidID(c.ID) || !ValidID(c.ReleaseID) || s.Allows(c.Image) != nil ||
			c.Config < 0 || c.Config > s.Config || c.ImageID == "" || c.ContainerID == "" || c.Port == 0 ||
			!site.ValidNodeRuntime(c.Runtime) || (r.Mode != "local" && r.Mode != "public") {
			return nil, errors.New("invalid Node.js backup release")
		}
		dst := &record.Revisions[i]
		dst.Number, dst.Mode = r.Number, r.Mode
		out := &dst.Release
		out.Digest, out.IndexHash = c.Digest, c.IndexHash
		out.Origin.URL, out.Origin.Address = c.Origin.URL, c.Origin.Address
		out.Config, out.Runtime = c.Config, c.Runtime
		out.ID, out.Image, out.Step, out.Failure = c.ID, c.Image, c.Step, c.Failure
		out.ContainerID, out.ReleaseID, out.ImageID, out.Port = c.ContainerID, c.ReleaseID, c.ImageID, c.Port
	}
	served := s.GraceSeconds != 0 || slices.ContainsFunc(env.Revisions, func(r Revision) bool { return r.Release.Serving != (site.Serving{}) })
	if !served && !slices.ContainsFunc(env.Revisions, func(r Revision) bool { return r.Release.Folder != "" }) {
		return json.Marshal(record)
	}
	next := nodeRecordV2{Version: 2, ID: record.ID, Spec: record.Spec}
	for i, r := range env.Revisions {
		if r.Release.Folder != "" && site.ValidFolder(r.Release.Folder) != nil {
			return nil, errors.New("invalid Node.js release folder")
		}
		next.Revisions = append(next.Revisions, nodeRevisionV2{record.Revisions[i], r.Release.Folder})
	}
	if !served {
		return json.Marshal(next)
	}
	// A site is always where its active release is.
	if at := s.As(active); at.Port != s.Port || at.Health != s.Health {
		return nil, errors.New("Node.js active deployment mismatch")
	}
	last := nodeRecordV3{Version: 3, ID: next.ID, Spec: next.Spec, GraceSeconds: s.GraceSeconds}
	for i, r := range env.Revisions {
		v := r.Release.Serving
		if s.As(r.Release).Validate() != nil {
			return nil, errors.New("invalid port or health path of a Node.js release")
		}
		last.Revisions = append(last.Revisions, nodeRevisionV3{next.Revisions[i], nodeServingV3{v.Port, v.Health, v.MemoryMiB, v.GraceSeconds}})
	}
	return json.Marshal(last)
}

func (w *Writer) NodeRecord(env Environment) error {
	raw, err := env.nodeRecord()
	if err != nil {
		return err
	}
	return w.Bytes("sites/"+env.Site.ID+"/node.json", raw)
}

func (env Environment) checkNode(digest string) error {
	raw, err := env.nodeRecord()
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
		return errors.New("Node.js inventory record differs from backup manifest")
	}
	return nil
}
