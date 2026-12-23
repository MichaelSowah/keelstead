// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"encoding/json"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
)

const copyUploads = "stage-copy-uploads"

// UploadSource survives removal of the staging inventory. The action
// authenticates the destination, actor, server, inventory and job.
type UploadSource struct {
	Version            int
	Production         string
	ProductionRevision int64
	Baseline           string
	Signature          []byte
}

func (v UploadSource) seal(s *store, a actionRow) []byte {
	v.Signature = nil
	data, _ := json.Marshal(v)
	return s.mac("action/v2/upload-source", append(a.signature(s), data...))
}

func (b Binding) validSource(a actionRow, s *store, raw string) bool {
	v := b.Source
	if a.Operation != copyUploads {
		return v == nil
	}
	if v == nil || b.Pair != nil || b.StageID != "" || a.Actor == localActor ||
		v.Version != 1 || v.ProductionRevision < 1 || a.Revision != 0 ||
		!backup.ValidID(v.Production) || !backup.ValidID(v.Baseline) ||
		v.Production == b.Environment || v.Production == b.Server || b.Environment == b.Server ||
		!hmac.Equal(v.Signature, v.seal(s, a)) {
		return false
	}
	// SQLite reads the first matching JSON key, Go the last. Do not
	// accept an alternative spelling or a second copy of a signed field.
	encoded, err := json.Marshal(b)
	return err == nil && string(encoded) == raw
}

// The CLI reads history without starting the agent. Verify copy evidence
// inside the same read transaction before using its production UUID.
func verifyCopyHistory(ctx context.Context, q inspect.Reader, keyPath string) error {
	rows, e := q.QueryContext(ctx, actionJobs+" AND operation='stage-copy-uploads'")
	if e != nil {
		return e
	}
	defer rows.Close()
	var s store
	for rows.Next() {
		if s.key == nil {
			s.key, e = inspect.Read(keyPath, 32)
			if e != nil {
				return e
			}
			defer clear(s.key)
		}
		if _, e = verifiedRow(rows, &s); e != nil {
			return e
		}
	}
	return rows.Err()
}
