// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

const catalogueEntries = 4096
const metadataLimit = 64 << 10
const catalogueBudget = 16 << 20

var errCatalogue = errors.New("incomplete backup catalogue")

func (m SiteManager) ManagementBackupCapacity(ctx context.Context) (out management.BackupCapacity, err error) {
	err = m.inventoryContext(ctx, false, func(_ *inventory.Store, _ inventory.Server) error {
		l := m.host
		root := l.backups()
		if e := private(root, true); os.IsNotExist(e) {
			root = l.data
		} else if e != nil {
			return e
		}
		data, e := backup.DiskCapacity(l.data)
		if e != nil {
			return e
		}
		dest, e := backup.DiskCapacity(root)
		if e != nil {
			return e
		}
		out = management.BackupCapacity{DataFree: data.Available, BackupFree: dest.Available, DataReserve: data.Reserve(), BackupReserve: dest.Reserve(), Shared: data.Device == dest.Device}
		if e = l.captureSpace(ctx); e != nil && !errors.Is(e, backup.ErrSpace) {
			return e
		}
		out.Ready = e == nil
		return ctx.Err()
	})
	return
}

type catalogueScope struct{ server, inventory, pin string }

func (m SiteManager) catalogueScope(ctx context.Context, id string) (v catalogueScope, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		if id != "" {
			s, e := db.ActiveEnvironment(ctx, id)
			if e != nil {
				return e
			}
			if s.ID != id || s.ServerID != h.ID {
				return site.ErrMissing
			}
		}
		v.server = h.ID
		inv, e := db.InventoryID()
		if e != nil {
			return e
		}
		v.inventory = inv
		_, v.pin, e = db.PendingPurge()
		return e
	})
	return
}

func catalogueDir(path string, limit int) ([]string, error) {
	if e := private(path, true); e != nil {
		if os.IsNotExist(e) {
			return nil, nil
		}
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(limit + 1)
	if len(names) > limit {
		return nil, errCatalogue
	}
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, e
	}
	return names, nil
}

type metadataBudget int

func (b *metadataBudget) read(path string) ([]byte, error) {
	if e := private(path, false); e != nil {
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, int64(min(metadataLimit, int(*b)))+1))
	if e != nil {
		return nil, e
	}
	if len(data) > metadataLimit || len(data) > int(*b) {
		return nil, errCatalogue
	}
	*b -= metadataBudget(len(data))
	return data, nil
}

func catalogueTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	// Fixed precision keeps lexical order across exact seconds.
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}
func validLocalReceipt(r Receipt, id, server string) bool {
	digest, e := hex.DecodeString(r.SHA256)
	return e == nil && len(digest) == 32 && r.ID == id && r.ServerID == server && r.Size > 0 && !r.Completed.IsZero() && (r.Scope == "host" || backup.ValidID(r.Scope))
}

// Read receipt metadata from a directory named by the local entry only.
// Never follow a path supplied by a receipt, history record or browser.
func (m SiteManager) catalogueArchive(id, server string, b *metadataBudget) (management.CatalogueRow, Receipt, error) {
	row := management.CatalogueRow{Kind: "archive", ID: id, State: "invalid", Scope: "unassigned"}
	var r Receipt
	dir := filepath.Join(m.host.backups(), id)
	if e := private(dir, true); e != nil {
		return row, r, nil
	}
	raw, e := b.read(filepath.Join(dir, "receipt.json"))
	if errors.Is(e, errCatalogue) {
		return row, r, e
	}
	if e != nil || json.Unmarshal(raw, &r) != nil || !validLocalReceipt(r, id, server) {
		return row, Receipt{}, nil
	}
	row.Scope, row.At, row.State = r.Scope, catalogueTime(r.Completed), "damaged"
	path := filepath.Join(dir, backup.Archive)
	if private(path, false) != nil {
		return row, r, nil
	}
	st, e := os.Lstat(path)
	if e != nil || st.Size() != r.Size {
		return row, r, nil
	}
	row.State, row.Bytes = "present", r.Size
	return row, r, nil
}

func catalogueDestination(path string, b *metadataBudget) (string, error) {
	raw, e := b.read(path)
	if os.IsNotExist(e) {
		return "missing", nil
	}
	if errors.Is(e, errCatalogue) {
		return "", e
	}
	if e != nil {
		return "invalid", nil
	}
	defer clear(raw)
	if _, e = backup.NewRemote(raw); e != nil {
		return "invalid", nil
	}
	return "configured", nil
}

func catalogueAttempt(a Attempt, archives map[string]*management.CatalogueRow) (management.CatalogueRow, error) {
	row := management.CatalogueRow{ID: a.ID, Kind: a.Kind, At: catalogueTime(a.Started), Finished: catalogueTime(a.Finished), State: a.State, Scope: "unassigned"}
	if backup.ValidID(a.RequestID) {
		row.Job = a.RequestID
	}
	switch a.State {
	case "failed", "cancelled", "partial", "complete", "unfinished", skippedState:
	default:
		return row, errCatalogue
	}
	if a.Started.IsZero() || a.State != "unfinished" && (a.Finished.IsZero() || a.Finished.Before(a.Started)) {
		return row, errCatalogue
	}
	switch a.Kind {
	case "offsite", "verify":
		if !backup.ValidID(a.Scope) || a.Archive != "" && a.Archive != a.Scope {
			return row, errCatalogue
		}
		row.Archive = a.Scope
		if slices.Contains(copyReasons, a.Reason) {
			row.Reason = a.Reason
		}
	case "scheduled", "manual", "promotion", "fallback":
		if a.Archive != "" && !backup.ValidID(a.Archive) {
			return row, errCatalogue
		}
		row.Archive = a.Archive
		if a.Scope == "host" || backup.ValidID(a.Scope) {
			row.Scope = a.Scope
		}
	default:
		return row, errCatalogue
	}
	if a.RetryOf != "" {
		if !backup.ValidID(a.RetryOf) {
			return row, errCatalogue
		}
		row.RetryOf = a.RetryOf
	}
	if arch := archives[row.Archive]; arch != nil && arch.Scope != "unassigned" {
		if row.Scope != "unassigned" && row.Scope != arch.Scope {
			return row, errCatalogue
		}
		row.Scope = arch.Scope
		if a.Kind == "verify" && (a.State == "complete" || a.State == "failed") && row.Finished > arch.CheckedAt {
			arch.CheckedAt, arch.Check = row.Finished, "failed"
			if a.State == "complete" {
				arch.Check = "passed"
			}
		}
		if a.Kind == "offsite" && a.State == "complete" && row.Finished > arch.SentAt {
			arch.SentAt = row.Finished
		}
	}
	return row, nil
}

func (m SiteManager) ManagementCatalogue(ctx context.Context, id string, keep int) ([]management.CatalogueRow, string, string, error) {
	if keep != 0 && (id != "" || keep < 2 || keep > 999) {
		return nil, "", "", errCatalogue
	}
	scope, e := m.catalogueScope(ctx, id)
	if e != nil {
		return nil, "", "", e
	}
	budget := metadataBudget(catalogueBudget)
	names, e := catalogueDir(m.host.backups(), catalogueEntries)
	if e != nil {
		return nil, "", "", e
	}
	archives := map[string]*management.CatalogueRow{}
	var sets []Receipt
	for _, name := range names {
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		if !backup.ValidID(name) {
			continue
		}
		row, r, e := m.catalogueArchive(name, scope.server, &budget)
		if e != nil {
			return nil, "", "", e
		}
		if _, e = os.Lstat(filepath.Join(m.host.backups(), name)); os.IsNotExist(e) {
			continue // Its schedule deleted it just now.
		}
		if keep != 0 && row.State != "present" {
			return nil, "", "", errCatalogue
		}
		archives[name] = &row
		sets = append(sets, r)
	}
	var rows []management.CatalogueRow
	var destination string
	if keep != 0 {
		sortReceipts(sets)
		for _, r := range removalCandidates(sets, keep, scope.pin) {
			if ctx.Err() != nil {
				return nil, "", "", ctx.Err()
			}
			files, e := catalogueDir(filepath.Join(m.host.backups(), r.ID), 2)
			if e != nil || len(files) != 2 {
				return nil, "", "", errCatalogue
			}
			rows = append(rows, *archives[r.ID])
		}
	} else {
		destination, e = catalogueDestination(filepath.Join(m.host.config, "offsite.json"), &budget)
		if e != nil {
			return nil, "", "", e
		}
		visible := func(scope string) bool {
			return id != "" && scope == id || id == "" && (scope == "host" || scope == "unassigned")
		}
		files, e := catalogueDir(m.host.attempts(), catalogueEntries)
		if e != nil {
			return nil, "", "", e
		}
		for _, name := range files {
			if ctx.Err() != nil {
				return nil, "", "", ctx.Err()
			}
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			data, e := budget.read(filepath.Join(m.host.attempts(), name))
			if os.IsNotExist(e) {
				continue // A schedule forgets its oldest runs.
			}
			if e != nil {
				return nil, "", "", e
			}
			var a Attempt
			if json.Unmarshal(data, &a) != nil || !backup.ValidID(a.ID) || a.ID+".json" != name {
				return nil, "", "", errCatalogue
			}
			if a.Kind == retentionKind {
				continue // The schedule itself shows it.
			}
			row, e := catalogueAttempt(a, archives)
			if e != nil {
				return nil, "", "", e
			}
			if id == "" && a.Scope == "host" {
				for _, name := range a.Skipped {
					if !backup.ValidID(strings.TrimPrefix(name, "retired/")) {
						if clean, e := site.Domain(name); e != nil || clean != name {
							return nil, "", "", errCatalogue
						}
					}
					rows = append(rows, management.CatalogueRow{ID: a.ID, Kind: "skipped", Scope: "host", State: "skipped", At: row.At, Job: row.Job, Skipped: name})
					if len(rows) > 3*catalogueEntries {
						return nil, "", "", errCatalogue
					}
				}
			}
			if visible(row.Scope) || id == "" && a.Kind == "fallback" {
				rows = append(rows, row)
			}
		}
		for _, row := range archives {
			if visible(row.Scope) {
				rows = append(rows, *row)
			}
		}
		slices.SortFunc(rows, func(a, b management.CatalogueRow) int {
			return cmp.Or(cmp.Compare(b.At, a.At), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
		})
	}
	now, e := m.catalogueScope(ctx, id)
	if e != nil {
		return nil, "", "", e
	}
	if now != scope {
		return nil, "", "", errCatalogue
	}
	return rows, scope.server + "/" + scope.inventory + "/" + scope.pin, destination, ctx.Err()
}
