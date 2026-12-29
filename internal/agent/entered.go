// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"slices"

	"github.com/keelstead/keelstead/internal/certificate"
	"github.com/keelstead/keelstead/internal/management"
)

// entered is a secret that somebody typed for one job: a certificate with its
// private key, or a token of GitHub or a Composer host.
type entered struct {
	certificate *certificate.Input
	secret      []byte
}

func (e entered) empty() bool { return e.certificate == nil && len(e.secret) == 0 }

func (e entered) copy() entered {
	if in := e.certificate; in != nil {
		e.certificate = &certificate.Input{Key: slices.Clone(in.Key), Certificate: slices.Clone(in.Certificate), Chain: slices.Clone(in.Chain)}
	}
	e.secret = slices.Clone(e.secret)
	return e
}

func (e entered) clear() {
	if e.certificate != nil {
		e.certificate.Clear()
	}
	clear(e.secret)
}

// enteredKeys holds the secrets that accepted jobs still need, by job. They are
// in no request, no job and no file. When the agent ends they are gone, and such
// a job then fails before it changes anything. Queue.mu guards them.
type enteredKeys map[string]entered

// keep takes a copy, because the review it came from ends now.
func (k *enteredKeys) keep(job string, in entered) {
	if in.empty() {
		return
	}
	if *k == nil {
		*k = enteredKeys{}
	}
	(*k)[job] = in.copy()
}

func (k enteredKeys) drop(job string) {
	k[job].clear()
	delete(k, job)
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
	if (r.Operation == management.InstallCertificate || management.EntersToken(r.Operation)) && r.Selection != nil {
		r.Selection.Certificate, r.Selection.Secret = q.keys[r.ID].certificate, q.keys[r.ID].secret
	}
}
