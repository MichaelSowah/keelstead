// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/site"
)

type targetKey struct{}

func targets(ctx context.Context, domains ...string) context.Context {
	old, _ := ctx.Value(targetKey{}).([]string)
	all := slices.Clone(old)
	for _, d := range domains {
		if d != "" && !slices.Contains(all, d) {
			all = append(all, d)
		}
	}
	return context.WithValue(ctx, targetKey{}, all)
}

// The first ticket byte is reserved for cancellation. All access to the
// remaining bytes is serialized by the directory gate. If a writer dies
// during an update, its owner lock disappears before we read the record.
type ticketScope struct {
	Domains     []string
	IDs         []string
	Request     string
	OperationID string `json:",omitempty"`
	Safety      bool
	WorkRequest string `json:",omitempty"`
}

func readScope(path string, s *ticketScope) error {
	data, err := os.ReadFile(path)
	if err != nil || len(data) <= 1 {
		return err
	}
	return json.Unmarshal(data[1:], s)
}
func (a *admission) saveScope() error {
	b, err := json.Marshal(a.scope)
	if err != nil {
		return err
	}
	if _, err = a.owner.WriteAt(b, 1); err != nil {
		return err
	}
	return a.owner.Truncate(int64(len(b) + 1))
}
func (s ticketScope) overlap(other ticketScope) bool {
	for _, d := range other.Domains {
		if slices.Contains(s.Domains, d) {
			return true
		}
	}
	return false
}
func (t ticket) blocks(c caller, scope ticketScope) bool {
	return c == exclusive || c.backup() || t.scope.overlap(scope)
}

func gateLock(ctx context.Context, path string) (*os.File, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := tryLock(path)
		if f != nil || err != nil {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Millisecond):
		}
	}
}

func (l layout) reservations(ctx context.Context) (ticketScope, error) {
	dir := filepath.Join(l.data, ".admission")
	gate, err := gateLock(ctx, dir)
	if err != nil {
		return ticketScope{}, err
	}
	defer gate.Close()
	live, err := liveTickets(dir)
	if err != nil {
		return ticketScope{}, err
	}
	var result ticketScope
	for _, t := range live {
		if t.copying || t.working {
			result.Domains = append(result.Domains, t.scope.Domains...)
			result.IDs = append(result.IDs, t.scope.IDs...)
			if t.copying {
				result.Request = t.scope.Request
			} else {
				result.WorkRequest = t.scope.Request
			}
		}
	}
	return result, nil
}

// Hand off from the single host writer to the standalone slot while the
// complete set of environment reservations is visible under the same gate.
func (a *admission) detach(ctx context.Context, items []site.Site) error {
	return a.handoff(ctx, items, ".copy")
}
func (a *admission) handoff(ctx context.Context, items []site.Site, suffix string) error {
	gate, err := gateLock(ctx, filepath.Dir(a.path))
	if err != nil {
		return err
	}
	defer gate.Close()
	if suffix == ".work" {
		tickets, err := liveTickets(filepath.Dir(a.path))
		if err != nil {
			return err
		}
		for _, t := range tickets {
			if t.working {
				return errReserved
			}
		}
	}
	a.scope.Domains = nil
	for _, s := range items {
		a.scope.Domains = append(a.scope.Domains, s.Domain)
		a.scope.IDs = append(a.scope.IDs, s.ID)
	}
	if err = a.saveScope(); err != nil {
		return err
	}
	path := strings.TrimSuffix(a.path, ".active") + suffix
	if err = os.Rename(a.path, path); err != nil {
		return err
	}
	a.path = path
	if suffix == ".work" && len(a.scope.IDs) == 2 {
		if err = a.owner.Sync(); err != nil {
			return err
		}
		if err = gate.Sync(); err != nil {
			return err
		}
	}
	err = a.writer.Close()
	a.writer = nil
	return err
}

func (a *admission) releaseSite(ctx context.Context, id string) error {
	gate, err := gateLock(ctx, filepath.Dir(a.path))
	if err != nil {
		return err
	}
	defer gate.Close()
	// A signal and the release of its target have a single ordering.
	// A successful yield must keep the reservation through safe cleanup.
	var flag [1]byte
	if _, err := a.owner.ReadAt(flag[:], 0); err != nil {
		return err
	}
	if flag[0] == 1 {
		return errYield
	}
	i := slices.Index(a.scope.IDs, id)
	if i < 0 {
		return errors.New("capture reservation missing")
	}
	a.scope.Domains = slices.Delete(a.scope.Domains, i, i+1)
	a.scope.IDs = slices.Delete(a.scope.IDs, i, i+1)
	return a.saveScope()
}
func (s ticketScope) has(d string) bool { return slices.Contains(s.Domains, d) }

// The agent can skip ineligible jobs before assigning the next change
// executor. This is advisory only. Admission checks the live reservations.
func (m SiteManager) ReservedEnvironments() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	busy, _ := m.host.reservations(ctx)
	domains := make(map[string]string, len(busy.IDs))
	for i, id := range busy.IDs {
		domains[id] = id
		if i < len(busy.Domains) {
			domains[id] = busy.Domains[i]
		}
	}
	return domains
}
