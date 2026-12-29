// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/backup"
	"github.com/keelstead/keelstead/internal/inspect"
	"github.com/keelstead/keelstead/internal/inventory"
)

type purgeLockKey struct{}
type PurgeApproval func(PurgeCheck) error

func (m SiteManager) ConfirmPurge(ctx context.Context, id, token string, approve PurgeApproval) (inventory.PurgeState, error) {
	return m.purger().confirm(ctx, id, token, approve)
}
func (x purgeRunner) point(label string) error {
	if x.checkpoint != nil {
		return x.checkpoint(label)
	}
	return nil
}

// Like an upgrade, never hold admission across the terminal exchange.
// The persisted intent and its audit sequence fence concurrent executors.
func (x purgeRunner) confirm(ctx context.Context, id, token string, approve PurgeApproval) (inventory.PurgeState, error) {
	ctx = inspect.AtOnce(ctx) // A removal never goes on beside another write.
	var zero inventory.PurgeState
	c, err := parsePurgeToken(token)
	if err != nil || approve == nil {
		return zero, errors.New("fresh confirmation and interactive terminal required")
	}
	prior, err := x.manager.PurgeStatus(ctx, id)
	if err != nil {
		return zero, err
	}
	if prior.Finished != "" {
		if prior.ID != c.operation {
			return zero, errors.New("different completed operation")
		}
		return prior, nil
	}
	before, err := x.preview(ctx, id, c)
	if err != nil {
		return zero, err
	}
	if !hmac.Equal([]byte(token), []byte(before.Token)) {
		return zero, errPurgeChanged
	}
	if err = approve(before.PurgeCheck); err != nil {
		return zero, err
	}
	// Only the digests and the archive identity are needed for revalidation.
	// Release the preview's per-entry actions before rebuilding the plan.
	before.actions, before.State.Steps = nil, nil
	ctx = context.WithValue(asCaller(ctx, exclusive), purgeLockKey{}, true)
	var plan purgePlan
	var files []string
	err = x.manager.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error {
		var e error
		plan, e = x.plan(ctx, db, id, c, &before.archiveFile, before.files)
		if e != nil {
			return e
		}
		if e = plan.sign(x.manager.host, c); e != nil {
			return e
		}
		if files, e = db.SiteTrees(ctx, id); e != nil {
			return e
		}
		if !hmac.Equal([]byte(token), []byte(plan.Token)) {
			return errPurgeChanged
		}
		return agent.WithSettledQueue(ctx, filepath.Join(x.manager.host.data, "queue.db"), func() error {
			if time.Now().Unix() >= c.expires {
				return errors.New("expired purge confirmation")
			}
			if err := purgeAdmission(x.manager.host.data, 1); err != nil {
				return err
			}
			return db.StartPurge(ctx, &plan.State, plan.planHash)
		})
	})
	if err != nil {
		return zero, err
	}
	if err = x.point("intent"); err != nil {
		return plan.State, err
	}
	for plan.State.Next < plan.State.Count {
		err = x.manager.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error {
			e := x.batch(ctx, db, &plan)
			if e != nil && plan.State.Next < plan.State.Count {
				return errors.Join(e, db.PurgeProgress(context.Background(), &plan.State, "blocked"))
			}
			return e
		})
		if err != nil {
			return plan.State, fmt.Errorf("purge interrupted, inspect keelstead site purge %s --status: %w", id, err)
		}
	}
	// The site is gone. What fails now is left to the hourly clean-up.
	if x.manager.forgetFiles(ctx, id, files) == nil {
		_ = x.manager.cleanVersions(ctx)
	}
	return x.manager.PurgeStatus(ctx, id)
}

func (x purgeRunner) batch(ctx context.Context, db *inventory.Store, p *purgePlan) error {
	s := &p.State
	retired, err := inventory.PreviewRetired(ctx, x.manager.host.database(), s.Target)
	if err != nil {
		return err
	}
	if retired.RetiredSite != p.Preview.RetiredSite || retired.ReplacementRouted != p.Preview.ReplacementRouted {
		return errPurgeChanged
	}
	if err = s.CheckBlockers(retired.Blockers); err != nil {
		return err
	}
	if err = x.guards(ctx, &p.Preview, s.ID); err != nil {
		return err
	}
	if !s.Waived {
		got, e := upgradeIdentity(filepath.Join(x.manager.host.backups(), s.Archive, backup.Archive))
		if e != nil || got != p.archiveFile {
			return errors.New("verified backup changed, repeat preview")
		}
	}
	if digest, e := db.PurgeDigest(ctx, s.Target); e != nil || digest != s.Steps[s.Count-1].Digest {
		return errPurgeChanged
	}
	// Each file action reopens its ancestors and checks the original object.
	// Yield both locks after 32 entries or one second, whichever comes first.
	started := time.Now()
	for n := 0; n < 32 && time.Since(started) < time.Second && len(p.actions) > 0; n++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		a := p.actions[0]
		if n > 0 && !a.file {
			break
		}
		if a.step.Kind == "inventory" {
			left, _, e := x.resources(ctx, &p.Preview, *s, db, nil, true)
			if e != nil {
				return e
			}
			if len(left) != 1 || left[0].step != a.step {
				return errPurgeChanged
			}
			// Drafts, output and access logs go first. After the last step nothing would come
			// back for them.
			if e = errors.Join(x.manager.host.forgetActivity(s.Target), x.manager.host.forgetAccessLogs(s.Target)); e != nil {
				return e
			}
		}
		if !s.Started {
			if err = db.PurgeProgress(ctx, s, "started"); err != nil {
				return err
			}
		} else {
			current, e := db.PurgeStatus(ctx, s.Target)
			if e != nil || current.ID != s.ID || current.Sequence != s.Sequence {
				return errPurgeChanged
			}
		}
		label := strings.TrimSpace(fmt.Sprintf("%d %s %s", s.Next, a.step.Kind, a.label))
		if err = x.point("before " + label); err != nil {
			return err
		}
		if a.run != nil {
			if err = a.run(ctx); errors.Is(err, errPurgeMore) {
				return x.point("partly " + label) // The next batch goes on.
			} else if err != nil {
				return err
			}
		}
		if a.run != nil {
			if err = x.point("after " + label); err != nil {
				return err
			}
		}
		if err = p.verify(ctx, db, a); err != nil {
			return err
		}
		if err = x.point("verified " + label); err != nil {
			return err
		}
		p.actions = p.actions[1:]
		if !a.file {
			break
		}
	}
	return nil
}

// An interrupted rename may already be observable on explicit resume.
// The first verification for each tree pins both holding directories.
func (p *purgePlan) verify(ctx context.Context, db *inventory.Store, a purgeAction) error {
	if !a.file && (a.step.Kind == "uploads" || a.step.Kind == "static") {
		for i, b := range p.actions {
			if b.step.Kind != a.step.Kind || b.bindHolding == nil {
				continue
			}
			if i == 0 {
				return errPurgeChanged
			}
			sealed, e := b.bindHolding()
			if e != nil {
				return e
			}
			if e = db.VerifyPurgeMove(ctx, &p.State, p.State.Next+i, sealed.step); e != nil {
				return e
			}
			p.actions[i] = sealed
			return nil
		}
	}
	return db.PurgeProgress(ctx, &p.State, "verified")
}

// AbandonPurge confirms the exact pending operation outside admission.
// The sequence and durable resource states are checked again under the writer.
func (m SiteManager) AbandonPurge(ctx context.Context, id string, approve func(inventory.PurgeState) error) error {
	p, err := m.PurgeStatus(ctx, id)
	if err != nil {
		return err
	}
	if p.ID == "" || p.Finished != "" || p.Next != 0 || p.Started || approve == nil {
		return errors.New("only a pending purge with no started or verified steps can be abandoned")
	}
	if err = approve(p); err != nil {
		return err
	}
	ctx = context.WithValue(asCaller(ctx, exclusive), purgeLockKey{}, true)
	return m.inventoryContext(ctx, true, func(db *inventory.Store, _ inventory.Server) error {
		return db.AbandonPurge(ctx, p, func() error {
			if err := abandonHolding(m.host.sites, p.Target, p.ID, 0700); err != nil {
				return err
			}
			return abandonHolding(m.host.publicRoot(), p.Target, p.ID, 0755)
		})
	})
}
