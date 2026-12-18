// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/keelstead/keelstead/internal/site"
)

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
	for _, r := range env.Revisions {
		c := r.Release
		if !ValidID(c.ID) || !ValidID(c.ReleaseID) || s.Allows(c.Image) != nil ||
			c.Config < 0 || c.Config > s.Config || c.ImageID == "" || c.ContainerID == "" || c.Port == 0 ||
			!site.ValidNodeRuntime(c.Runtime) || (r.Mode != "local" && r.Mode != "public") {
			return nil, errors.New("invalid Node.js backup release")
		}
	}
	return json.Marshal(struct {
		ID        string
		Spec      site.Spec
		Revisions []Revision
	}{s.ID, s.Spec, env.Revisions})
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
