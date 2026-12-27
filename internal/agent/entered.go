// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"slices"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/management"
)

// enteredKeys holds the certificates with their private keys that accepted jobs
// still need, by job. They are in no request, no job and no file. When the agent
// ends they are gone, and such a job then fails before it changes anything.
// Queue.mu guards them.
type enteredKeys map[string]*certificate.Input

// keep takes a copy, because the review it came from ends now.
func (k *enteredKeys) keep(job string, in *certificate.Input) {
	if in == nil {
		return
	}
	if *k == nil {
		*k = enteredKeys{}
	}
	(*k)[job] = copyEntered(in)
}

func copyEntered(in *certificate.Input) *certificate.Input {
	if in == nil {
		return nil
	}
	return &certificate.Input{Key: slices.Clone(in.Key), Certificate: slices.Clone(in.Certificate), Chain: slices.Clone(in.Chain)}
}

func (k enteredKeys) drop(job string) {
	if in := k[job]; in != nil {
		in.Clear()
		delete(k, job)
	}
}

// dropKeys forgets the keys of jobs that have ended, in whatever way. The
// dispatcher calls it all the time, so a cancelled job needs no code of its own.
// The caller holds q.mu.
func (q *Queue) dropKeys() {
	for id := range q.keys {
		if q.active != nil && q.active.ID == id {
			continue
		}
		var open bool
		err := q.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM requests WHERE id=? AND state IN "+activeStates+")", id).Scan(&open)
		if err == nil && !open {
			q.keys.drop(id)
		}
	}
}

// attachKey completes a loaded request in memory.
func (q *Queue) attachKey(r *Request) {
	if r.Operation == management.InstallCertificate && r.Selection != nil {
		r.Selection.Certificate = q.keys[r.ID]
	}
}
