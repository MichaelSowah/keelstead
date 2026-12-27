import { reactive } from 'vue'
import { nextRuns, schedules } from '../dashboard/cron.js'
import { line } from '../dashboard/commands.js'
import { inspect } from './commands.js'
import { pending } from './pending.js'
const start = (offset) =>
  new Date(Date.now() - offset * 86400000).toISOString().slice(0, 19).replace('T', ' ')
function finish(a, j, state) {
  j.running = false
  const ok = state === 'ok'
  const r = {
    start: j.start,
    state,
    duration: state === 'stopped' ? '1 s' : '3 s',
    exitCode: ok ? 0 : state === 'failed' ? 1 : null,
    output: ok ? 'Finished.' : 'The task ended without completing.'
  }
  j.runs.unshift(r)
  j.runs.length = Math.min(50, j.runs.length)
  a.logs.unshift(['Cron jobs', ok ? 'INFO' : 'ERROR', j.name + ' · ' + state + ' · ' + r.output])
  j.next = nextRuns(j.expression).times
}
export function cronJobs(a) {
  const cron = reactive({
    inspect,
    rows: a.tasks.map((t) => ({
      id: crypto.randomUUID(),
      name: t.Task,
      template: t.Schedule,
      expression: schedules[t.Schedule],
      command: line(t.Command, 60),
      on: true,
      next: nextRuns(schedules[t.Schedule]).times,
      runs: ['failed', 'timed_out', 'interrupted', 'skipped', 'ok'].map((state, i) => ({
        state,
        start: start(i + 1),
        duration: '2 s',
        exitCode: state === 'ok' ? 0 : state === 'failed' ? 1 : null,
        output: state === 'skipped' ? '' : 'Report job · ' + state,
        reason: state === 'skipped' ? 'busy' : ''
      }))
    })),
    close() {
      cron.error = ''
      cron.done = ''
    },
    action(kind, { id, password, ...values }) {
      const row = cron.rows.find((r) => r.id === id)
      const wrong = password === 'wrong'
      cron.close()
      if (kind === 'runs') return
      if (kind === 'stop' && row?.running) {
        finish(a, row, 'stopped')
        return
      }
      if (kind === 'run' && row && !row.running) {
        row.running = true
        row.start = start(0)
        row.attempts = (row.attempts || 0) + 1
        const attempt = row.attempts
        setTimeout(() => {
          if (row.running && row.attempts === attempt)
            finish(a, row, row.command.words[0] === 'false' ? 'failed' : 'ok')
        }, 3200)
        return
      }
      if (['pause', 'resume'].includes(kind)) {
        row.on = kind === 'resume'
        return
      }
      pending(cron, () => {
        if (wrong) {
          cron.error = 'The password is not correct.'
          return
        }
        if (kind === 'remove') cron.rows = cron.rows.filter((r) => r.id !== id)
        else {
          const item = { ...values, next: nextRuns(values.expression).times }
          if (row) Object.assign(row, item)
          else cron.rows.push({ ...item, id: crypto.randomUUID(), runs: [] })
        }
        cron.done = kind === 'remove' ? 'Cron job removed.' : 'Cron job saved.'
      })
    }
  })
  return cron
}
export function workerGroups(a) {
  const w = reactive({
    inspect,
    open(row) {
      w.error = ''
      w.done = ''
      w.row = row
      w.visible = true
    },
    save({ group, definitionId, queues, command, replicas, drainSeconds, password }) {
      const wrong = password === 'wrong'
      pending(w, () => {
        if (wrong) {
          w.error = 'The password is not correct.'
          return
        }
        if (!w.row && a.workers.some((r) => r.Group === group)) {
          w.error = 'This group name is already in use.'
          return
        }
        const text =
          command?.text ||
          (definitionId === 'app-worker-v1'
            ? '/app/bin/worker ' + group
            : 'php artisan queue:work' + (queues ? ' --queue=' + queues : ''))
        const item = {
          Group: group,
          Command: text,
          Replicas: String(replicas),
          Running: replicas,
          Timeout: String(drainSeconds),
          definitionId,
          queues,
          hidden: false
        }
        if (w.row) Object.assign(w.row, item)
        else a.workers.push(item)
        w.done = 'Worker group saved.'
      })
    }
  })
  return w
}
