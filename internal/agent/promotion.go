// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"sync"
)

// An agent rollback cannot compete for the writer while its own executor
// runs a promotion. Let submission signal that one execution directly.
type promotionKey struct{}
type promotionSignal struct {
	mu                sync.Mutex
	requested, sealed bool
}

func (s *promotionSignal) request() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sealed {
		s.requested = true
	}
}

func PromotionInterrupted(ctx context.Context) bool {
	s, _ := ctx.Value(promotionKey{}).(*promotionSignal)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requested
}

// DecidePromotion serializes the first journal commit with local submission.
// The host already holds the process-shared gate. Never call back into the
// queue or wait for another host lock from commit.
func DecidePromotion(ctx context.Context, commit func(bool) error) error {
	s, _ := ctx.Value(promotionKey{}).(*promotionSignal)
	if s == nil {
		return commit(false)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealed = true
	return commit(s.requested)
}
