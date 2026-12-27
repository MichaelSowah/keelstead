// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import "context"

// lateHost knows the commands of a deployment, which go on when the agent
// stops. Such a job keeps its place in the queue until its command has ended.
type lateHost interface {
	StillRuns(Job) bool
	// WaitLate returns the result of the job, or false if the context ended.
	WaitLate(context.Context, Job) (Result, bool)
}

// leave keeps a claimed job for finishLate if its command still runs. Waiting
// here would keep the whole agent, and every rollback, from starting.
func (q *Queue) leave(j Job) bool {
	h, ok := q.host.(lateHost)
	if !ok || !h.StillRuns(j) {
		return false
	}
	q.late = append(q.late, j)
	return true
}

// finishLate ends the jobs of the last agent whose commands still ran. It
// replays nothing. The jobs that this agent cannot finish wait for the next.
func (q *Queue) finishLate(ctx context.Context) error {
	for _, j := range q.late {
		res, done := q.host.(lateHost).WaitLate(ctx, j)
		if !done {
			return nil
		}
		if err := q.store.finish(j.ID, res); err != nil {
			return err
		}
		q.notify()
	}
	<-ctx.Done()
	return nil
}
